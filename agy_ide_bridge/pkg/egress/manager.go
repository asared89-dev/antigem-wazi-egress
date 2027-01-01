package egress

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type ExitProfile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"` // direct|http|socks5
	ProxyURL string `json:"proxy_url,omitempty"`
	Note     string `json:"note,omitempty"`
}

type Status struct {
	Enabled        bool      `json:"enabled"`
	AutoRotate     bool      `json:"auto_rotate"`
	AutoResume     bool      `json:"auto_resume"`
	ZeroSetup      bool      `json:"zero_setup"`
	GatewayAddr    string    `json:"gateway_addr,omitempty"`
	CurrentExit    string    `json:"current_exit,omitempty"`
	CurrentProfile string    `json:"current_profile_id,omitempty"`
	LastRotationAt string    `json:"last_rotation_at,omitempty"`
	LastError      string    `json:"last_error,omitempty"`
	Rotations      int       `json:"rotations"`
	ResumedTurns   int       `json:"resumed_turns"`
	LimitHits      int       `json:"limit_hits"`
	Note           string    `json:"note,omitempty"`
}

type Manager struct {
	mu        sync.Mutex
	status    Status
	profiles  []ExitProfile
	active    int
	gateway   *http.Server
	gatewayLn net.Listener
	client    *http.Client // direct client for provisioning/health

	homeDir     string
	warpProfile *WarpProfile
	backend     TunnelBackend
}

func New() *Manager { return NewWithHome("") }

func NewWithHome(homeDir string) *Manager {
	m := &Manager{homeDir: homeDir, status: Status{
		Enabled:    false,
		AutoRotate: true,
		AutoResume: true,
		ZeroSetup:  true,
		CurrentExit: "direct",
		CurrentProfile: "direct",
		Note:       "Egress ready (direct). Add/provision WARP exit to enable rotation.",
	}, client: &http.Client{Timeout: 15 * time.Second}}
	m.profiles = m.defaultProfiles()
	return m
}

func (m *Manager) defaultProfiles() []ExitProfile {
	profiles := []ExitProfile{{ID: "direct", Name: "Direct", Type: "direct", Note: "No egress proxy"}}
	// Zero-setup: pick up env-provided exits (common for WARP local proxy / userspace tunnel sidecar).
	for _, kv := range []struct{ env, typ, name string }{
		{"ANTIGEM_WARP_PROXY", "http", "WARP Proxy"},
		{"ANTIGEM_EGRESS_PROXY", "http", "Egress Proxy"},
		{"ALL_PROXY", "http", "ALL_PROXY"},
		{"HTTPS_PROXY", "http", "HTTPS_PROXY"},
		{"HTTP_PROXY", "http", "HTTP_PROXY"},
	} {
		v := strings.TrimSpace(os.Getenv(kv.env))
		if v == "" { continue }
		if strings.HasPrefix(v, "socks5://") || strings.HasPrefix(v, "socks5h://") { kv.typ = "socks5" }
		profiles = append(profiles, ExitProfile{ID: "env-" + kv.env, Name: kv.name, Type: kv.typ, ProxyURL: v, Note: "from " + kv.env})
	}
	// Common local WARP client proxy ports (if user runs Cloudflare WARP app / warp-svc proxy mode).
	profiles = append(profiles,
		ExitProfile{ID: "warp-local-8086", Name: "WARP local 8086", Type: "socks5", ProxyURL: "socks5://127.0.0.1:8086", Note: "common local WARP proxy"},
		ExitProfile{ID: "warp-local-40000", Name: "WARP local 40000", Type: "socks5", ProxyURL: "socks5://127.0.0.1:40000", Note: "common local WARP proxy"},
	)
	return dedupeProfiles(profiles)
}

func dedupeProfiles(in []ExitProfile) []ExitProfile {
	seen := map[string]bool{}
	out := make([]ExitProfile, 0, len(in))
	for _, p := range in {
		k := p.Type + "|" + p.ProxyURL + "|" + p.ID
		if seen[k] { continue }
		seen[k] = true
		out = append(out, p)
	}
	return out
}

