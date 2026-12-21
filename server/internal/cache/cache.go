package cache

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	defaultL1MaxBytes    int64 = 64 << 20
	defaultSweepInterval       = 30 * time.Second
	defaultL1BackfillTTL       = 5 * time.Second
)

// Options configures the Two-Tier Cache. Leaving RedisURL empty starts in
// zero-dependency in-process L1-only mode.
type Options struct {
	RedisURL      string
	RedisPrefix   string
	L1MaxBytes    int64
	SweepInterval time.Duration
}

// Stats holds an atomic snapshot of cache counters.
type Stats struct {
	L1Hits      int64
	L2Hits      int64
	Misses      int64
	RedisErrors int64
	L1Bytes     int64
}

// Cache coordinates an in-process sharded L1 LRU+TTL cache with an optional
// L2 Redis cache, singleflight stampede protection, circuit breaker fallback,
// and cross-instance Pub/Sub invalidation.
type Cache struct {
	l1 *l1Cache
	l2 *redisBackend
	sf singleflight.Group

	L1Hits      atomic.Int64
	L2Hits      atomic.Int64
	Misses      atomic.Int64
	RedisErrors atomic.Int64

	closeOnce sync.Once
	stopCh    chan struct{}
	sweepDone chan struct{}
}

// New constructs a Two-Tier Cache. When opts.RedisURL is empty, only L1 is
// enabled. Invalid Redis URLs return an error without exposing credentials.
func New(opts Options) (*Cache, error) {
	maxBytes := opts.L1MaxBytes
	if maxBytes < 0 {
		maxBytes = defaultL1MaxBytes
	}
	sweepInterval := opts.SweepInterval
	if sweepInterval <= 0 {
		sweepInterval = defaultSweepInterval
	}

	c := &Cache{
		l1:     newL1Cache(maxBytes),
		stopCh: make(chan struct{}),
	}

	if rawURL := strings.TrimSpace(opts.RedisURL); rawURL != "" {
		rb, err := newRedisBackend(rawURL, opts.RedisPrefix, &c.RedisErrors)
		if err != nil {
			return nil, err
		}
		c.l2 = rb
		c.l2.startInvalidationSub(c.l1.Delete, c.l1.DeletePrefix)
	}

	if maxBytes > 0 {
		c.sweepDone = make(chan struct{})
		go c.sweepLoop(sweepInterval)
	}
	return c, nil
}

func (c *Cache) sweepLoop(interval time.Duration) {
	defer close(c.sweepDone)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
			c.l1.Sweep()
		}
	}
}

// Close stops background sweep/subscriber goroutines and closes the Redis pool.
func (c *Cache) Close() error {
	if c == nil {
		return nil
	}
	var closeErr error
	c.closeOnce.Do(func() {
		close(c.stopCh)
		if c.sweepDone != nil {
			<-c.sweepDone
		}
		if c.l2 != nil {
			closeErr = c.l2.close()
		}
	})
	return closeErr
}

// Backend reports "redis" when L2 Redis is configured, otherwise "memory".
func (c *Cache) Backend() string {
	if c != nil && c.l2 != nil {
		return "redis"
	}
	return "memory"
}

// Ping verifies live Redis connectivity. Returns false in memory-only mode.
func (c *Cache) Ping(ctx context.Context) bool {
	if c == nil || c.l2 == nil {
		return false
	}
	return c.l2.ping(ctx)
}

// RedisHealthy reports whether Redis is configured and responding to PING.
func (c *Cache) RedisHealthy(ctx context.Context) bool {
	return c.Ping(ctx)
}

// Stats returns a point-in-time snapshot of cache hit/miss/error counters.
func (c *Cache) Stats() Stats {
	if c == nil {
		return Stats{}
	}
	return Stats{
		L1Hits:      c.L1Hits.Load(),
		L2Hits:      c.L2Hits.Load(),
		Misses:      c.Misses.Load(),
		RedisErrors: c.RedisErrors.Load(),
		L1Bytes:     c.l1.UsedBytes(),
	}
}

// UsedBytes returns the current L1 memory usage in bytes.
func (c *Cache) UsedBytes() int64 {
	if c == nil {
		return 0
	}
	return c.l1.UsedBytes()
}

// Get retrieves key from L1 first, falling back to L2 Redis and backfilling L1
// with a short default TTL on L2 hit.
func (c *Cache) Get(ctx context.Context, key string) ([]byte, bool) {
	return c.GetWithL1TTL(ctx, key, defaultL1BackfillTTL)
}

// GetWithL1TTL retrieves key from L1, falling back to L2 Redis and backfilling
// L1 with l1TTL when L2 hits.
func (c *Cache) GetWithL1TTL(ctx context.Context, key string, l1TTL time.Duration) ([]byte, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	if val, ok := c.l1.Get(key); ok {
		c.L1Hits.Add(1)
		return val, true
	}
	if c.l2 != nil {
		if val, found, _ := c.l2.get(ctx, key); found {
			c.L2Hits.Add(1)
			if l1TTL > 0 {
				c.l1.Set(key, val, l1TTL)
			}
			return cloneBytes(val), true
		}
	}
	c.Misses.Add(1)
	return nil, false
}

