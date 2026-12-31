package egress

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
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
	_ = os.Chmod(b.BinPath, 0o755) // ensure executable on Android/app data dirs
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
	if err := cmd.Start(); err != nil { return "", fmt.Errorf("start wireproxy (%s): %w", b.BinPath, err) }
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

type MasqueBackend struct {
	mu      sync.Mutex
	BinPath string
	DataDir string
	Socks   string
	cmd     *exec.Cmd
}

func (b *MasqueBackend) Name() string { return "masque-usque" }

func (b *MasqueBackend) Start(ctx context.Context) (string, error) {
	b.mu.Lock(); defer b.mu.Unlock()
	if b.Socks != "" && b.cmd != nil && b.cmd.Process != nil { return b.Socks, nil }
	if b.BinPath == "" { return "", fmt.Errorf("usque binary not configured") }
	if err := os.MkdirAll(b.DataDir, 0o755); err != nil { return "", err }
	_ = os.Chmod(b.BinPath, 0o755)
	socks := b.Socks
	if socks == "" { socks = "127.0.0.1:25345" }
	configPath := filepath.Join(b.DataDir, "usque.json")
	// Register if no config exists (usque creates config.json in its working dir).
	if _, err := os.Stat(configPath); err != nil {
		reg := exec.CommandContext(ctx, b.BinPath, "register", "-n", configPath)
		reg.Dir = b.DataDir
		reg.Stdout = os.Stdout
		reg.Stderr = os.Stderr
		if err := reg.Run(); err != nil {
			// Some usque builds use different flags; try default registration.
			reg2 := exec.CommandContext(ctx, b.BinPath, "register")
			reg2.Dir = b.DataDir
			reg2.Stdout = os.Stdout
			reg2.Stderr = os.Stderr
			_ = reg2.Run()
		}
	}
	cmd := exec.CommandContext(ctx, b.BinPath, "socks", "--bind", socks, "-c", configPath)
	cmd.Dir = b.DataDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil { return "", fmt.Errorf("start usque masque (%s): %w", b.BinPath, err) }
	b.cmd = cmd
	b.Socks = socks
	time.Sleep(800 * time.Millisecond)
	return socks, nil
}

func (b *MasqueBackend) Stop() error {
	b.mu.Lock(); defer b.mu.Unlock()
	if b.cmd == nil || b.cmd.Process == nil { return nil }
	_ = b.cmd.Process.Kill()
	_, _ = b.cmd.Process.Wait()
	b.cmd = nil
	return nil
}

func FindMasqueBinary(homeDir string) string {
	if p := strings.TrimSpace(os.Getenv("ANTIGEM_MASQUE_BIN")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() { return p }
	}
	names := []string{"usque", "usque.exe", "libusque.so", "masque", "libmasque.so"}
	if runtime.GOOS == "windows" { names = []string{"usque.exe", "usque", "masque.exe", "masque"} }
	dirs := []string{
		filepath.Join(homeDir, ".antigem_bridge", "bin"),
		filepath.Join(homeDir, "bin"),
	}
	if homeDir != "" { dirs = append(dirs, filepath.Join(filepath.Dir(homeDir), "lib")) }
	if nd := strings.TrimSpace(os.Getenv("ANTIGEM_NATIVE_LIB_DIR")); nd != "" { dirs = append(dirs, nd) }
	for _, ld := range strings.Split(os.Getenv("LD_LIBRARY_PATH"), ":") {
		ld = strings.TrimSpace(ld)
		if ld != "" { dirs = append(dirs, ld) }
	}
	if exe, err := os.Executable(); err == nil { dirs = append(dirs, filepath.Dir(exe)) }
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

func EnsureWireProxyBinary(ctx context.Context, homeDir string) (string, error) {
	if p := FindWireProxyBinary(homeDir); p != "" { return p, nil }
	if homeDir == "" { return "", fmt.Errorf("wireproxy binary not found (no home dir for bootstrap)") }
	destDir := filepath.Join(homeDir, ".antigem_bridge", "bin")
	if err := os.MkdirAll(destDir, 0o755); err != nil { return "", fmt.Errorf("create bin dir: %w", err) }
	name := "wireproxy"
	if runtime.GOOS == "windows" { name = "wireproxy.exe" }
	dest := filepath.Join(destDir, name)

	url := wireproxyReleaseURL()
	if url == "" { return "", fmt.Errorf("wireproxy binary not found; place it at %s (or set ANTIGEM_WIREPROXY_BIN)", dest) }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil { return "", err }
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil { return "", fmt.Errorf("wireproxy download failed: %w (place binary at %s)", err, dest) }
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("wireproxy download status %d from %s (place binary at %s)", resp.StatusCode, url, dest)
	}
	tmp := dest + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil { return "", err }
	_, copyErr := io.Copy(f, io.LimitReader(resp.Body, 64<<20))
	closeErr := f.Close()
	if copyErr != nil { _ = os.Remove(tmp); return "", copyErr }
	if closeErr != nil { _ = os.Remove(tmp); return "", closeErr }
	// If it's a gzipped tarball, extract the wireproxy binary.
	if strings.HasSuffix(url, ".tar.gz") || strings.HasSuffix(url, ".tgz") {
		if err := extractWireProxyTarGz(tmp, dest); err != nil { _ = os.Remove(tmp); return "", fmt.Errorf("extract wireproxy: %w", err) }
		_ = os.Remove(tmp)
	} else {
		if err := os.Rename(tmp, dest); err != nil { _ = os.Remove(tmp); return "", err }
	}
	_ = os.Chmod(dest, 0o755)
	return dest, nil
}

