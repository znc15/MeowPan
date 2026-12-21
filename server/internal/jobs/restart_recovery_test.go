package jobs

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

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/domain"
)

func TestGracefulShutdownPreservesProgressStageResultAndAttempt(t *testing.T) {
	env := newJobsEnv(t)
	ctx1, cancel1 := context.WithCancel(env.ctx)

	const checkpointJSON = `{"processed":42,"total":100}`
	inFlight := make(chan struct{})
	var runs atomic.Int32

	// Register SSE subscriber to confirm NO failed event is broadcast during graceful shutdown.
	sub := &subscriber{userID: "usr-a", ch: make(chan domain.JobDTO, 16)}
	env.runner.subscribe(sub)
	defer env.runner.unsubscribe(sub)

	env.runner.RegisterHandler("archive_bundle", func(ctx context.Context, payload map[string]any) error {
		n := runs.Add(1)
		if n == 1 {
			jobID, _ := ctx.Value(ctxKeyJobID).(string)
			attempt, _ := ctx.Value(ctxKeyAttempt).(int)
			if _, err := env.db.Exec(ctx, `
				UPDATE jobs SET stage = 'compressing', progress = 64, result_json = ?, updated_at = ?
				WHERE id = ? AND status = 'running' AND attempt = ?
			`, checkpointJSON, domain.NowUTC(), jobID, attempt); err != nil {
				return err
			}
			close(inFlight)
			<-ctx.Done()
			return ctx.Err()
		}
		// Second run after restart sees preserved stage/progress/result and finishes cleanly.
		return nil
	})

	var wg1 sync.WaitGroup
	wg1.Go(func() { env.runner.Start(ctx1) })

	jobID, err := env.runner.Enqueue(env.ctx, "usr-a", "archive_bundle", map[string]any{"name": "docs.zip"}, "req-graceful")
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-inFlight:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not reach checkpoint")
	}

	// Simulate graceful SIGTERM shutdown.
	cancel1()
	wg1.Wait()

	// Inspect DB right after shutdown: queued, attempt rolled back to 0, stage/progress/result preserved, zero errors.
	row, err := env.runner.loadJobRow(env.ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != domain.JobQueued || row.Stage != "compressing" || row.Progress != 64 ||
		row.Attempt != 0 || row.LeaseUntil != "" || row.ErrorCode != "" || row.ErrorMessage != "" ||
		row.ResultJSON != checkpointJSON {
		t.Fatalf("unexpected job state after graceful shutdown: %+v", row)
	}

	// Confirm no failed SSE event was broadcast.
	for {
		select {
		case ev := <-sub.ch:
			if ev.Status == domain.JobFailed || ev.Stage == "failed" || ev.ErrorCode != "" {
				t.Fatalf("unexpected failed SSE broadcast during shutdown: %+v", ev)
			}
		default:
			goto doneDrain
		}
	}
doneDrain:

	// Start a fresh Runner (simulating new server process after restart) and verify seamless resume.
	runner2 := NewRunner(env.db, env.registry, nil)
	runner2.PollInterval = 5 * time.Millisecond
	var resumedStage string
	var resumedProgress int
	var resumedResult string
	var resumedAttempt int
	runner2.RegisterHandler("archive_bundle", func(ctx context.Context, payload map[string]any) error {
		r, err := runner2.loadJobRow(ctx, jobID)
		if err != nil {
			return err
		}
		resumedStage = r.Stage
		resumedProgress = r.Progress
		resumedResult = r.ResultJSON
		resumedAttempt = r.Attempt
		return nil
	})

	ctx2, cancel2 := context.WithCancel(env.ctx)
	var wg2 sync.WaitGroup
	wg2.Go(func() { runner2.Start(ctx2) })
	defer func() { cancel2(); wg2.Wait() }()

	snap := env.waitStatus(jobID, domain.JobSucceeded, 2*time.Second)
	if snap.Progress != 100 || snap.Stage != "completed" || snap.Attempt != 1 {
		t.Fatalf("unexpected resumed completion: %+v", snap)
	}
	if resumedStage != "compressing" || resumedProgress != 64 || resumedResult != checkpointJSON || resumedAttempt != 1 {
		t.Fatalf("resumed handler saw stage=%q progress=%d result=%q attempt=%d", resumedStage, resumedProgress, resumedResult, resumedAttempt)
	}
}