func (m *Manager) Status() Status { m.mu.Lock(); defer m.mu.Unlock(); return m.status }

func (m *Manager) SetEnabled(v bool) Status {
	m.mu.Lock(); m.status.Enabled = v; m.status.LastError = ""; m.mu.Unlock()
	if v { _ = m.EnsureGateway() }
	return m.Status()
}
func (m *Manager) SetAutoRotate(v bool) { m.mu.Lock(); m.status.AutoRotate = v; m.mu.Unlock() }
func (m *Manager) SetAutoResume(v bool) { m.mu.Lock(); m.status.AutoResume = v; m.mu.Unlock() }

func (m *Manager) EnsureGateway() error {
	m.mu.Lock()
	if m.gatewayLn != nil {
		m.mu.Unlock()
		return nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		m.status.LastError = "gateway listen: " + err.Error()
		m.mu.Unlock()
		return err
	}
	m.gatewayLn = ln
	m.status.GatewayAddr = ln.Addr().String()
	srv := &http.Server{Handler: http.HandlerFunc(m.handleProxy)}
	m.gateway = srv
	m.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return nil
}

func (m *Manager) GatewayAddr() string { m.mu.Lock(); defer m.mu.Unlock(); return m.status.GatewayAddr }

func (m *Manager) ProxyEnv() []string {
	addr := m.GatewayAddr()
	if addr == "" { return nil }
	proxyURL := "http://" + addr
	// Route agent/provider traffic through local egress gateway; keep local control plane direct.
	noProxy := "127.0.0.1,localhost,::1"
	return []string{
		"HTTP_PROXY=" + proxyURL,
		"HTTPS_PROXY=" + proxyURL,
		"ALL_PROXY=" + proxyURL,
		"http_proxy=" + proxyURL,
		"https_proxy=" + proxyURL,
		"all_proxy=" + proxyURL,
		"NO_PROXY=" + noProxy,
		"no_proxy=" + noProxy,
		// Node/fetch based CLIs sometimes need explicit opt-in.
		"NODE_USE_ENV_PROXY=1",
	}
}

func (m *Manager) activeProfile() ExitProfile {
	if len(m.profiles) == 0 { return ExitProfile{ID: "direct", Type: "direct", Name: "Direct"} }
	if m.active < 0 || m.active >= len(m.profiles) { m.active = 0 }
	return m.profiles[m.active]
}

func (m *Manager) Rotate(reason string) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.profiles) == 0 { m.profiles = []ExitProfile{{ID: "direct", Type: "direct", Name: "Direct"}} }
	// Prefer switching to a different non-failed profile; fall back to next.
	start := m.active
	for i := 1; i <= len(m.profiles); i++ {
		n := (start + i) % len(m.profiles)
		if m.profiles[n].Type == "direct" && len(m.profiles) > 1 {
			// keep direct as last resort unless it's the only option
			continue
		}
		m.active = n
		break
	}
	// if only direct existed, synthesize a "fresh route" profile (zero-setup reset semantics)
	if m.profiles[m.active].Type == "direct" && len(m.profiles) == 1 {
		id := "route-" + randomHex(4)
		m.profiles = append(m.profiles, ExitProfile{ID: id, Name: "Fresh Route " + id, Type: "direct", Note: "rotated identity placeholder; configure WARP upstream for real exit change"})
		m.active = len(m.profiles) - 1
	}
	p := m.profiles[m.active]
	m.status.Rotations++
	m.status.LastRotationAt = time.Now().UTC().Format(time.RFC3339)
	m.status.CurrentExit = p.Name
	m.status.CurrentProfile = p.ID
	m.status.LastError = ""
	m.status.Note = "Rotated egress"
	if reason != "" { m.status.Note = "Rotated egress: " + reason }
	return m.status
}

