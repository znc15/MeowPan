package jobs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// ManagedAria2Settings is the operator-controlled configuration of the local
// aria2c process MeowPan starts itself. A blank secret is generated on start.
type ManagedAria2Settings struct {
	BinaryPath  string `json:"binary_path"`
	RPCPort     int    `json:"rpc_port"`
	RPCSecret   string `json:"rpc_secret"`
	DownloadDir string `json:"download_dir"`
}

// ManagedAria2Status is the DTO returned by every managed endpoint. It never
// carries the RPC secret.
type ManagedAria2Status struct {
	Available   bool   `json:"available"`
	Running     bool   `json:"running"`
	BinaryPath  string `json:"binary_path,omitempty"`
	RPCPort     int    `json:"rpc_port,omitempty"`
	RPCURL      string `json:"rpc_url,omitempty"`
	DownloadDir string `json:"download_dir,omitempty"`
	PID         int    `json:"pid,omitempty"`
	LastError   string `json:"last_error,omitempty"`
}

const (
	defaultAria2Port       = 6800
	managedAria2SettingKey = "aria2_managed"
)

type managedAria2Persisted struct {
	BinaryPath  string `json:"binary_path"`
	RPCPort     int    `json:"rpc_port"`
	DownloadDir string `json:"download_dir"`
	AutoStart   bool   `json:"auto_start"`
	SecretEnc   string `json:"secret_enc"`
}

// ManagedAria2 owns the lifecycle of one aria2c child process per server
// process. Every exported method is safe for concurrent use.
type ManagedAria2 struct {
	db  *db.DB
	cfg *config.Config

	mu          sync.Mutex
	cmd         *exec.Cmd
	cancel      context.CancelFunc
	done        chan struct{}
	settings    ManagedAria2Settings
	binary      string
	rpcURL      string
	port        int
	secret      string
	savedSecret string
	autoStart   bool
	loaded      bool
	lastErr     string
}

// Peer builds an RPC client for the running managed process. When the child is
// not running but an aria2c already answers on the saved endpoint with the
// saved secret, Peer connects to that instance instead of failing.
func (m *ManagedAria2) Peer() (*btPeer, error) {
	m.mu.Lock()
	if m.cmd != nil && m.rpcURL != "" {
		n := taskNode{
			nodeConfig: nodeConfig{Name: "内置 Aria2", Engine: "aria2", Endpoint: m.rpcURL, Enabled: true, RemoteDir: m.settings.DownloadDir},
			ID:         managedNodeID,
			secret:     m.secret,
		}
		m.mu.Unlock()
		return newPeer(n), nil
	}
	m.loadLocked(context.Background())
	rpcURL := m.rpcURL
	secret := m.secret
	if secret == "" {
		secret = m.savedSecret
	}
	remoteDir := m.settings.DownloadDir
	m.mu.Unlock()
	if rpcURL == "" {
		return nil, errors.New("内置 Aria2 未运行")
	}
	n := taskNode{
		nodeConfig: nodeConfig{Name: "内置 Aria2", Engine: "aria2", Endpoint: rpcURL, Enabled: true, RemoteDir: remoteDir},
		ID:         managedNodeID,
		secret:     secret,
	}
	peer := newPeer(n)
	if !aria2EndpointReady(rpcURL, secret) {
		return nil, errors.New("内置 Aria2 未运行")
	}
	return peer, nil
}

func NewManagedAria2(database *db.DB, cfg *config.Config) *ManagedAria2 {
	return &ManagedAria2{db: database, cfg: cfg}
}

var aria2FallbackPaths = []string{
	"/usr/bin/aria2c",
	"/usr/local/bin/aria2c",
	"/bin/aria2c",
	"/snap/bin/aria2c",
	"/opt/homebrew/bin/aria2c",
}

// locateBinary resolves aria2c from an explicit path, PATH, or common Unix
// install locations because systemd units often run with a minimal PATH.
func locateAria2Binary(explicit string) (string, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		if path, err := exec.LookPath(explicit); err == nil {
			return path, nil
		}
		if st, err := os.Stat(explicit); err == nil && !st.IsDir() && (runtime.GOOS == "windows" || st.Mode()&0o111 != 0) {
			return explicit, nil
		}
		return "", errors.New("指定的 aria2c 路径不可用")
	}
	if path, err := exec.LookPath("aria2c"); err == nil {
		return path, nil
	}
	for _, candidate := range aria2FallbackPaths {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", errors.New("未找到 aria2c，请安装或填写程序路径")
}

