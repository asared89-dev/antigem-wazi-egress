package egress

import "testing"

func TestWARPKeypairAndConfig(t *testing.T) {
	id, err := GenerateWireGuardKeypair()
	if err != nil { t.Fatal(err) }
	if len(id.PrivateKey) < 40 || len(id.PublicKey) < 40 { t.Fatalf("bad keys: %+v", id) }
	p := &WarpProfile{Identity: id, Config: WarpConfig{Peers: []WarpPeer{{PublicKey: id.PublicKey}}}}
	p.Config.Interface.Addresses.V4 = "172.16.0.2"
	p.Config.Interface.Addresses.V6 = "2606:4700:110:0:0:0:0:2"
	p.Config.Peers[0].Endpoint.Host = "engage.cloudflareclient.com:2408"
	cfg, endpoint, err := p.WireGuardConfig()
	if err != nil { t.Fatal(err) }
	if endpoint != "engage.cloudflareclient.com:2408" { t.Fatalf("endpoint=%s", endpoint) }
	if cfg == "" || !contains(cfg, "PrivateKey =") || !contains(cfg, "[Peer]") || !contains(cfg, "AllowedIPs = 0.0.0.0/0, ::/0") {
		t.Fatalf("cfg:\n%s", cfg)
	}
}

func contains(s, sub string) bool { return len(s) >= len(sub) && (index(s, sub) >= 0) }
func index(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ { if s[i:i+len(sub)] == sub { return i } }
	return -1
}
