package egress

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

func TestAutoRotateAndResumeOn429(t *testing.T) {
	var hits int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&hits, 1)
		if n == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"type":"rate_limit","message":"usage limit reached"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"attempt":2}`))
	}))
	defer upstream.Close()

	m := New()
	m.SetEnabled(true)
	m.SetAutoRotate(true)
	m.SetAutoResume(true)
	if err := m.EnsureGateway(); err != nil { t.Fatalf("gateway: %v", err) }
	gw := "http://" + m.GatewayAddr()

	req, _ := http.NewRequest(http.MethodGet, upstream.URL+"/v1/test", nil)
	client := &http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse(gw) }}}
	resp, err := client.Do(req)
	if err != nil { t.Fatalf("do: %v", err) }
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 { t.Fatalf("status=%d body=%s", resp.StatusCode, string(b)) }
	if string(b) != `{"ok":true,"attempt":2}` { t.Fatalf("body=%s", string(b)) }
	st := m.Status()
	if st.Rotations < 1 { t.Fatalf("expected rotation, status=%+v", st) }
	if st.ResumedTurns < 1 { t.Fatalf("expected resumed turn, status=%+v", st) }
	if st.LimitHits < 1 { t.Fatalf("expected limit hit, status=%+v", st) }
	if atomic.LoadInt32(&hits) < 2 { t.Fatalf("expected upstream hit twice, got %d", hits) }
}
