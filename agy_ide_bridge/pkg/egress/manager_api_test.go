package egress

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEgressEndpointsAndProvision(t *testing.T) {
	m := New()
	mux := http.NewServeMux()
	m.Register(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	res, err := http.Get(srv.URL + "/api/egress/status")
	if err != nil { t.Fatal(err) }
	b, _ := io.ReadAll(res.Body); res.Body.Close()
	if !strings.Contains(string(b), `"zero_setup":true`) { t.Fatalf("status: %s", b) }

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/egress/provision", strings.NewReader(`{"name":"mock-warp","type":"http","proxy_url":"http://127.0.0.1:8086"}`))
	res, err = http.DefaultClient.Do(req)
	if err != nil { t.Fatal(err) }
	b, _ = io.ReadAll(res.Body); res.Body.Close()
	if !strings.Contains(string(b), "mock-warp") { t.Fatalf("provision: %s", b) }

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/egress/enable", nil)
	res, _ = http.DefaultClient.Do(req); io.Copy(io.Discard, res.Body); res.Body.Close()

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/egress/rotate?reason=usage_limit", nil)
	res, err = http.DefaultClient.Do(req)
	if err != nil { t.Fatal(err) }
	b, _ = io.ReadAll(res.Body); res.Body.Close()
	if !strings.Contains(string(b), `"rotations":1`) { t.Fatalf("rotate: %s", b) }

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/egress/reset", nil)
	res, err = http.DefaultClient.Do(req)
	if err != nil { t.Fatal(err) }
	b, _ = io.ReadAll(res.Body); res.Body.Close()
	if !strings.Contains(string(b), "reset") && !strings.Contains(strings.ToLower(string(b)), "direct") { t.Fatalf("reset: %s", b) }
}