func TestLeaseHeartbeatExtendsLongRunningJob(t *testing.T) {
	env := newJobsEnv(t)
	env.runner.LeaseDuration = 120 * time.Millisecond

	started := make(chan struct{})
	release := make(chan struct{})
	env.runner.RegisterHandler("long_job", func(ctx context.Context, payload map[string]any) error {
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	env.startWorker()

	jobID, err := env.runner.Enqueue(env.ctx, "usr-a", "long_job", nil, "req-lease")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("long_job did not start")
	}

	first, err := env.runner.loadJobRow(env.ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	env.waitCondition("lease renewed for generic job", 2*time.Second, func() bool {
		cur, err := env.runner.loadJobRow(env.ctx, jobID)
		return err == nil && cur.Status == domain.JobRunning && cur.LeaseUntil != "" && cur.LeaseUntil != first.LeaseUntil
	})
	close(release)
	env.waitStatus(jobID, domain.JobSucceeded, 2*time.Second)
}

// ---------- Minimal in-process RESP2 server for crash-recovery test ----------

type miniRedis struct {
	ln     net.Listener
	mu     sync.Mutex
	data   map[string]string
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup
}

func startMiniRedis(t *testing.T) *miniRedis {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mini redis: %v", err)
	}
	m := &miniRedis{
		ln:    ln,
		data:  make(map[string]string),
		conns: make(map[net.Conn]struct{}),
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			m.mu.Lock()
			if m.closed {
				m.mu.Unlock()
				_ = c.Close()
				return
			}
			m.conns[c] = struct{}{}
			m.mu.Unlock()
			m.wg.Add(1)
			go m.serve(c)
		}
	}()
	t.Cleanup(func() {
		m.mu.Lock()
		m.closed = true
		_ = m.ln.Close()
		for c := range m.conns {
			_ = c.Close()
		}
		m.mu.Unlock()
		m.wg.Wait()
	})
	return m
}

func (m *miniRedis) url() string { return "redis://" + m.ln.Addr().String() + "/0" }

func (m *miniRedis) serve(conn net.Conn) {
	defer m.wg.Done()
	defer func() {
		m.mu.Lock()
		delete(m.conns, conn)
		m.mu.Unlock()
		_ = conn.Close()
	}()
	r := bufio.NewReader(conn)
	readArgs := func() ([]string, error) {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if len(line) == 0 || line[0] != '*' {
			return nil, errors.New("expected array")
		}
		n, err := strconv.Atoi(line[1:])
		if err != nil || n < 0 {
			return nil, errors.New("bad len")
		}
		out := make([]string, 0, n)
		for range n {
			hdr, err := r.ReadString('\n')
			if err != nil {
				return nil, err
			}
			hdr = strings.TrimRight(hdr, "\r\n")
			blen, err := strconv.Atoi(strings.TrimPrefix(hdr, "$"))
			if err != nil || blen < 0 {
				return nil, errors.New("bad bulk")
			}
			buf := make([]byte, blen+2)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil, err
			}
			out = append(out, string(buf[:blen]))
		}
		return out, nil
	}
	for {
		args, err := readArgs()
		if err != nil || len(args) == 0 {
			return
		}
		switch strings.ToUpper(args[0]) {
		case "PING":
			_, _ = conn.Write([]byte("+PONG\r\n"))
		case "AUTH", "SELECT", "CLIENT":
			_, _ = conn.Write([]byte("+OK\r\n"))
		case "GET":
			m.mu.Lock()
			v, ok := m.data[args[1]]
			m.mu.Unlock()
			if !ok {
				_, _ = conn.Write([]byte("$-1\r\n"))
			} else {
				_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(v), v)
			}
		case "SET":
			m.mu.Lock()
			m.data[args[1]] = args[2]
			m.mu.Unlock()
			_, _ = conn.Write([]byte("+OK\r\n"))
		case "DEL":
			n := 0
			m.mu.Lock()
			for _, k := range args[1:] {
				if _, ok := m.data[k]; ok {
					delete(m.data, k)
					n++
				}
			}
			m.mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", n)
		case "SUBSCRIBE":
			for _, ch := range args[1:] {
				_, _ = fmt.Fprintf(conn, "*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:1\r\n", len(ch), ch)
			}
		case "PUBLISH":
			_, _ = conn.Write([]byte(":0\r\n"))
		default:
			_, _ = conn.Write([]byte("-ERR unknown command " + args[0] + "\r\n"))
		}
	}
}