func (m *Manager) Reset() Status {
	m.mu.Lock()
	if m.backend != nil { _ = m.backend.Stop(); m.backend = nil }
	m.warpProfile = nil
	m.profiles = m.defaultProfiles()
	m.active = 0
	p := m.activeProfile()
	m.status.CurrentExit = p.Name
	m.status.CurrentProfile = p.ID
	m.status.LastError = ""
	m.status.LastRotationAt = ""
	m.status.Rotations = 0
	m.status.ResumedTurns = 0
	m.status.LimitHits = 0
	m.status.Note = "Egress reset (zero-setup defaults restored)"
	st := m.status
	m.mu.Unlock()
	return st
}

func (m *Manager) Register(mux *http.ServeMux) {
	mux.HandleFunc("/api/egress/status", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, m.Status()) })
	mux.HandleFunc("/api/egress/enable", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost { http.Error(w, "method not allowed", 405); return }
		writeJSON(w, m.SetEnabled(true))
	})
	mux.HandleFunc("/api/egress/disable", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost { http.Error(w, "method not allowed", 405); return }
		writeJSON(w, m.SetEnabled(false))
	})
	mux.HandleFunc("/api/egress/auto_rotate", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost { http.Error(w, "method not allowed", 405); return }
		v := r.URL.Query().Get("enabled")
		m.SetAutoRotate(v == "1" || v == "true")
		writeJSON(w, m.Status())
	})
	mux.HandleFunc("/api/egress/rotate", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost { http.Error(w, "method not allowed", 405); return }
		reason := r.URL.Query().Get("reason")
		mode := r.URL.Query().Get("mode")
		m.mu.Lock(); hasWARP := m.warpProfile != nil; m.mu.Unlock()
		if mode == "warp" || (hasWARP && mode != "profile") {
			st, err := m.RotateWARP(r.Context(), reason)
			if err != nil { /* fallback already applied */ _ = err }
			writeJSON(w, st)
			return
		}
		writeJSON(w, m.Rotate(reason))
	})
	mux.HandleFunc("/api/egress/reset", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost { http.Error(w, "method not allowed", 405); return }
		writeJSON(w, m.Reset())
	})
	mux.HandleFunc("/api/egress/profiles", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock(); defer m.mu.Unlock(); writeJSON(w, map[string]any{"profiles": m.profiles, "active": m.active})
	})
	mux.HandleFunc("/api/egress/select", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost { http.Error(w, "method not allowed", 405); return }
		id := r.URL.Query().Get("id")
		m.mu.Lock()
		for i, p := range m.profiles {
			if p.ID == id {
				m.active = i
				m.status.CurrentExit = p.Name
				m.status.CurrentProfile = p.ID
				m.status.LastError = ""
				m.status.Note = "Selected exit: " + p.Name
				break
			}
		}
		st := m.status
		m.mu.Unlock()
		writeJSON(w, st)
	})
	mux.HandleFunc("/api/egress/provision", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost { http.Error(w, "method not allowed", 405); return }
		var body struct{ ProxyURL string `json:"proxy_url"`; Name string `json:"name"`; Type string `json:"type"`; Mode string `json:"mode"` }
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
		mode := body.Mode
		if mode == "" { mode = r.URL.Query().Get("mode") }
		if mode == "masque" {
			st, err := m.ProvisionMasque(r.Context())
			if err != nil { m.mu.Lock(); m.status.LastError = err.Error(); st = m.status; m.mu.Unlock() }
			writeJSON(w, st)
			return
		}
		// Zero-setup WARP provisioning (full embedded): register WARP identity + config, start embedded tunnel when available.
		if mode == "warp" || mode == "wireguard" || (strings.TrimSpace(body.ProxyURL) == "" && mode != "manual") {
			st, err := m.ProvisionEmbeddedWARP(r.Context())
			if err != nil {
				// fallback: still return status with error; caller can provide manual proxy
				m.mu.Lock(); m.status.LastError = err.Error(); st = m.status; m.mu.Unlock()
			}
			writeJSON(w, st)
			return
		}
		m.mu.Lock()
		p := ExitProfile{ID: "profile-" + randomHex(4), Name: body.Name, Type: body.Type, ProxyURL: strings.TrimSpace(body.ProxyURL)}
		if p.Name == "" { p.Name = "Egress exit " + p.ID }
		if p.Type == "" {
			if strings.HasPrefix(p.ProxyURL, "socks5") { p.Type = "socks5" } else if p.ProxyURL != "" { p.Type = "http" } else { p.Type = "direct" }
		}
		m.profiles = append(m.profiles, p)
		m.active = len(m.profiles) - 1
		m.status.CurrentExit = p.Name
		m.status.CurrentProfile = p.ID
		m.status.Note = "Provisioned egress profile (manual)"
		m.mu.Unlock()
		_ = m.EnsureGateway()
		writeJSON(w, m.Status())
	})
}

