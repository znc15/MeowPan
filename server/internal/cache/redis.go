package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	circuitOpenDuration = 5 * time.Second
	redisPoolSize       = 32
	redisMinIdleConns   = 4
	redisDialTimeout    = 2 * time.Second
	redisReadTimeout    = 1 * time.Second
	redisWriteTimeout   = 1 * time.Second
	redisMaxRetries     = 1
)

// rateLimitLua atomically increments a fixed-window counter and sets PEXPIRE on
// the first hit (or heals a missing expiry). Returns {count, pttl_ms}.
const rateLimitLua = `
local c = redis.call('INCR', KEYS[1])
if c == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
local ttl = redis.call('PTTL', KEYS[1])
if ttl < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
  ttl = tonumber(ARGV[1])
end
return {c, ttl}
`

type redisBackend struct {
	client     *redis.Client
	prefix     string
	instanceID string
	errCounter *atomic.Int64

	openUntilNano atomic.Int64
	probeInFlight atomic.Bool
	now           func() time.Time

	subMu     sync.Mutex
	subCancel context.CancelFunc
	subDone   chan struct{}
}

func randomInstanceID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func newRedisBackend(rawURL, prefix string, errCounter *atomic.Int64) (*redisBackend, error) {
	opts, err := redis.ParseURL(rawURL)
	if err != nil {
		// Never echo rawURL or parse details that could include credentials.
		return nil, errors.New("invalid redis URL")
	}
	opts.Protocol = 2
	opts.DisableIdentity = true
	opts.PoolSize = redisPoolSize
	opts.MinIdleConns = redisMinIdleConns
	opts.DialTimeout = redisDialTimeout
	opts.ReadTimeout = redisReadTimeout
	opts.WriteTimeout = redisWriteTimeout
	opts.MaxRetries = redisMaxRetries
	opts.DialerRetries = 1

	if prefix == "" {
		prefix = "mp:"
	}
	return &redisBackend{
		client:     redis.NewClient(opts),
		prefix:     prefix,
		instanceID: randomInstanceID(),
		errCounter: errCounter,
		now:        time.Now,
	}, nil
}

func (r *redisBackend) prefixed(key string) string {
	return r.prefix + key
}

func (r *redisBackend) invChannel() string {
	return r.prefix + "inv"
}

func (r *redisBackend) canAttempt() (allowed bool, isProbe bool) {
	openUntil := r.openUntilNano.Load()
	if openUntil == 0 {
		return true, false
	}
	if r.now().UnixNano() < openUntil {
		return false, false
	}
	if r.probeInFlight.CompareAndSwap(false, true) {
		return true, true
	}
	return false, false
}

func (r *redisBackend) recordSuccess(isProbe bool) {
	r.openUntilNano.Store(0)
	if isProbe {
		r.probeInFlight.Store(false)
	}
}

func (r *redisBackend) recordFailure(ctx context.Context, err error, isProbe bool) {
	if isProbe {
		r.probeInFlight.Store(false)
	}
	if err == nil || errors.Is(err, redis.Nil) {
		return
	}
	if ctx != nil && ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return
	}
	if r.errCounter != nil {
		r.errCounter.Add(1)
	}
	r.openUntilNano.Store(r.now().Add(circuitOpenDuration).UnixNano())
}

func (r *redisBackend) isBreakerOpen() bool {
	openUntil := r.openUntilNano.Load()
	return openUntil != 0 && r.now().UnixNano() < openUntil
}