// rpcSecret keeps the configured secret or mints one so the managed process
// and the legacy node always agree.
func rpcSecret(candidate string) (string, error) {
	if secret := strings.TrimSpace(candidate); secret != "" {
		return secret, nil
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", errors.New("无法生成 Aria2 密钥")
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// loadLocked loads the persisted managed configuration once. Caller holds m.mu.
func (m *ManagedAria2) loadLocked(ctx context.Context) {
	if m.loaded {
		return
	}
	m.loaded = true
	if m.db == nil {
		return
	}
	qctx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		qctx, cancel = context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
	}
	var raw string
	if err := m.db.QueryRow(qctx, `SELECT value_json FROM system_settings WHERE key=?`, managedAria2SettingKey).Scan(&raw); err != nil {
		return
	}
	var stored managedAria2Persisted
	if json.Unmarshal([]byte(raw), &stored) != nil {
		return
	}
	m.settings.BinaryPath = strings.TrimSpace(stored.BinaryPath)
	m.settings.DownloadDir = strings.TrimSpace(stored.DownloadDir)
	if stored.RPCPort >= 1 && stored.RPCPort <= 65535 {
		m.settings.RPCPort = stored.RPCPort
		m.port = stored.RPCPort
		if m.rpcURL == "" {
			m.rpcURL = "http://127.0.0.1:" + strconv.Itoa(stored.RPCPort) + "/jsonrpc"
		}
	}
	m.autoStart = stored.AutoStart
	if stored.SecretEnc != "" && m.cfg != nil {
		if secret, err := m.cfg.OpenSecret(stored.SecretEnc, managedAria2SettingKey); err == nil {
			m.savedSecret = secret
		}
	}
}

func (m *ManagedAria2) ensureLoaded(ctx context.Context) {
	m.mu.Lock()
	m.loadLocked(ctx)
	m.mu.Unlock()
}

func (m *ManagedAria2) statusLocked() ManagedAria2Status {
	st := ManagedAria2Status{
		Running:     m.cmd != nil,
		BinaryPath:  m.binary,
		RPCPort:     m.port,
		RPCURL:      m.rpcURL,
		DownloadDir: m.settings.DownloadDir,
		LastError:   m.lastErr,
	}
	if st.RPCPort == 0 {
		st.RPCPort = m.settings.RPCPort
	}
	if st.RPCURL == "" && st.RPCPort > 0 {
		st.RPCURL = "http://127.0.0.1:" + strconv.Itoa(st.RPCPort) + "/jsonrpc"
	}
	if st.BinaryPath == "" {
		if path, err := locateAria2Binary(m.settings.BinaryPath); err == nil {
			st.BinaryPath, st.Available = path, true
		} else if configured := strings.TrimSpace(m.settings.BinaryPath); configured != "" {
			st.BinaryPath = configured
		}
	} else {
		st.Available = true
	}
	if st.Running && m.cmd.Process != nil {
		st.PID = m.cmd.Process.Pid
	}
	return st
}

// Status reports the live process plus the configured endpoint without
// touching the child process.
func (m *ManagedAria2) Status() ManagedAria2Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked(context.Background())
	return m.statusLocked()
}

func aria2Args(port int, secret, dir string) []string {
	if dir = strings.TrimSpace(dir); dir == "" {
		dir = "."
	}
	return []string{
		"--enable-rpc",
		"--rpc-listen-all=false",
		"--rpc-listen-port=" + strconv.Itoa(port),
		"--rpc-secret=" + secret,
		"--dir=" + dir,
		"--continue=true",
		"--max-concurrent-downloads=5",
		"--summary-interval=0",
	}
}