func (m *Manager) handleProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		m.handleConnect(w, r)
		return
	}
	m.handleHTTP(w, r)
}

func (m *Manager) handleHTTP(w http.ResponseWriter, r *http.Request) {
	st := m.Status()
	maxAttempts := 1
	if st.Enabled && st.AutoRotate && st.AutoResume { maxAttempts = 3 }
	var body []byte
	if r.Body != nil {
		b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil { http.Error(w, "read body: "+err.Error(), http.StatusBadRequest); return }
		body = b
	}
	for attempt := 0; attempt < maxAttempts; attempt++ {
		profile := m.snapshotProfile()
		resp, err := m.roundTripHTTP(r, body, profile)
		if err != nil {
			if attempt+1 < maxAttempts && st.Enabled && st.AutoRotate {
				m.recordLimit(LimitSignal{Hit: true, Kind: LimitOverloaded, Reason: err.Error()})
				m.Rotate("transport error: " + err.Error())
				continue
			}
			http.Error(w, "egress upstream error: "+err.Error(), http.StatusBadGateway)
			return
		}
		// Peek small body for limit detection; if limit and retryable, rotate+resume.
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		signal := DetectStatus(resp.StatusCode, resp.Header, respBody)
		if signal.Hit && attempt+1 < maxAttempts && m.Status().Enabled && m.Status().AutoRotate {
			m.recordLimit(signal)
			m.mu.Lock(); hasWARP := m.warpProfile != nil; m.mu.Unlock()
			if hasWARP {
				_, _ = m.RotateWARP(context.Background(), string(signal.Kind)+": "+signal.Reason)
			} else {
				m.Rotate(string(signal.Kind) + ": " + signal.Reason)
			}
			m.mu.Lock(); m.status.ResumedTurns++; m.mu.Unlock()
			continue
		}
		copyResponse(w, resp, respBody)
		return
	}
	http.Error(w, "egress: retry budget exhausted", http.StatusBadGateway)
}

func (m *Manager) roundTripHTTP(orig *http.Request, body []byte, profile ExitProfile) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(orig.Context(), 60*time.Second)
	defer cancel()
	target := orig.URL.String()
	if orig.URL.Scheme == "" { orig.URL.Scheme = "http" }
	req, err := http.NewRequestWithContext(ctx, orig.Method, target, bytes.NewReader(body))
	if err != nil { return nil, err }
	req.Header = cloneHeader(orig.Header)
	// hop-by-hop headers
	for _, h := range []string{"Proxy-Connection", "Proxy-Authenticate", "Proxy-Authorization", "Connection"} { req.Header.Del(h) }
	client, err := m.clientForProfile(profile)
	if err != nil { return nil, err }
	return client.Do(req)
}

