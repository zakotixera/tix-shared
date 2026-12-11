package httpx

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/codec"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/resilience"
	"github.com/zakotixera/tix-shared/secret"
)

func TestClientSessionSignerAndRetry(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("X-Signed") != "sig-ok" {
			t.Errorf("missing signer header")
		}
		if r.Header.Get("User-Agent") == "" {
			t.Errorf("missing DeviceProfile User-Agent")
		}
		if calls == 1 {
			http.SetCookie(w, &http.Cookie{Name: "SESSDATA", Value: "sess_abc", Path: "/"})
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ck, err := r.Cookie("SESSDATA")
		if err != nil || ck.Value != "sess_abc" {
			t.Errorf("expected persisted cookie SESSDATA on retry, got %v %v", ck, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"stock":12}`))
	}))
	defer srv.Close()

	jar := NewSessionJar()
	jar.SetToken("bili_jct", "csrf_123")
	rp := resilience.RetryPolicy{
		MaxAttempts: 2,
		BaseDelay:   5 * time.Millisecond,
		MaxDelay:    20 * time.Millisecond,
	}
	cli := NewClient(ClientOptions{
		Platform:   "bilishow",
		DefaultJar: jar,
		Profile:    DefaultDesktopProfile(),
		Retry:      &rp,
		Signer: SignerFunc(func(_ context.Context, req *http.Request, _ []byte) error {
			req.Header.Set("X-Signed", "sig-ok")
			return nil
		}),
	})

	type payload struct {
		OK    bool `json:"ok"`
		Stock int  `json:"stock"`
	}
	out, resp, err := DoJSON[payload](context.Background(), cli, Request{URL: srv.URL + "/api/stock"})
	if err != nil {
		t.Fatalf("DoJSON failed: %v", err)
	}
	if !out.OK || out.Stock != 12 || resp.StatusCode != 200 {
		t.Fatalf("unexpected output: %+v", out)
	}

	// Verify SessionSnapshot encryption & export/import portability across worker nodes.
	kr, _ := secret.NewKeyRing("k1", bytes.Repeat([]byte{0x42}, 32))
	env, err := jar.Export().Seal(kr, []byte("ten_1:acc_1"))
	if err != nil {
		t.Fatalf("Seal session: %v", err)
	}
	restoredSnap, err := OpenSession(kr, env, []byte("ten_1:acc_1"))
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}
	jar2 := NewSessionJarFrom(restoredSnap)
	if v, ok := jar2.CookieValue("", "SESSDATA"); !ok || v != "sess_abc" {
		t.Fatalf("restored cookie mismatch: %q %v", v, ok)
	}
	if tok, ok := jar2.Token("bili_jct"); !ok || tok != "csrf_123" {
		t.Fatalf("restored token mismatch: %q %v", tok, ok)
	}
}

func TestProxyPoolStickyAndCooldown(t *testing.T) {
	fc := clock.NewFake(time.Unix(1700000000, 0))
	pool, err := NewProxyPool([]string{
		"http://10.0.0.1:8080",
		"http://10.0.0.2:8080",
	}, fc)
	if err != nil {
		t.Fatalf("NewProxyPool: %v", err)
	}

	p1, err := pool.Select("acc_fixed")
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	p2, _ := pool.Select("acc_fixed")
	if p1.String() != p2.String() {
		t.Fatalf("expected sticky proxy for same account, got %s vs %s", p1, p2)
	}

	// Quarantine p1 -> must failover to the other proxy.
	pool.ReportBlocked(p1, 30*time.Second)
	failover, err := pool.Select("acc_fixed")
	if err != nil || failover.String() == p1.String() {
		t.Fatalf("expected failover away from blocked proxy, got %v err=%v", failover, err)
	}

	// Quarantine the second proxy too -> all blocked error.
	pool.ReportBlocked(failover, 30*time.Second)
	if _, err := pool.Select("acc_fixed"); !errx.IsCode(err, errx.CodeProxyBlocked) {
		t.Fatalf("expected CodeProxyBlocked when all proxies quarantined, got %v", err)
	}

	// Advance clock -> healthy again.
	fc.Advance(31 * time.Second)
	if _, err := pool.Select("acc_fixed"); err != nil {
		t.Fatalf("expected proxy recovery after cooldown, got %v", err)
	}
}

func TestClientGzipDecompressionFormBodyAndCodecUnwrap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("expected form content-type, got %q", r.Header.Get("Content-Type"))
		}
		gz, _ := codec.CompressGzip([]byte(`{"code":0,"data":{"token":"prep_777"}}`))
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(gz)
	}))
	defer srv.Close()

	cli := NewClient(ClientOptions{Platform: "bilishow"})
	resp, err := cli.Do(context.Background(), Request{
		Method:   http.MethodPost,
		URL:      srv.URL + "/prepare",
		Headers:  map[string]string{"Accept-Encoding": "gzip, deflate"},
		FormBody: map[string]string{"project_id": "1006027"},
	})
	if err != nil {
		t.Fatalf("cli.Do: %v", err)
	}

	type prepData struct {
		Token string `json:"token"`
	}
	cb := codec.NewCodeBook("bilishow", nil)
	parsed, err := codec.UnwrapEnvelope[prepData](cb, "order.prepare", resp)
	if err != nil || parsed.Token != "prep_777" {
		t.Fatalf("codec.UnwrapEnvelope via *httpx.Response failed: %+v err=%v", parsed, err)
	}
}