func (m *ManagedAria2) persist(ctx context.Context, autoStart bool) error {
	if m.db == nil || m.cfg == nil {
		return nil
	}
	m.mu.Lock()
	stored := managedAria2Persisted{
		BinaryPath:  m.settings.BinaryPath,
		RPCPort:     m.port,
		DownloadDir: m.settings.DownloadDir,
		AutoStart:   autoStart,
	}
	if stored.RPCPort == 0 {
		stored.RPCPort = m.settings.RPCPort
	}
	secret := m.secret
	if secret == "" {
		secret = m.savedSecret
	}
	m.mu.Unlock()
	if secret != "" {
		sealed, err := m.cfg.Seal(secret, managedAria2SettingKey)
		if err != nil {
			return errors.New("无法保存 Aria2 密钥")
		}
		stored.SecretEnc = sealed
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	return m.db.WithTx(ctx, func(tx *db.Tx) error {
		return db.PutSetting(ctx, tx, managedAria2SettingKey, stored, "", domain.NowUTC())
	})
}

func aria2EndpointReady(rpcURL, secret string) bool {
	if strings.TrimSpace(rpcURL) == "" {
		return false
	}
	n := taskNode{
		nodeConfig: nodeConfig{Name: "内置 Aria2", Engine: "aria2", Endpoint: rpcURL, Enabled: true},
		ID:         managedNodeID,
		secret:     secret,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	_, _, err := newPeer(n).ariaVersion(ctx)
	return err == nil
}

// Start launches aria2c and republishes the legacy-aria2 settings so MeowPan
// can immediately submit downloads through the built-in engine.
func (m *ManagedAria2) Start(ctx context.Context, in ManagedAria2Settings) (ManagedAria2Status, error) {
	if m.cfg == nil {
		return m.fail(errors.New("下载服务未配置"))
	}
	m.ensureLoaded(ctx)
	m.mu.Lock()
	savedPort := m.port
	if savedPort == 0 {
		savedPort = m.settings.RPCPort
	}
	savedSecret := m.savedSecret
	m.mu.Unlock()
	if in.RPCPort == 0 {
		if savedPort >= 1 && savedPort <= 65535 {
			in.RPCPort = savedPort
		} else {
			in.RPCPort = defaultAria2Port
		}
	}
	if in.RPCPort < 1 || in.RPCPort > 65535 {
		return m.fail(errors.New("RPC 端口应为 1 至 65535"))
	}
	in.BinaryPath = strings.TrimSpace(in.BinaryPath)
	in.DownloadDir = strings.TrimSpace(in.DownloadDir)
	if in.DownloadDir == "" {
		dir := filepath.Join(m.cfg.DataDir, "aria2")
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		in.DownloadDir = dir
	}
	if !filepath.IsAbs(in.DownloadDir) {
		return m.fail(errors.New("下载目录需使用绝对路径"))
	}
	if in.RPCSecret == "" {
		in.RPCSecret = savedSecret
	}
	binary, err := locateAria2Binary(in.BinaryPath)
	if err != nil {
		return m.fail(err)
	}
	secret, err := rpcSecret(in.RPCSecret)
	if err != nil {
		return m.fail(err)
	}
	if err = os.MkdirAll(in.DownloadDir, 0o750); err != nil {
		return m.fail(errors.New("无法创建下载目录"))
	}

	m.mu.Lock()
	if m.cmd != nil {
		st := m.statusLocked()
		m.mu.Unlock()
		return st, nil
	}
	m.mu.Unlock()

	rpcURL := "http://127.0.0.1:" + strconv.Itoa(in.RPCPort) + "/jsonrpc"
	if aria2EndpointReady(rpcURL, secret) {
		m.mu.Lock()
		if m.cmd == nil {
			m.settings, m.binary, m.port, m.secret = in, binary, in.RPCPort, secret
			m.rpcURL, m.savedSecret, m.lastErr, m.autoStart = rpcURL, secret, "", true
			m.mu.Unlock()
			if err = m.persist(ctx, true); err != nil {
				return m.Status(), err
			}
			return m.Status(), nil
		}
		st := m.statusLocked()
		m.mu.Unlock()
		return st, nil
	}

	m.mu.Lock()
	if m.cmd != nil {
		st := m.statusLocked()
		m.mu.Unlock()
		return st, nil
	}
	m.settings, m.binary, m.port, m.secret = in, binary, in.RPCPort, secret
	m.savedSecret = secret
	m.rpcURL = rpcURL
	runCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(runCtx, binary, aria2Args(in.RPCPort, secret, in.DownloadDir)...)
	done := make(chan struct{})
	m.cmd, m.cancel, m.done, m.lastErr = cmd, cancel, done, ""
	m.mu.Unlock()

	if err = cmd.Start(); err != nil {
		cancel()
		m.clearIf(cmd, nil)
		return m.Status(), m.failLocked(errors.New("启动 aria2c 失败"))
	}
	go func() {
		err := cmd.Wait()
		m.clearIf(cmd, err)
		close(done)
	}()
	if err = m.publishSettings(ctx, in.RPCPort, secret, in.DownloadDir); err != nil {
		_ = m.stop(false)
		return m.Status(), err
	}
	m.mu.Lock()
	m.autoStart = true
	m.mu.Unlock()
	if err = m.persist(ctx, true); err != nil {
		return m.Status(), err
	}
	return m.Status(), nil
}

// publishSettings writes the legacy aria2 settings the download worker reads.
func (m *ManagedAria2) publishSettings(ctx context.Context, port int, secret, dir string) error {
	if m.cfg == nil {
		return errors.New("无法保存 Aria2 设置")
	}
	sealed, err := m.cfg.Seal(secret, "aria2")
	if err != nil {
		// Never surface the sealer error: it can quote the plaintext secret.
		return errors.New("无法保存 Aria2 密钥")
	}
	rpcURL := "http://127.0.0.1:" + strconv.Itoa(port) + "/jsonrpc"
	return m.db.WithTx(ctx, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if err := db.PutSetting(ctx, tx, "aria2_enabled", true, "", now); err != nil {
			return err
		}
		if err := db.PutSetting(ctx, tx, "aria2_rpc_url", rpcURL, "", now); err != nil {
			return err
		}
		if err := db.PutSetting(ctx, tx, "secret:aria2", sealed, "", now); err != nil {
			return err
		}
		if dir = strings.TrimSpace(dir); dir == "" {
			return nil
		}
		var raw string
		if err := tx.QueryRow(ctx, "SELECT config_json FROM offline_nodes WHERE id=?", legacyAria).Scan(&raw); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		var cfg nodeConfig
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			return err
		}
		cfg.RemoteDir = filepath.ToSlash(dir)
		encoded, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE offline_nodes SET config_json=?,updated_at=? WHERE id=?", string(encoded), now, legacyAria)
		return err
	})
}