func (m *Manager) handleConnect(w http.ResponseWriter, r *http.Request) {
	profile := m.snapshotProfile()
	target := r.Host
	if target == "" { http.Error(w, "missing host", http.StatusBadRequest); return }
	upConn, err := m.dialThrough(profile, target)
	if err != nil {
		// one rotation attempt for connect setup failures
		st := m.Status()
		if st.Enabled && st.AutoRotate {
			m.recordLimit(LimitSignal{Hit: true, Kind: LimitOverloaded, Reason: err.Error()})
			m.Rotate("connect error: " + err.Error())
			profile = m.snapshotProfile()
			upConn, err = m.dialThrough(profile, target)
		}
		if err != nil { http.Error(w, "egress connect error: "+err.Error(), http.StatusBadGateway); return }
	}
	hj, ok := w.(http.Hijacker)
	if !ok { upConn.Close(); http.Error(w, "hijack not supported", http.StatusInternalServerError); return }
	w.WriteHeader(http.StatusOK)
	downConn, brw, err := hj.Hijack()
	if err != nil { upConn.Close(); return }
	defer downConn.Close()
	defer upConn.Close()
	errCh := make(chan error, 2)
	go func() {
		// flush any buffered bytes
		if brw.Reader.Buffered() > 0 {
			b, _ := brw.Reader.Peek(brw.Reader.Buffered())
			_, _ = upConn.Write(b)
		}
		_, e := io.Copy(upConn, downConn); errCh <- e
	}()
	go func() { _, e := io.Copy(downConn, upConn); errCh <- e }()
	<-errCh
}

func (m *Manager) dialThrough(profile ExitProfile, target string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	switch profile.Type {
	case "socks5", "socks5h":
		return dialSOCKS5(profile.ProxyURL, target, dialer)
	case "http", "https":
		return dialHTTPProxy(profile.ProxyURL, target, dialer)
	default:
		return dialer.Dial("tcp", target)
	}
}

func (m *Manager) clientForProfile(profile ExitProfile) (*http.Client, error) {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2: false,
	}
	switch profile.Type {
	case "http", "https":
		u, err := url.Parse(profile.ProxyURL)
		if err != nil { return nil, err }
		tr.Proxy = http.ProxyURL(u)
	case "socks5", "socks5h":
		pu := profile.ProxyURL
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialSOCKS5(pu, addr, &net.Dialer{Timeout: 15 * time.Second})
		}
	case "direct", "":
		// direct
	default:
		// unknown type: direct
	}
	return &http.Client{Transport: tr, Timeout: 60 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 { return errors.New("stopped after 10 redirects") }
		return nil
	}}, nil
}

func (m *Manager) snapshotProfile() ExitProfile {
	m.mu.Lock(); defer m.mu.Unlock(); return m.activeProfile()
}

func (m *Manager) recordLimit(signal LimitSignal) {
	m.mu.Lock(); defer m.mu.Unlock()
	m.status.LimitHits++
	m.status.LastError = signal.Reason
	m.status.Note = "Limit detected: " + string(signal.Kind)
}

