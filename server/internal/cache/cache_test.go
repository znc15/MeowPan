package cache

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ---------- In-Process Pure-Go RESP2 Mock Redis Server ----------

type mockRedisEntry struct {
	val       string
	expiresAt time.Time // zero means no expiry
}

type mockRedisSub struct {
	conn net.Conn
	mu   sync.Mutex
}

func (s *mockRedisSub) writeRaw(raw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.conn.Write([]byte(raw))
}

type mockRedisServer struct {
	ln   net.Listener
	addr string

	mu          sync.Mutex
	data        map[string]mockRedisEntry
	subs        map[string][]*mockRedisSub
	failAll     atomic.Bool
	cmdCounts   map[string]int
	closed      bool
	activeConns map[net.Conn]struct{}
	wg          sync.WaitGroup
}

func startMockRedis(t *testing.T) *mockRedisServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock redis: %v", err)
	}
	s := &mockRedisServer{
		ln:          ln,
		addr:        ln.Addr().String(),
		data:        make(map[string]mockRedisEntry),
		subs:        make(map[string][]*mockRedisSub),
		cmdCounts:   make(map[string]int),
		activeConns: make(map[net.Conn]struct{}),
	}
	s.wg.Add(1)
	go s.acceptLoop()
	t.Cleanup(func() { s.Close() })
	return s
}

func (s *mockRedisServer) URL() string {
	return "redis://" + s.addr + "/0"
}

func (s *mockRedisServer) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	_ = s.ln.Close()
	for c := range s.activeConns {
		_ = c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *mockRedisServer) CommandCount(cmd string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmdCounts[strings.ToUpper(cmd)]
}

func (s *mockRedisServer) HasKey(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.data[key]
	if !ok {
		return false
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		delete(s.data, key)
		return false
	}
	return true
}

func (s *mockRedisServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.activeConns[conn] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go s.serveConn(conn)
	}
}

func readRESPArray(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if len(line) == 0 {
		return nil, errors.New("empty line")
	}
	if line[0] != '*' {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil || n < 0 {
		return nil, fmt.Errorf("bad array len: %q", line)
	}
	args := make([]string, 0, n)
	for range n {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimRight(hdr, "\r\n")
		if len(hdr) == 0 || hdr[0] != '$' {
			return nil, fmt.Errorf("expected bulk string, got %q", hdr)
		}
		blen, err := strconv.Atoi(hdr[1:])
		if err != nil || blen < 0 {
			return nil, fmt.Errorf("bad bulk len: %q", hdr)
		}
		buf := make([]byte, blen+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:blen]))
	}
	return args, nil
}

func respBulk(s string) string {
	return fmt.Sprintf("$%d\r\n%s\r\n", len(s), s)
}