// Set writes key into L1 (if l1TTL > 0) and L2 Redis (if l2TTL > 0).
func (c *Cache) Set(ctx context.Context, key string, val []byte, l1TTL, l2TTL time.Duration) {
	if c == nil || key == "" {
		return
	}
	if l1TTL > 0 {
		c.l1.Set(key, val, l1TTL)
	}
	if c.l2 != nil && l2TTL > 0 {
		c.l2.set(ctx, key, val, l2TTL)
	}
}

// SetAndPublish writes key into L1 and L2 Redis, then notifies peer instances
// to evict their stale L1 copy so they pick up the updated L2 value immediately.
func (c *Cache) SetAndPublish(ctx context.Context, key string, val []byte, l1TTL, l2TTL time.Duration) {
	if c == nil || key == "" {
		return
	}
	if l1TTL > 0 {
		c.l1.Set(key, val, l1TTL)
	}
	if c.l2 != nil && l2TTL > 0 {
		c.l2.set(ctx, key, val, l2TTL)
		c.l2.publishInvalidation(ctx, "k", key)
	}
}

// Delete removes key from L1, L2 Redis, and broadcasts cross-instance eviction.
func (c *Cache) Delete(ctx context.Context, key string) {
	if c == nil || key == "" {
		return
	}
	c.l1.Delete(key)
	if c.l2 != nil {
		c.l2.del(ctx, key)
		c.l2.publishInvalidation(ctx, "k", key)
	}
}

// DeletePrefix removes all matching keys from L1 and broadcasts prefix eviction
// to peer instances.
func (c *Cache) DeletePrefix(ctx context.Context, prefix string) {
	if c == nil || prefix == "" {
		return
	}
	c.l1.DeletePrefix(prefix)
	if c.l2 != nil {
		c.l2.publishInvalidation(ctx, "p", prefix)
	}
}

// GetOrLoad returns a cached value or executes loader once per key across
// concurrent callers via singleflight, populating L1 and L2 on success.
func (c *Cache) GetOrLoad(ctx context.Context, key string, l1TTL, l2TTL time.Duration, loader func(context.Context) ([]byte, error)) ([]byte, error) {
	if loader == nil {
		return nil, nil
	}
	if c == nil || key == "" {
		return loader(ctx)
	}
	if val, ok := c.l1.Get(key); ok {
		c.L1Hits.Add(1)
		return val, nil
	}
	if c.l2 != nil {
		if val, found, _ := c.l2.get(ctx, key); found {
			c.L2Hits.Add(1)
			if l1TTL > 0 {
				c.l1.Set(key, val, l1TTL)
			}
			return cloneBytes(val), nil
		}
	}
	c.Misses.Add(1)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ch := c.sf.DoChan(key, func() (any, error) {
		if val, ok := c.l1.Get(key); ok {
			return val, nil
		}
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		val, err := loader(loadCtx)
		if err != nil {
			return nil, err
		}
		if l1TTL > 0 {
			c.l1.Set(key, val, l1TTL)
		}
		if c.l2 != nil && l2TTL > 0 {
			c.l2.set(loadCtx, key, val, l2TTL)
		}
		return cloneBytes(val), nil
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return cloneBytes(res.Val.([]byte)), nil
	}
}

// AllowRate checks and increments a distributed Redis fixed-window rate limit.
// When Redis is unconfigured or unhealthy, ok is false so callers fall back to DB.
func (c *Cache) AllowRate(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, remaining int, retryAfter time.Duration, ok bool) {
	if c == nil || c.l2 == nil || key == "" {
		return false, 0, 0, false
	}
	return c.l2.allowRate(ctx, key, limit, window)
}

// SetL2 writes a coordination key directly to Redis L2 with a strict positive TTL.
// Returns false when Redis is unconfigured or unavailable.
func (c *Cache) SetL2(ctx context.Context, key string, val []byte, ttl time.Duration) bool {
	if c == nil || c.l2 == nil || key == "" || ttl <= 0 {
		return false
	}
	return c.l2.set(ctx, key, val, ttl)
}

// GetL2 reads a coordination key directly from Redis L2 (bypassing L1).
// ok is false when Redis is unconfigured or unavailable.
func (c *Cache) GetL2(ctx context.Context, key string) (val []byte, found bool, ok bool) {
	if c == nil || c.l2 == nil || key == "" {
		return nil, false, false
	}
	return c.l2.get(ctx, key)
}

// DeleteL2 removes a coordination key directly from Redis L2.
func (c *Cache) DeleteL2(ctx context.Context, key string) bool {
	if c == nil || c.l2 == nil || key == "" {
		return false
	}
	return c.l2.del(ctx, key)
}