func copyResponse(w http.ResponseWriter, resp *http.Response, body []byte) {
	for k, vv := range resp.Header {
		for _, v := range vv { w.Header().Add(k, v) }
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
	// stream remainder if any
	if resp.Body != nil {
		_, _ = io.Copy(w, resp.Body)
	}
}

func cloneHeader(h http.Header) http.Header {
	out := make(http.Header, len(h))
	for k, vv := range h { out[k] = append([]string(nil), vv...) }
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func randomHex(n int) string { b := make([]byte, n); _, _ = rand.Read(b); return hex.EncodeToString(b) }

func dialHTTPProxy(proxyURL, target string, dialer *net.Dialer) (net.Conn, error) {
	u, err := url.Parse(proxyURL)
	if err != nil { return nil, err }
	host := u.Host
	if !strings.Contains(host, ":") {
		if u.Scheme == "https" { host += ":443" } else { host += ":80" }
	}
	conn, err := dialer.Dial("tcp", host)
	if err != nil { return nil, err }
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: make(http.Header)}
	req.Header.Set("Host", target)
	req.Header.Set("Proxy-Connection", "Keep-Alive")
	if u.User != nil {
		// basic auth
		// avoid importing base64 in many places; manual tiny encode not needed, just set raw
		pw, _ := u.User.Password()
		req.SetBasicAuth(u.User.Username(), pw)
	}
	if err := req.Write(conn); err != nil { conn.Close(); return nil, err }
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil { conn.Close(); return nil, err }
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { conn.Close(); return nil, fmt.Errorf("proxy connect status %d", resp.StatusCode) }
	return conn, nil
}

// Minimal SOCKS5 CONNECT (no-auth) for local WARP proxies.
func dialSOCKS5(proxyURL, target string, dialer *net.Dialer) (net.Conn, error) {
	u, err := url.Parse(proxyURL)
	if err != nil { return nil, err }
	host := u.Host
	if !strings.Contains(host, ":") { host += ":1080" }
	conn, err := dialer.Dial("tcp", host)
	if err != nil { return nil, err }
	// greeting: VER=5, NMETHODS=1, METHOD=0 (no auth)
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil { conn.Close(); return nil, err }
	buf := make([]byte, 2)
	if _, err := io.ReadFull(conn, buf); err != nil { conn.Close(); return nil, err }
	if buf[0] != 0x05 || buf[1] != 0x00 { conn.Close(); return nil, fmt.Errorf("socks5 auth not supported") }
	h, p, err := net.SplitHostPort(target)
	if err != nil { conn.Close(); return nil, err }
	portNum, err := net.LookupPort("tcp", p)
	if err != nil { conn.Close(); return nil, err }
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(h))}
	req = append(req, []byte(h)...)
	req = append(req, byte(portNum>>8), byte(portNum&0xff))
	if _, err := conn.Write(req); err != nil { conn.Close(); return nil, err }
	// reply: VER REP RSV ATYP ...
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil { conn.Close(); return nil, err }
	if hdr[1] != 0x00 { conn.Close(); return nil, fmt.Errorf("socks5 connect failed: %d", hdr[1]) }
	// consume bound addr
	var toRead int
	switch hdr[3] {
	case 0x01: toRead = 4
	case 0x03:
		l := make([]byte, 1); if _, err := io.ReadFull(conn, l); err != nil { conn.Close(); return nil, err }; toRead = int(l[0])
	case 0x04: toRead = 16
	default: conn.Close(); return nil, fmt.Errorf("socks5 atyp %d", hdr[3])
	}
	if toRead > 0 { b := make([]byte, toRead); if _, err := io.ReadFull(conn, b); err != nil { conn.Close(); return nil, err } }
	portBuf := make([]byte, 2); if _, err := io.ReadFull(conn, portBuf); err != nil { conn.Close(); return nil, err }
	return conn, nil
}

func (m *Manager) SetHomeDir(homeDir string) { m.mu.Lock(); m.homeDir = homeDir; m.mu.Unlock() }

func (m *Manager) ProvisionEmbeddedWARP(ctx context.Context) (Status, error) {
	m.mu.Lock(); home := m.homeDir; m.mu.Unlock()
	if home == "" { home = os.TempDir() }
	prof, err := ProvisionWARP(m.client)
	if err != nil { m.mu.Lock(); m.status.LastError = "warp provision: "+err.Error(); m.mu.Unlock(); return m.Status(), err }
	cfg, endpoint, err := prof.WireGuardConfig()
	if err != nil { m.mu.Lock(); m.status.LastError = "warp config: "+err.Error(); m.mu.Unlock(); return m.Status(), err }
	m.mu.Lock(); m.warpProfile = prof; m.mu.Unlock()

	// Prefer embedded wireproxy backend (zero-setup if bundled/installed). Fallback to direct profile with WARP config metadata.
	bin, binErr := EnsureWireProxyBinary(ctx, home)
	if bin != "" {
		backend := &WireProxyBackend{BinPath: bin, Config: cfg, DataDir: filepath.Join(home, ".antigem_bridge", "egress"), Socks: "127.0.0.1:25344"}
		socks, err := backend.Start(ctx)
		if err == nil {
			m.mu.Lock()
			if m.backend != nil { _ = m.backend.Stop() }
			m.backend = backend
			p := ExitProfile{ID: "warp-" + randomHex(4), Name: "WARP " + endpoint, Type: "socks5", ProxyURL: "socks5://" + socks, Note: "embedded wireproxy WARP tunnel"}
			m.profiles = append(m.profiles, p)
			m.active = len(m.profiles) - 1
			m.status.Enabled = true
			m.status.CurrentExit = p.Name
			m.status.CurrentProfile = p.ID
			m.status.LastError = ""
			m.status.Note = "WARP provisioned (embedded wireproxy tunnel active)"
			m.mu.Unlock()
			_ = m.EnsureGateway()
			return m.Status(), nil
		}
		// fall through to config-only profile
		m.mu.Lock(); m.status.LastError = "wireproxy start failed: "+err.Error(); m.mu.Unlock()
	} else if binErr != nil {
		m.mu.Lock(); m.status.LastError = binErr.Error(); m.mu.Unlock()
	}

	// No embedded tunnel binary found: store provisioned WARP config/profile for zero-setup handoff.
	m.mu.Lock()
	p := ExitProfile{ID: "warpcfg-" + randomHex(4), Name: "WARP config " + endpoint, Type: "direct", Note: "WARP provisioned; tunnel backend missing (see error)"}
	m.profiles = append(m.profiles, p)
	m.active = len(m.profiles) - 1
	m.status.Enabled = true
	m.status.CurrentExit = p.Name
	m.status.CurrentProfile = p.ID
	if m.status.LastError == "" {
		m.status.Note = "WARP provisioned (config ready, tunnel backend not found)"
	} else {
		m.status.Note = "WARP provisioned (config ready, tunnel backend unavailable)"
	}
	m.mu.Unlock()
	_ = m.EnsureGateway()
	return m.Status(), nil
}

