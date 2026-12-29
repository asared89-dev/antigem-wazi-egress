package egress

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	warpAPIBase   = "https://api.cloudflareclient.com/v0a1922"
	warpDefaultModel = "PC"
)

type WarpIdentity struct {
	PrivateKey string `json:"private_key"`
	PublicKey  string `json:"public_key"`
}

type WarpAccount struct {
	ID      string `json:"id"`
	Token   string `json:"token"`
	License string `json:"license,omitempty"`
}

type WarpPeer struct {
	PublicKey string `json:"public_key"`
	Endpoint  struct {
		Host string `json:"host"`
		V4   string `json:"v4"`
		V6   string `json:"v6"`
	} `json:"endpoint"`
}

type WarpConfig struct {
	Interface struct {
		Addresses struct {
			V4 string `json:"v4"`
			V6 string `json:"v6"`
		} `json:"addresses"`
	} `json:"interface"`
	Peers []WarpPeer `json:"peers"`
	ClientID string `json:"client_id,omitempty"` // reserved
}

type WarpProfile struct {
	Identity  WarpIdentity `json:"identity"`
	Account   WarpAccount  `json:"account"`
	DeviceID  string       `json:"device_id"`
	Config    WarpConfig   `json:"config"`
	CreatedAt string       `json:"created_at"`
}

func GenerateWireGuardKeypair() (WarpIdentity, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil { return WarpIdentity{}, err }
	pub := priv.PublicKey()
	return WarpIdentity{
		PrivateKey: base64.StdEncoding.EncodeToString(priv.Bytes()),
		PublicKey:  base64.StdEncoding.EncodeToString(pub.Bytes()),
	}, nil
}

func ProvisionWARP(client *http.Client) (*WarpProfile, error) {
	if client == nil { client = &http.Client{Timeout: 20 * time.Second} }
	id, err := GenerateWireGuardKeypair()
	if err != nil { return nil, fmt.Errorf("keypair: %w", err) }
	regBody := map[string]any{
		"key": id.PublicKey,
		"install_id": "",
		"fcm_token": "",
		"tos": time.Now().UTC().Format(time.RFC3339Nano),
		"model": warpDefaultModel,
		"type": "Android",
		"locale": "en_US",
	}
	b, _ := json.Marshal(regBody)
	req, _ := http.NewRequest(http.MethodPost, warpAPIBase+"/reg", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil { return nil, fmt.Errorf("warp register: %w", err) }
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("warp register status %d: %s", resp.StatusCode, string(body))
	}
	var reg struct {
		ID     string `json:"id"`
		Token  string `json:"token"`
		Account WarpAccount `json:"account"`
		Config WarpConfig `json:"config"`
	}
	if err := json.Unmarshal(body, &reg); err != nil { return nil, fmt.Errorf("warp register decode: %w", err) }
	if reg.ID == "" || reg.Token == "" { return nil, fmt.Errorf("warp register missing id/token") }
	prof := &WarpProfile{Identity: id, Account: reg.Account, DeviceID: reg.ID, Config: reg.Config, CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	if prof.Account.Token == "" { prof.Account.Token = reg.Token }
	// fetch full config if missing peer
	if len(prof.Config.Peers) == 0 {
		cfg, err := fetchWARPConfig(client, reg.ID, prof.Account.Token)
		if err == nil { prof.Config = cfg }
	}
	return prof, nil
}

func fetchWARPConfig(client *http.Client, deviceID, token string) (WarpConfig, error) {
	req, _ := http.NewRequest(http.MethodGet, warpAPIBase+"/reg/"+deviceID, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil { return WarpConfig{}, err }
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { return WarpConfig{}, fmt.Errorf("status %d", resp.StatusCode) }
	var reg struct { Config WarpConfig `json:"config"` }
	if err := json.Unmarshal(body, &reg); err != nil { return WarpConfig{}, err }
	return reg.Config, nil
}

func (p *WarpProfile) WireGuardConfig() (string, string, error) {
	if p == nil || len(p.Config.Peers) == 0 { return "", "", fmt.Errorf("warp profile missing peer config") }
	peer := p.Config.Peers[0]
	endpoint := peer.Endpoint.Host
	if endpoint == "" { endpoint = peer.Endpoint.V4 }
	if endpoint == "" { endpoint = peer.Endpoint.V6 }
	if endpoint == "" { return "", "", fmt.Errorf("warp peer endpoint missing") }
	addr := p.Config.Interface.Addresses.V4
	if addr != "" && !strings.Contains(addr, "/") { addr += "/32" }
	v6 := p.Config.Interface.Addresses.V6
	if v6 != "" && !strings.Contains(v6, "/") { v6 += "/128" }
	addrLine := addr
	if v6 != "" { if addrLine != "" { addrLine += ", " + v6 } else { addrLine = v6 } }
	cfg := fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s
DNS = 1.1.1.1

[Peer]
PublicKey = %s
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = %s
`, p.Identity.PrivateKey, addrLine, peer.PublicKey, endpoint)
	return cfg, endpoint, nil
}