func (s *mockRedisServer) serveConn(conn net.Conn) {
	defer s.wg.Done()
	sub := &mockRedisSub{conn: conn}
	defer func() {
		s.mu.Lock()
		delete(s.activeConns, conn)
		for ch, list := range s.subs {
			kept := list[:0]
			for _, item := range list {
				if item != sub {
					kept = append(kept, item)
				}
			}
			if len(kept) == 0 {
				delete(s.subs, ch)
			} else {
				s.subs[ch] = kept
			}
		}
		s.mu.Unlock()
		_ = conn.Close()
	}()

	reader := bufio.NewReader(conn)
	for {
		args, err := readRESPArray(reader)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		cmd := strings.ToUpper(args[0])
		if s.failAll.Load() {
			sub.writeRaw("-ERR simulated redis failure\r\n")
			continue
		}

		s.mu.Lock()
		s.cmdCounts[cmd]++
		s.mu.Unlock()

		switch cmd {
		case "PING":
			if len(args) > 1 {
				sub.writeRaw(respBulk(args[1]))
			} else {
				sub.writeRaw("+PONG\r\n")
			}
		case "AUTH", "SELECT", "CLIENT", "QUIT":
			sub.writeRaw("+OK\r\n")
			if cmd == "QUIT" {
				return
			}
		case "GET":
			if len(args) < 2 {
				sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			s.mu.Lock()
			e, ok := s.data[args[1]]
			if ok && !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
				delete(s.data, args[1])
				ok = false
			}
			s.mu.Unlock()
			if !ok {
				sub.writeRaw("$-1\r\n")
			} else {
				sub.writeRaw(respBulk(e.val))
			}
		case "SET":
			if len(args) < 3 {
				sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			var exp time.Time
			for i := 3; i < len(args); i++ {
				opt := strings.ToUpper(args[i])
				switch opt {
				case "EX":
					if i+1 < len(args) {
						if sec, err := strconv.ParseInt(args[i+1], 10, 64); err == nil {
							exp = time.Now().Add(time.Duration(sec) * time.Second)
						}
						i++
					}
				case "PX":
					if i+1 < len(args) {
						if ms, err := strconv.ParseInt(args[i+1], 10, 64); err == nil {
							exp = time.Now().Add(time.Duration(ms) * time.Millisecond)
						}
						i++
					}
				}
			}
			s.mu.Lock()
			s.data[args[1]] = mockRedisEntry{val: args[2], expiresAt: exp}
			s.mu.Unlock()
			sub.writeRaw("+OK\r\n")
		case "DEL":
			var removed int
			s.mu.Lock()
			for _, k := range args[1:] {
				if _, ok := s.data[k]; ok {
					delete(s.data, k)
					removed++
				}
			}
			s.mu.Unlock()
			sub.writeRaw(fmt.Sprintf(":%d\r\n", removed))
		case "EXPIRE":
			if len(args) < 3 {
				sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			sec, _ := strconv.ParseInt(args[2], 10, 64)
			s.mu.Lock()
			e, ok := s.data[args[1]]
			if ok {
				e.expiresAt = time.Now().Add(time.Duration(sec) * time.Second)
				s.data[args[1]] = e
			}
			s.mu.Unlock()
			if ok {
				sub.writeRaw(":1\r\n")
			} else {
				sub.writeRaw(":0\r\n")
			}
		case "PTTL":
			if len(args) < 2 {
				sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			s.mu.Lock()
			e, ok := s.data[args[1]]
			var ttl int64 = -2
			if ok {
				if e.expiresAt.IsZero() {
					ttl = -1
				} else {
					ttl = time.Until(e.expiresAt).Milliseconds()
					if ttl <= 0 {
						delete(s.data, args[1])
						ttl = -2
					}
				}
			}
			s.mu.Unlock()
			sub.writeRaw(fmt.Sprintf(":%d\r\n", ttl))
		case "EVAL":
			// Handles our rateLimitLua: EVAL <script> 1 <key> <window_ms>
			if len(args) < 5 {
				sub.writeRaw("-ERR wrong number of arguments for EVAL\r\n")
				continue
			}
			key := args[3]
			windowMs, err := strconv.ParseInt(args[4], 10, 64)
			if err != nil || windowMs <= 0 {
				windowMs = 1000
			}
			now := time.Now()
			s.mu.Lock()
			e, ok := s.data[key]
			if !ok || (!e.expiresAt.IsZero() && now.After(e.expiresAt)) {
				e = mockRedisEntry{
					val:       "1",
					expiresAt: now.Add(time.Duration(windowMs) * time.Millisecond),
				}
			} else {
				cur, _ := strconv.ParseInt(e.val, 10, 64)
				e.val = strconv.FormatInt(cur+1, 10)
			}
			s.data[key] = e
			cnt, _ := strconv.ParseInt(e.val, 10, 64)
			ttlMs := time.Until(e.expiresAt).Milliseconds()
			if ttlMs < 1 {
				ttlMs = 1
			}
			s.mu.Unlock()
			sub.writeRaw(fmt.Sprintf("*2\r\n:%d\r\n:%d\r\n", cnt, ttlMs))
		case "SUBSCRIBE":
			for _, ch := range args[1:] {
				s.mu.Lock()
				s.subs[ch] = append(s.subs[ch], sub)
				n := len(s.subs[ch])
				s.mu.Unlock()
				sub.writeRaw(fmt.Sprintf("*3\r\n%s%s:%d\r\n", respBulk("subscribe"), respBulk(ch), n))
			}
		case "UNSUBSCRIBE":
			for _, ch := range args[1:] {
				s.mu.Lock()
				list := s.subs[ch]
				kept := list[:0]
				for _, item := range list {
					if item != sub {
						kept = append(kept, item)
					}
				}
				s.subs[ch] = kept
				s.mu.Unlock()
				sub.writeRaw(fmt.Sprintf("*3\r\n%s%s:0\r\n", respBulk("unsubscribe"), respBulk(ch)))
			}
		case "PUBLISH":
			if len(args) < 3 {
				sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			ch, payload := args[1], args[2]
			s.mu.Lock()
			targets := append([]*mockRedisSub(nil), s.subs[ch]...)
			s.mu.Unlock()
			frame := fmt.Sprintf("*3\r\n%s%s%s", respBulk("message"), respBulk(ch), respBulk(payload))
			for _, target := range targets {
				target.writeRaw(frame)
			}
			sub.writeRaw(fmt.Sprintf(":%d\r\n", len(targets)))
		default:
			sub.writeRaw("-ERR unknown command " + cmd + "\r\n")
		}
	}
}

// ---------- Unit Tests ----------

func TestL1LRUEvictionTTLAndPrefixDelete(t *testing.T) {
	l1 := newL1Cache(256)
	now := time.Now()
	l1.now = func() time.Time { return now }

	l1.Set("a", []byte("1234567890"), 5*time.Second)
	got, ok := l1.Get("a")
	if !ok || string(got) != "1234567890" {
		t.Fatalf("Get(a) = (%q, %v)", got, ok)
	}
	// Mutating returned slice must not corrupt cached copy.
	got[0] = 'X'
	got2, _ := l1.Get("a")
	if string(got2) != "1234567890" {
		t.Fatalf("cached value mutated through caller slice: %q", got2)
	}

	// TTL expiration (lazy and sweep).
	l1.Set("short", []byte("bye"), 1*time.Second)
	now = now.Add(2 * time.Second)
	if _, ok := l1.Get("short"); ok {
		t.Fatal("expired entry returned hit")
	}
	l1.Set("sweepme", []byte("gone"), 1*time.Second)
	now = now.Add(2 * time.Second)
	l1.Sweep()
	if _, ok := l1.Get("sweepme"); ok {
		t.Fatal("swept entry still present")
	}

	// Byte budget cap holds under pressure.
	for i := range 100 {
		l1.Set(fmt.Sprintf("k-%03d", i), []byte(strings.Repeat("v", 24)), time.Minute)
		if used := l1.UsedBytes(); used > 256 {
			t.Fatalf("L1 UsedBytes %d exceeded maxBytes 256", used)
		}
	}

	// Prefix delete clears only matching keys.
	l1.Set("providers:u1", []byte("p1"), time.Minute)
	l1.Set("providers:u2", []byte("p2"), time.Minute)
	l1.Set("settings:v1", []byte("s1"), time.Minute)
	l1.DeletePrefix("providers:")
	if _, ok := l1.Get("providers:u1"); ok {
		t.Fatal("providers:u1 not deleted")
	}
	if _, ok := l1.Get("providers:u2"); ok {
		t.Fatal("providers:u2 not deleted")
	}
	if got, ok := l1.Get("settings:v1"); !ok || string(got) != "s1" {
		t.Fatalf("settings:v1 affected by prefix delete: (%q, %v)", got, ok)
	}
}

func TestSingleflightGetOrLoadDeduplicatesConcurrentCallers(t *testing.T) {
	c, err := New(Options{L1MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if c.Backend() != "memory" || c.Ping(t.Context()) {
		t.Fatalf("expected memory backend without redis, got backend=%s ping=%v", c.Backend(), c.Ping(t.Context()))
	}

	var calls atomic.Int32
	gate := make(chan struct{})
	const workers = 20
	var wg sync.WaitGroup
	results := make([]string, workers)
	errs := make([]error, workers)

	for i := range workers {
		idx := i
		wg.Go(func() {
			val, err := c.GetOrLoad(t.Context(), "thumb:obj-42", time.Minute, time.Hour, func(ctx context.Context) ([]byte, error) {
				calls.Add(1)
				<-gate
				return []byte("jpeg-bytes-42"), nil
			})
			errs[idx] = err
			results[idx] = string(val)
		})
	}
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("loader invoked %d times, want 1", calls.Load())
	}
	for i := range workers {
		if errs[i] != nil || results[i] != "jpeg-bytes-42" {
			t.Fatalf("worker %d: err=%v val=%q", i, errs[i], results[i])
		}
	}

	// Subsequent call hits L1 without running loader again.
	val, err := c.GetOrLoad(t.Context(), "thumb:obj-42", time.Minute, time.Hour, func(ctx context.Context) ([]byte, error) {
		calls.Add(1)
		return []byte("should-not-run"), nil
	})
	if err != nil || string(val) != "jpeg-bytes-42" || calls.Load() != 1 {
		t.Fatalf("expected L1 hit, got val=%q err=%v calls=%d", val, err, calls.Load())
	}
	if c.L1Hits.Load() < 1 {
		t.Fatalf("expected L1Hits >= 1, got %d", c.L1Hits.Load())
	}
}

func TestRedisRoundTripPubSubInvalidationAndRateLimit(t *testing.T) {
	srv := startMockRedis(t)

	c1, err := New(Options{RedisURL: srv.URL(), RedisPrefix: "test:", L1MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("new c1: %v", err)
	}
	defer func() { _ = c1.Close() }()
	c2, err := New(Options{RedisURL: srv.URL(), RedisPrefix: "test:", L1MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("new c2: %v", err)
	}
	defer func() { _ = c2.Close() }()

	ctx := t.Context()
	if c1.Backend() != "redis" || !c1.Ping(ctx) || !c1.RedisHealthy(ctx) {
		t.Fatalf("expected healthy redis backend")
	}

	// Verify GET/SET/EXPIRE/DEL round-trip with prefix.
	c1.Set(ctx, "settings:v1", []byte(`{"site":"meow"}`), time.Minute, 2*time.Minute)
	if !srv.HasKey("test:settings:v1") {
		t.Fatal("expected prefixed key in mock redis")
	}
	// Direct EXPIRE verification against real go-redis client.
	if ok, err := c1.l2.client.Expire(ctx, "test:settings:v1", time.Minute).Result(); err != nil || !ok {
		t.Fatalf("EXPIRE failed: ok=%v err=%v", ok, err)
	}

	// c2 misses L1, hits L2 Redis, and backfills its own L1.
	val, ok := c2.GetWithL1TTL(ctx, "settings:v1", time.Minute)
	if !ok || string(val) != `{"site":"meow"}` {
		t.Fatalf("c2 L2 fetch failed: (%q, %v)", val, ok)
	}
	if c2.L2Hits.Load() != 1 {
		t.Fatalf("c2 L2Hits = %d, want 1", c2.L2Hits.Load())
	}
	if _, ok := c2.Get(ctx, "settings:v1"); !ok || c2.L1Hits.Load() != 1 {
		t.Fatalf("expected c2 L1 hit after backfill, L1Hits=%d", c2.L1Hits.Load())
	}

	// Wait briefly for c2's Pub/Sub subscription to be active, then delete on c1.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.mu.Lock()
		nSubs := len(srv.subs["test:inv"])
		srv.mu.Unlock()
		if nSubs >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	c1.Delete(ctx, "settings:v1")
	if srv.HasKey("test:settings:v1") {
		t.Fatal("key should be deleted from redis")
	}
	// c2's L1 must be evicted via Pub/Sub invalidation.
	deadline = time.Now().Add(2 * time.Second)
	evicted := false
	for time.Now().Before(deadline) {
		if _, found := c2.l1.Get("settings:v1"); !found {
			evicted = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !evicted {
		t.Fatal("c2 L1 entry was not invalidated via Redis Pub/Sub")
	}

	// Prefix invalidation across instances.
	c2.l1.Set("providers:a", []byte("1"), time.Minute)
	c2.l1.Set("providers:b", []byte("2"), time.Minute)
	c1.DeletePrefix(ctx, "providers:")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, okA := c2.l1.Get("providers:a")
		_, okB := c2.l1.Get("providers:b")
		if !okA && !okB {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, okA := c2.l1.Get("providers:a"); okA {
		t.Fatal("prefix invalidation did not clear c2 providers:a")
	}

	// Distributed Rate Limit via EVAL.
	for i := 1; i <= 3; i++ {
		allowed, rem, retry, ok := c1.AllowRate(ctx, "rl:login:ip:user", 3, 2*time.Second)
		if !ok || !allowed || rem != 3-i || retry != 0 {
			t.Fatalf("attempt %d: allowed=%v rem=%d retry=%v ok=%v", i, allowed, rem, retry, ok)
		}
	}
	allowed, rem, retry, ok := c1.AllowRate(ctx, "rl:login:ip:user", 3, 2*time.Second)
	if !ok || allowed || rem != 0 || retry <= 0 {
		t.Fatalf("4th attempt should be rate limited: allowed=%v rem=%d retry=%v ok=%v", allowed, rem, retry, ok)
	}

	for _, cmd := range []string{"PING", "SET", "GET", "DEL", "EXPIRE", "EVAL", "PUBLISH"} {
		if srv.CommandCount(cmd) == 0 {
			t.Fatalf("expected mock redis to execute %s", cmd)
		}
	}
}

func TestRedisCircuitBreakerFallbackAndRecovery(t *testing.T) {
	srv := startMockRedis(t)
	c, err := New(Options{RedisURL: srv.URL(), RedisPrefix: "cb:", L1MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	ctx := t.Context()
	if !c.Ping(ctx) {
		t.Fatal("expected initial ping ok")
	}

	// Simulate Redis failure -> trips circuit breaker for 5s.
	srv.failAll.Store(true)
	if _, found := c.Get(ctx, "missing-key"); found {
		t.Fatal("unexpected hit")
	}
	if c.RedisErrors.Load() < 1 {
		t.Fatal("expected RedisErrors >= 1")
	}
	if !c.l2.isBreakerOpen() {
		t.Fatal("expected circuit breaker to open")
	}

	// While breaker is open, L1 and GetOrLoad continue working seamlessly without hitting Redis.
	errCountBefore := c.RedisErrors.Load()
	val, err := c.GetOrLoad(ctx, "item:1", time.Minute, time.Minute, func(ctx context.Context) ([]byte, error) {
		return []byte("from-db"), nil
	})
	if err != nil || string(val) != "from-db" {
		t.Fatalf("GetOrLoad during outage: val=%q err=%v", val, err)
	}
	if _, _, _, ok := c.AllowRate(ctx, "rl:k", 5, time.Minute); ok {
		t.Fatal("AllowRate should return ok=false while breaker is open")
	}
	if c.RedisErrors.Load() != errCountBefore {
		t.Fatalf("breaker should short-circuit Redis without incrementing errors: %d vs %d", c.RedisErrors.Load(), errCountBefore)
	}

	// Recover Redis and advance clock past 5s open window -> automatic half-open probe & recovery.
	srv.failAll.Store(false)
	future := time.Now().Add(circuitOpenDuration + time.Second)
	c.l2.now = func() time.Time { return future }
	c.Set(ctx, "recovered:1", []byte("ok"), time.Minute, time.Minute)
	if c.l2.isBreakerOpen() {
		t.Fatal("expected circuit breaker to close after successful probe")
	}
	if !srv.HasKey("cb:recovered:1") {
		t.Fatal("expected recovered write to reach Redis")
	}
}

func TestInvalidRedisURLDoesNotLeakCredentials(t *testing.T) {
	_, err := New(Options{RedisURL: "http://user:supersecretpass@bad-host:6379/0"})
	if err == nil {
		t.Fatal("expected error for invalid redis URL scheme")
	}
	if strings.Contains(err.Error(), "supersecretpass") || strings.Contains(err.Error(), "bad-host") {
		t.Fatalf("error leaked redis URL credentials: %v", err)
	}
}
