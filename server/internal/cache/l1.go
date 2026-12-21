package cache

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const l1ShardCount = 16

type l1Entry struct {
	key       string
	val       []byte
	expiresAt int64 // UnixNano
	size      int64
	prev      *l1Entry
	next      *l1Entry
}

type l1Shard struct {
	mu        sync.Mutex
	items     map[string]*l1Entry
	head      *l1Entry // most recently used
	tail      *l1Entry // least recently used
	usedBytes int64
	maxBytes  int64
}

func (s *l1Shard) pushFront(e *l1Entry) {
	e.prev = nil
	e.next = s.head
	if s.head != nil {
		s.head.prev = e
	} else {
		s.tail = e
	}
	s.head = e
}

func (s *l1Shard) moveToFront(e *l1Entry) {
	if s.head == e {
		return
	}
	s.unlink(e)
	s.pushFront(e)
}

func (s *l1Shard) unlink(e *l1Entry) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		s.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		s.tail = e.prev
	}
	e.prev = nil
	e.next = nil
}

func (s *l1Shard) remove(e *l1Entry) int64 {
	s.unlink(e)
	delete(s.items, e.key)
	s.usedBytes -= e.size
	return e.size
}

// l1Cache is a 16-shard byte-budgeted LRU + per-entry TTL in-process cache.
type l1Cache struct {
	shards      [l1ShardCount]l1Shard
	maxBytes    int64
	totalBytes  atomic.Int64
	evictCursor atomic.Uint32
	now         func() time.Time
}

func newL1Cache(maxBytes int64) *l1Cache {
	c := &l1Cache{
		maxBytes: maxBytes,
		now:      time.Now,
	}
	if maxBytes <= 0 {
		c.maxBytes = 0
		return c
	}
	perShard := maxBytes / l1ShardCount
	if perShard < 1 {
		perShard = 1
	}
	for i := range c.shards {
		c.shards[i].items = make(map[string]*l1Entry)
		c.shards[i].maxBytes = perShard
	}
	return c
}

// fnv32a computes a fast allocation-free FNV-1a hash for shard selection.
func fnv32a(s string) uint32 {
	const (
		offset32 uint32 = 2166136261
		prime32  uint32 = 16777619
	)
	h := offset32
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= prime32
	}
	return h
}

func (c *l1Cache) shardFor(key string) *l1Shard {
	return &c.shards[fnv32a(key)&(l1ShardCount-1)]
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp
}

func entrySize(key string, val []byte) int64 {
	n := int64(len(key) + len(val))
	if n < 1 {
		return 1
	}
	return n
}

// Get retrieves a non-expired defensive copy of key from L1.
func (c *l1Cache) Get(key string) ([]byte, bool) {
	if c == nil || c.maxBytes <= 0 {
		return nil, false
	}
	sh := c.shardFor(key)
	nowNano := c.now().UnixNano()

	sh.mu.Lock()
	e, ok := sh.items[key]
	if !ok {
		sh.mu.Unlock()
		return nil, false
	}
	if nowNano >= e.expiresAt {
		freed := sh.remove(e)
		sh.mu.Unlock()
		c.totalBytes.Add(-freed)
		return nil, false
	}
	sh.moveToFront(e)
	out := cloneBytes(e.val)
	sh.mu.Unlock()
	return out, true
}

// Set stores a defensive copy of val under key with a strict positive TTL.
func (c *l1Cache) Set(key string, val []byte, ttl time.Duration) {
	if c == nil || c.maxBytes <= 0 || ttl <= 0 {
		return
	}
	size := entrySize(key, val)
	if size > c.maxBytes {
		return
	}
	cp := cloneBytes(val)
	nowNano := c.now().UnixNano()
	expiresAt := nowNano + ttl.Nanoseconds()

	sh := c.shardFor(key)
	sh.mu.Lock()
	var delta int64
	if existing, ok := sh.items[key]; ok {
		delta = size - existing.size
		existing.val = cp
		existing.expiresAt = expiresAt
		existing.size = size
		sh.usedBytes += delta
		sh.moveToFront(existing)
	} else {
		e := &l1Entry{
			key:       key,
			val:       cp,
			expiresAt: expiresAt,
			size:      size,
		}
		sh.items[key] = e
		sh.pushFront(e)
		sh.usedBytes += size
		delta = size
	}

	// Evict expired tail items first, then LRU entries exceeding the shard share.
	for sh.tail != nil && sh.tail != sh.head && (nowNano >= sh.tail.expiresAt || sh.usedBytes > sh.maxBytes) {
		freed := sh.remove(sh.tail)
		delta -= freed
	}
	sh.mu.Unlock()

	if delta != 0 {
		c.totalBytes.Add(delta)
	}

	// Enforce the global byte budget without ever holding two shard locks.
	c.enforceGlobalBudget(nowNano)
}

func (c *l1Cache) enforceGlobalBudget(nowNano int64) {
	for c.totalBytes.Load() > c.maxBytes {
		evictedAny := false
		start := c.evictCursor.Add(1)
		for i := range l1ShardCount {
			if c.totalBytes.Load() <= c.maxBytes {
				return
			}
			sh := &c.shards[(start+uint32(i))&(l1ShardCount-1)]
			sh.mu.Lock()
			if sh.tail != nil {
				// Prefer expired items from the tail; otherwise evict LRU.
				if nowNano >= sh.tail.expiresAt || sh.usedBytes > sh.maxBytes || c.totalBytes.Load() > c.maxBytes {
					freed := sh.remove(sh.tail)
					sh.mu.Unlock()
					c.totalBytes.Add(-freed)
					evictedAny = true
					continue
				}
			}
			sh.mu.Unlock()
		}
		if !evictedAny {
			return
		}
	}
}

// Delete removes a single key from L1.
func (c *l1Cache) Delete(key string) {
	if c == nil || c.maxBytes <= 0 {
		return
	}
	sh := c.shardFor(key)
	sh.mu.Lock()
	var freed int64
	if e, ok := sh.items[key]; ok {
		freed = sh.remove(e)
	}
	sh.mu.Unlock()
	if freed != 0 {
		c.totalBytes.Add(-freed)
	}
}

// DeletePrefix removes every key with the given prefix across all shards.
func (c *l1Cache) DeletePrefix(prefix string) {
	if c == nil || c.maxBytes <= 0 || prefix == "" {
		return
	}
	var totalFreed int64
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		for k, e := range sh.items {
			if strings.HasPrefix(k, prefix) {
				totalFreed += sh.remove(e)
			}
		}
		sh.mu.Unlock()
	}
	if totalFreed != 0 {
		c.totalBytes.Add(-totalFreed)
	}
}

// Sweep purges expired entries across all shards.
func (c *l1Cache) Sweep() {
	if c == nil || c.maxBytes <= 0 {
		return
	}
	nowNano := c.now().UnixNano()
	var totalFreed int64
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		for _, e := range sh.items {
			if nowNano >= e.expiresAt {
				totalFreed += sh.remove(e)
			}
		}
		sh.mu.Unlock()
	}
	if totalFreed != 0 {
		c.totalBytes.Add(-totalFreed)
	}
}

// UsedBytes returns the current byte footprint tracked across all L1 shards.
func (c *l1Cache) UsedBytes() int64 {
	if c == nil {
		return 0
	}
	return c.totalBytes.Load()
}