// Stop terminates the managed process, marks auto_start false, and saves it.
func (m *ManagedAria2) Stop() error {
	return m.stop(true)
}

func (m *ManagedAria2) stop(markStopped bool) error {
	m.mu.Lock()
	if !m.loaded {
		m.loadLocked(context.Background())
	}
	cmd, cancel, done := m.cmd, m.cancel, m.done
	m.cmd, m.cancel, m.done = nil, nil, nil
	if markStopped {
		m.autoStart = false
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if cmd != nil {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		if done != nil {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		}
	}
	if markStopped {
		if err := m.persist(context.Background(), false); err != nil {
			return err
		}
	}
	return nil
}

func (m *ManagedAria2) Restart(ctx context.Context, in ManagedAria2Settings) (ManagedAria2Status, error) {
	if err := m.stop(false); err != nil {
		return m.Status(), err
	}
	return m.Start(ctx, in)
}

// Shutdown releases the child process when the server stops without clearing
// the persisted auto_start preference.
func (m *ManagedAria2) Shutdown() error { return m.stop(false) }

// maybeAutoStart starts the managed aria2c when the persisted configuration
// requests it and the binary is available.
func (m *ManagedAria2) maybeAutoStart(ctx context.Context) error {
	m.ensureLoaded(ctx)
	m.mu.Lock()
	if !m.autoStart || m.cmd != nil {
		m.mu.Unlock()
		return nil
	}
	in := ManagedAria2Settings{
		BinaryPath:  m.settings.BinaryPath,
		RPCPort:     m.port,
		RPCSecret:   m.savedSecret,
		DownloadDir: m.settings.DownloadDir,
	}
	if in.RPCPort == 0 {
		in.RPCPort = m.settings.RPCPort
	}
	m.mu.Unlock()
	if in.RPCPort == 0 {
		in.RPCPort = defaultAria2Port
	}
	secret, err := rpcSecret(in.RPCSecret)
	if err != nil {
		return err
	}
	rpcURL := "http://127.0.0.1:" + strconv.Itoa(in.RPCPort) + "/jsonrpc"
	if aria2EndpointReady(rpcURL, secret) {
		return nil
	}
	if _, err = locateAria2Binary(in.BinaryPath); err != nil {
		return err
	}
	_, err = m.Start(ctx, in)
	return err
}

// fail records a start failure; the message carries no secret material.
func (m *ManagedAria2) fail(err error) (ManagedAria2Status, error) {
	return m.Status(), m.failLocked(err)
}

func (m *ManagedAria2) failLocked(err error) error {
	m.mu.Lock()
	m.lastErr = err.Error()
	m.mu.Unlock()
	return err
}

// clearIf drops the state of cmd only while it is still the current process,
// so a late-waking child cannot erase a controller that has already restarted.
func (m *ManagedAria2) clearIf(cmd *exec.Cmd, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd != cmd {
		return
	}
	m.cmd, m.cancel, m.done = nil, nil, nil
	if err != nil {
		m.lastErr = "aria2c 已退出"
	}
}

// ManagedAria2 returns the per-runner managed controller. It is created on
// first use and cached, so the admin routes and the worker share one child.
func (r *Runner) ManagedAria2() *ManagedAria2 {
	if v, ok := managedControllers.Load(r); ok {
		return v.(*ManagedAria2)
	}
	m := NewManagedAria2(r.db, r.offlineConfig())
	actual, _ := managedControllers.LoadOrStore(r, m)
	return actual.(*ManagedAria2)
}

// ShutdownManaged stops every managed child; call it during server shutdown.
func ShutdownManaged() {
	managedControllers.Range(func(key, value any) bool {
		_ = value.(*ManagedAria2).Shutdown()
		managedControllers.Delete(key)
		return true
	})
}

var managedControllers sync.Map

// offlineConfig exposes the sealed-key config the offline engine already holds.
func (r *Runner) offlineConfig() *config.Config {
	if r.offline == nil {
		return nil
	}
	return r.offline.cfg
}
