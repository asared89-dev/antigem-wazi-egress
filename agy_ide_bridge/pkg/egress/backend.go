package egress

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type TunnelBackend interface {
	Start(ctx context.Context) (socksAddr string, err error)
	Stop() error
	Name() string
}

type WireProxyBackend struct {
	mu       sync.Mutex
	BinPath  string
	Config   string
	DataDir  string
	Socks    string
	cmd      *exec.Cmd
}

func (b *WireProxyBackend) Name() string { return "wireproxy" }

func (b *WireProxyBackend) Start(ctx context.Context) (string, error) {
	b.mu.Lock(); defer b.mu.Unlock()
	if b.Socks != "" && b.cmd != nil && b.cmd.Process != nil { return b.Socks, nil }
	if b.BinPath == "" { return "", fmt.Errorf("wireproxy binary not configured") }
	if b.Config == "" { return "", fmt.Errorf("wireproxy config missing") }
	if err := os.MkdirAll(b.DataDir, 0o755); err != nil { return "", err }
	cfgPath := filepath.Join(b.DataDir, "wireproxy.conf")
	// wireproxy config: WG config + [Socks5] section
	socks := b.Socks
	if socks == "" { socks = "127.0.0.1:25344" }
	cfg := b.Config
	if !strings.Contains(strings.ToLower(cfg), "[socks5]") {
		cfg = cfg + fmt.Sprintf("\n[Socks5]\nBindAddress = %s\n", socks)
	}
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil { return "", err }
	cmd := exec.CommandContext(ctx, b.BinPath, "-c", cfgPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil { return "", fmt.Errorf("start wireproxy: %w", err) }
	b.cmd = cmd
	b.Socks = socks
	// wait briefly for listen
	time.Sleep(500 * time.Millisecond)
	return socks, nil
}

func (b *WireProxyBackend) Stop() error {
	b.mu.Lock(); defer b.mu.Unlock()
	if b.cmd == nil || b.cmd.Process == nil { return nil }
	_ = b.cmd.Process.Kill()
	_, _ = b.cmd.Process.Wait()
	b.cmd = nil
	return nil
}

func FindWireProxyBinary(homeDir string) string {
	names := []string{"wireproxy", "wireproxy.exe"}
	if runtime.GOOS == "windows" { names = []string{"wireproxy.exe", "wireproxy"} }
	dirs := []string{
		filepath.Join(homeDir, ".antigem_bridge", "bin"),
		filepath.Join(homeDir, "bin"),
	}
	for _, d := range dirs {
		for _, n := range names {
			p := filepath.Join(d, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() { return p }
		}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil { return p }
	}
	return ""
}