func wireproxyReleaseURL() string {
	// Official wireproxy releases (pufferffish/wireproxy). Best-effort; caller surfaces path on failure.
	arch := runtime.GOARCH
	osName := runtime.GOOS
	switch osName {
	case "android":
		osName = "linux" // android uses linux binaries via termux/app sandbox; ABI matches GOARCH
	case "darwin", "linux", "windows":
	default:
		return ""
	}
	switch arch {
	case "arm64", "amd64":
	default:
		return ""
	}
	// Asset naming convention: wireproxy_<os>_<arch>.tar.gz
	return fmt.Sprintf("https://github.com/pufferffish/wireproxy/releases/latest/download/wireproxy_%s_%s.tar.gz", osName, arch)
}

func extractWireProxyTarGz(archivePath, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil { return err }
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil { return err }
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF { break }
		if err != nil { return err }
		if h.FileInfo().IsDir() { continue }
		base := filepath.Base(h.Name)
		if base != "wireproxy" && base != "wireproxy.exe" { continue }
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil { return err }
		_, copyErr := io.Copy(out, io.LimitReader(tr, 64<<20))
		closeErr := out.Close()
		if copyErr != nil { _ = os.Remove(dest); return copyErr }
		if closeErr != nil { _ = os.Remove(dest); return closeErr }
		return nil
	}
	return fmt.Errorf("wireproxy binary not found in archive")
}

func FindWireProxyBinary(homeDir string) string {
	// Explicit override (useful on Android where the app knows its nativeLibraryDir).
	if p := strings.TrimSpace(os.Getenv("ANTIGEM_WIREPROXY_BIN")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() { return p }
	}
	names := []string{"wireproxy", "wireproxy.exe", "libwireproxy.so"}
	if runtime.GOOS == "windows" { names = []string{"wireproxy.exe", "wireproxy"} }
	dirs := []string{
		filepath.Join(homeDir, ".antigem_bridge", "bin"),
		filepath.Join(homeDir, "bin"),
	}
	// Android app-private dirs (homeDir is usually app files dir).
	if homeDir != "" {
		dirs = append(dirs, filepath.Join(homeDir, "bin"))
		dirs = append(dirs, filepath.Join(filepath.Dir(homeDir), "lib")) // sometimes native libs
	}
	if nd := strings.TrimSpace(os.Getenv("ANTIGEM_NATIVE_LIB_DIR")); nd != "" { dirs = append(dirs, nd) }
	for _, ld := range strings.Split(os.Getenv("LD_LIBRARY_PATH"), ":") {
		ld = strings.TrimSpace(ld)
		if ld != "" { dirs = append(dirs, ld) }
	}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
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