func TestCrashRecoveryReclaimsDeadWorkerJobImmediately(t *testing.T) {
	env := newJobsEnv(t)
	srv := startMiniRedis(t)

	c, err := cache.New(cache.Options{RedisURL: srv.url(), RedisPrefix: "mp:", L1MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	// Seed a running job whose DB lease is still 55 seconds in the future,
	// owned in Redis by a dead worker ("wrk-dead-process") whose worker:wrk-dead-process key is gone!
	const deadWorkerID = "wrk-dead-process"
	const jobID = "job-crashed-1"
	const savedResult = `{"files_done":7,"total_files":10}`
	futureLease := time.Now().UTC().Add(55 * time.Second).Format(time.RFC3339Nano)
	nowStr := domain.NowUTC()
	if _, err := env.db.Exec(env.ctx, `
		INSERT INTO jobs (id, user_id, kind, status, stage, attempt, max_attempts, lease_until, progress, payload_json, result_json, error_code, error_message, request_id, created_at, updated_at)
		VALUES (?, 'usr-a', 'archive_bundle', 'running', 'importing', 1, 5, ?, 70, '{}', ?, '', '', 'req-crash', ?, ?)
	`, jobID, futureLease, savedResult, nowStr, nowStr); err != nil {
		t.Fatal(err)
	}
	if !c.SetL2(env.ctx, jobLeaseKey(jobID), []byte(deadWorkerID), time.Minute) {
		t.Fatalf("failed to seed joblease in mock redis (ping=%v errors=%d)", c.Ping(env.ctx), c.RedisErrors.Load())
	}

	// Start a new Runner with a LONG LeaseDuration (60s): it must reclaim immediately (~100ms), NOT wait 60s!
	runner := NewRunner(env.db, env.registry, nil)
	runner.PollInterval = 10 * time.Millisecond
	runner.LeaseDuration = 60 * time.Second
	runner.UseCache(c)

	var seenStage string
	var seenProgress int
	var seenAttempt int
	var seenResult string
	runner.RegisterHandler("archive_bundle", func(ctx context.Context, payload map[string]any) error {
		row, err := runner.loadJobRow(ctx, jobID)
		if err != nil {
			return err
		}
		seenStage = row.Stage
		seenProgress = row.Progress
		seenAttempt = row.Attempt
		seenResult = row.ResultJSON
		return nil
	})

	startAt := time.Now()
	ctx, cancel := context.WithCancel(env.ctx)
	var wg sync.WaitGroup
	wg.Go(func() { runner.Start(ctx) })
	defer func() { cancel(); wg.Wait() }()

	snap := env.waitStatus(jobID, domain.JobSucceeded, 2*time.Second)
	elapsed := time.Since(startAt)
	if elapsed > 2*time.Second {
		t.Fatalf("crash recovery took %v, expected immediate reclaim", elapsed)
	}
	if snap.Progress != 100 || snap.Stage != "completed" || snap.Attempt != 1 {
		t.Fatalf("unexpected completed snapshot: %+v", snap)
	}
	if seenStage != "importing" || seenProgress != 70 || seenAttempt != 1 || seenResult != savedResult {
		t.Fatalf("reclaimed job lost checkpoint: stage=%q progress=%d attempt=%d result=%q", seenStage, seenProgress, seenAttempt, seenResult)
	}
}
