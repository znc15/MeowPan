package storage

import (
	"context"
	"net/http"
	"reflect"
	"time"

	"github.com/meowpan/server/internal/domain"
)

type policyProbe struct {
	updatedAt string
	last      domain.ProbeResult
	expires   time.Time
	pending   *probeCall
}

// A probe belongs to all its callers. Even the first caller can leave without
// interrupting other uploads; the last one out cancels the driver's I/O.
type probeCall struct {
	done      chan struct{}
	cancel    context.CancelFunc
	waiters   int
	result    domain.ProbeResult
	updatedAt string
	err       *domain.APIError
}

// LastProbe keeps the last observation visible after its routing TTL expires.
func (r *Registry) LastProbe(id, updatedAt string) *domain.ProbeResult {
	r.probeMu.Lock()
	defer r.probeMu.Unlock()
	p := r.probes[id]
	if p == nil || p.updatedAt != updatedAt || p.last.CheckedAt == "" {
		return nil
	}
	result := p.last
	return &result
}

// InvalidateProbe also detaches any check that started before the write failure.
func (r *Registry) InvalidateProbe(id string) {
	r.probeMu.Lock()
	defer r.probeMu.Unlock()
	delete(r.probes, id)
}

// ProbePolicy always starts a fresh check for a manual request.
func (r *Registry) ProbePolicy(ctx context.Context, id string) (*domain.ProbeResult, *domain.APIError) {
	return r.probePolicy(ctx, id, true)
}

// ProbeWritePolicy reuses health only. Grants and capacity are checked by the caller.
func (r *Registry) ProbeWritePolicy(ctx context.Context, id string) (*domain.ProbeResult, *domain.APIError) {
	return r.probePolicy(ctx, id, false)
}

func (r *Registry) probePolicy(ctx context.Context, id string, force bool) (*domain.ProbeResult, *domain.APIError) {
	if ctx == nil {
		ctx = context.Background()
	}
	row, ae := r.loadDriverPolicy(ctx, id)
	if ae != nil {
		if ae.Code == domain.CodeResourceNotFound {
			r.InvalidateProbe(id)
		}
		return nil, ae
	}
	if row.Enabled != 1 {
		r.InvalidateProbe(id)
		return &domain.ProbeResult{PolicyID: id, Driver: row.Driver, CheckedAt: domain.NowUTC(), Message: "存储策略已停用"}, nil
	}

	r.probeMu.Lock()
	p := r.probes[id]
	if p == nil || p.updatedAt != row.UpdatedAt {
		p = &policyProbe{updatedAt: row.UpdatedAt}
		r.probes[id] = p
	}
	if !force && p.pending == nil && time.Now().Before(p.expires) {
		result := p.last
		r.probeMu.Unlock()
		return &result, nil
	}
	if force || p.pending == nil {
		shared, cancel := context.WithCancel(context.Background())
		p.pending = &probeCall{done: make(chan struct{}), cancel: cancel}
		go r.runProbe(shared, row, p.pending)
	}
	call := p.pending
	call.waiters++
	r.probeMu.Unlock()
	return r.waitProbe(ctx, id, p, call, force)
}

func (r *Registry) waitProbe(ctx context.Context, id string, p *policyProbe, call *probeCall, force bool) (*domain.ProbeResult, *domain.APIError) {
	select {
	case <-ctx.Done():
	case <-call.done:
	}
	r.probeMu.Lock()
	defer r.probeMu.Unlock()
	call.waiters--
	if ctx.Err() != nil {
		if call.waiters == 0 {
			call.cancel()
			if p.pending == call {
				p.pending = nil
			}
		}
		return nil, domain.NewAPIError(http.StatusRequestTimeout, domain.CodeStorageUnavailable, "存储检测已取消", true)
	}
	// Only a live waiter may publish, and only for the latest check.
	if r.probes[id] == p && p.pending == call {
		p.pending = nil
		if call.err == nil {
			p.last = call.result
			p.updatedAt = call.updatedAt
			ttl := 5 * time.Second
			if p.last.Healthy {
				ttl = 30 * time.Second
			}
			p.expires = time.Now().Add(ttl)
		}
	}
	if call.err != nil {
		return nil, call.err
	}
	if force {
		result := call.result
		return &result, nil
	}
	if r.probes[id] != p || p.updatedAt != call.updatedAt || !time.Now().Before(p.expires) {
		return nil, probeChanged()
	}
	result := p.last
	return &result, nil
}

func probeChanged() *domain.APIError {
	return domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "存储策略已更新，请重试", true)
}

func (r *Registry) runProbe(ctx context.Context, row *policyRow, call *probeCall) {
	defer close(call.done)
	defer call.cancel()
	result, driver := r.probeDriver(ctx, row)
	current, ae := r.loadDriverPolicy(ctx, row.ID)
	if ae != nil {
		call.err = ae
		return
	}
	if current.Enabled != 1 || current.UpdatedAt != row.UpdatedAt && !r.probeRefreshedToken(driver, *row, *current) {
		call.err = probeChanged()
		return
	}
	call.updatedAt = current.UpdatedAt
	call.result = result
}

// Cloud token rotation advances updated_at during a check. Accept that version
// only when the stored configuration matches what the driver actually used.
func (r *Registry) probeRefreshedToken(driver domain.StorageDriver, before, after policyRow) bool {
	var source *cloudDriver
	switch d := driver.(type) {
	case *cloudDriver:
		source = d
	case *OneDriveStorageDriver:
		source = d.cfg.source
	}
	if source == nil || before.OptionsJSON == after.OptionsJSON {
		return false
	}
	oldOptions := before.OptionsJSON
	before.UpdatedAt, before.OptionsJSON = after.UpdatedAt, after.OptionsJSON
	if before != after {
		return false
	}
	stored := decryptOptionsMap(parseOptionsJSON(after.OptionsJSON), r.cfg)
	if !reflect.DeepEqual(stored, source.opts) {
		return false
	}
	// token() reloads options from the database before refreshing. Keep edits
	// to the drive, OAuth client or other settings distinct from rotation.
	original := decryptOptionsMap(parseOptionsJSON(oldOptions), r.cfg)
	for _, key := range []string{"access_token", "refresh_token", "expires_at"} {
		delete(original, key)
		delete(stored, key)
	}
	return reflect.DeepEqual(original, stored)
}