func (m *Manager) ProvisionMasque(ctx context.Context) (Status, error) {
	m.mu.Lock(); home := m.homeDir; m.mu.Unlock()
	if home == "" { home = os.TempDir() }
	bin := FindMasqueBinary(home)
	if bin == "" {
		err := fmt.Errorf("masque backend not found; place usque binary at %s or set ANTIGEM_MASQUE_BIN", filepath.Join(home, ".antigem_bridge", "bin", "usque"))
		m.mu.Lock(); m.status.LastError = err.Error(); m.status.Note = "MASQUE unavailable (backend not bundled/found)"; st := m.status; m.mu.Unlock()
		return st, err
	}
	backend := &MasqueBackend{BinPath: bin, DataDir: filepath.Join(home, ".antigem_bridge", "egress", "masque"), Socks: "127.0.0.1:25345"}
	socks, err := backend.Start(ctx)
	if err != nil {
		m.mu.Lock(); m.status.LastError = "masque start failed: " + err.Error(); st := m.status; m.mu.Unlock()
		return st, err
	}
	m.mu.Lock()
	if m.backend != nil { _ = m.backend.Stop() }
	m.backend = backend
	p := ExitProfile{ID: "masque-" + randomHex(4), Name: "WARP MASQUE " + socks, Type: "socks5", ProxyURL: "socks5://" + socks, Note: "embedded MASQUE (usque) tunnel"}
	m.profiles = append(m.profiles, p)
	m.active = len(m.profiles) - 1
	m.status.Enabled = true
	m.status.CurrentExit = p.Name
	m.status.CurrentProfile = p.ID
	m.status.LastError = ""
	m.status.Note = "WARP MASQUE provisioned (embedded usque tunnel active)"
	st := m.status
	m.mu.Unlock()
	_ = m.EnsureGateway()
	return st, nil
}

func (m *Manager) RotateWARP(ctx context.Context, reason string) (Status, error) {
	// Full reset-style rotation: provision a fresh WARP identity/config (new exit path) when possible.
	st, err := m.ProvisionEmbeddedWARP(ctx)
	if err != nil {
		// fallback to profile rotation
		m.mu.Lock(); m.status.LastError = "warp rotate: "+err.Error(); m.mu.Unlock()
		return m.Rotate(reason), err
	}
	m.mu.Lock()
	m.status.Note = "WARP rotated (fresh identity): " + reason
	m.status.Rotations++
	m.status.LastRotationAt = time.Now().UTC().Format(time.RFC3339)
	st = m.status
	m.mu.Unlock()
	return st, nil
}