// get returns (value, found, redisOK). redisOK is false if the breaker is open
// or Redis returned an error.
func (r *redisBackend) get(ctx context.Context, key string) ([]byte, bool, bool) {
	allowed, isProbe := r.canAttempt()
	if !allowed {
		return nil, false, false
	}
	val, err := r.client.Get(ctx, r.prefixed(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		r.recordSuccess(isProbe)
		return nil, false, true
	}
	if err != nil {
		r.recordFailure(ctx, err, isProbe)
		return nil, false, false
	}
	r.recordSuccess(isProbe)
	return val, true, true
}

// set stores key in Redis with a strictly positive TTL.
func (r *redisBackend) set(ctx context.Context, key string, val []byte, ttl time.Duration) bool {
	if ttl <= 0 {
		return false
	}
	allowed, isProbe := r.canAttempt()
	if !allowed {
		return false
	}
	if err := r.client.Set(ctx, r.prefixed(key), val, ttl).Err(); err != nil {
		r.recordFailure(ctx, err, isProbe)
		return false
	}
	r.recordSuccess(isProbe)
	return true
}

func (r *redisBackend) del(ctx context.Context, key string) bool {
	allowed, isProbe := r.canAttempt()
	if !allowed {
		return false
	}
	if err := r.client.Del(ctx, r.prefixed(key)).Err(); err != nil {
		r.recordFailure(ctx, err, isProbe)
		return false
	}
	r.recordSuccess(isProbe)
	return true
}

func (r *redisBackend) publishInvalidation(ctx context.Context, kind, target string) {
	if target == "" {
		return
	}
	allowed, isProbe := r.canAttempt()
	if !allowed {
		return
	}
	msg := r.instanceID + "|" + kind + "|" + target
	if err := r.client.Publish(ctx, r.invChannel(), msg).Err(); err != nil {
		r.recordFailure(ctx, err, isProbe)
		return
	}
	r.recordSuccess(isProbe)
}

func (r *redisBackend) startInvalidationSub(onKey func(string), onPrefix func(string)) {
	subCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.subMu.Lock()
	r.subCancel = cancel
	r.subDone = done
	r.subMu.Unlock()

	go func() {
		defer close(done)
		backoff := 200 * time.Millisecond
		for {
			if subCtx.Err() != nil {
				return
			}
			ps := r.client.Subscribe(subCtx, r.invChannel())
			_, err := ps.Receive(subCtx)
			if err != nil {
				_ = ps.Close()
				if subCtx.Err() != nil {
					return
				}
				select {
				case <-subCtx.Done():
					return
				case <-time.After(backoff):
				}
				if backoff < 2*time.Second {
					backoff *= 2
				}
				continue
			}
			backoff = 200 * time.Millisecond
			ch := ps.Channel()
			for {
				select {
				case <-subCtx.Done():
					_ = ps.Close()
					return
				case msg, ok := <-ch:
					if !ok {
						_ = ps.Close()
						goto reconnect
					}
					r.handleInvalidationPayload(msg.Payload, onKey, onPrefix)
				}
			}
		reconnect:
		}
	}()
}

func (r *redisBackend) handleInvalidationPayload(payload string, onKey func(string), onPrefix func(string)) {
	parts := strings.SplitN(payload, "|", 3)
	if len(parts) != 3 || parts[0] == r.instanceID {
		return
	}
	switch parts[1] {
	case "k":
		if onKey != nil {
			onKey(parts[2])
		}
	case "p":
		if onPrefix != nil {
			onPrefix(parts[2])
		}
	}
}

func (r *redisBackend) ping(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	pingCtx, cancel := context.WithTimeout(ctx, redisDialTimeout)
	defer cancel()
	if err := r.client.Ping(pingCtx).Err(); err != nil {
		r.openUntilNano.Store(r.now().Add(circuitOpenDuration).UnixNano())
		return false
	}
	r.openUntilNano.Store(0)
	return true
}

func (r *redisBackend) allowRate(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, remaining int, retryAfter time.Duration, ok bool) {
	if limit <= 0 || window <= 0 {
		return false, 0, 0, false
	}
	can, isProbe := r.canAttempt()
	if !can {
		return false, 0, 0, false
	}
	windowMs := window.Milliseconds()
	if windowMs < 1 {
		windowMs = 1
	}
	res, err := r.client.Eval(ctx, rateLimitLua, []string{r.prefixed(key)}, windowMs).Slice()
	if err != nil {
		r.recordFailure(ctx, err, isProbe)
		return false, 0, 0, false
	}
	if len(res) < 2 {
		r.recordFailure(ctx, errors.New("unexpected rate limit eval response"), isProbe)
		return false, 0, 0, false
	}
	count, ok1 := toInt64(res[0])
	ttlMs, ok2 := toInt64(res[1])
	if !ok1 || !ok2 {
		r.recordFailure(ctx, errors.New("invalid rate limit eval integers"), isProbe)
		return false, 0, 0, false
	}
	r.recordSuccess(isProbe)
	if count <= int64(limit) {
		return true, limit - int(count), 0, true
	}
	retry := time.Duration(ttlMs) * time.Millisecond
	if retry < time.Millisecond {
		retry = time.Millisecond
	}
	return false, 0, retry, true
}

func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case string:
		parsed, err := strconv.ParseInt(n, 10, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func (r *redisBackend) close() error {
	r.subMu.Lock()
	cancel := r.subCancel
	done := r.subDone
	r.subMu.Unlock()
	if cancel != nil {
		cancel()
	}
	err := r.client.Close()
	if done != nil {
		<-done
	}
	return err
}
