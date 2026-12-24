package featuregate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func lookupFrom(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func TestFlagsmithConfigDefaultsEnabledWithoutKey(t *testing.T) {
	cfg, err := ConfigFromEnv(lookupFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.URL != DefaultFlagsmithURL || cfg.PollInterval != 30*time.Second || cfg.Timeout != 5*time.Second {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestFlagsmithConfigValidation(t *testing.T) {
	tests := []struct {
		name   string
		values map[string]string
		want   string
	}{
		{name: "invalid enabled", values: map[string]string{EnvFlagsmithEnabled: "sometimes"}, want: EnvFlagsmithEnabled},
		{name: "invalid URL", values: map[string]string{EnvFlagsmithEnabled: "1", EnvFlagsmithServerKey: "key", EnvFlagsmithURL: "file:///tmp"}, want: EnvFlagsmithURL},
		{name: "invalid interval", values: map[string]string{EnvFlagsmithPollInterval: "often"}, want: EnvFlagsmithPollInterval},
		{name: "zero interval", values: map[string]string{EnvFlagsmithPollInterval: "0s"}, want: EnvFlagsmithPollInterval},
		{name: "invalid timeout", values: map[string]string{EnvFlagsmithTimeout: "soon"}, want: EnvFlagsmithTimeout},
		{name: "negative timeout", values: map[string]string{EnvFlagsmithTimeout: "-1s"}, want: EnvFlagsmithTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ConfigFromEnv(lookupFrom(tt.values))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %s", err, tt.want)
			}
		})
	}
}

func TestFlagsmithConfigAcceptsBooleanValues(t *testing.T) {
	for _, raw := range []string{"1", "TRUE", " yes ", "on"} {
		cfg, err := ConfigFromEnv(lookupFrom(map[string]string{EnvFlagsmithEnabled: raw, EnvFlagsmithServerKey: "key"}))
		if err != nil || !cfg.Enabled {
			t.Fatalf("%q: cfg = %+v, err = %v", raw, cfg, err)
		}
	}
	for _, raw := range []string{"0", "FALSE", " no ", "off"} {
		cfg, err := ConfigFromEnv(lookupFrom(map[string]string{EnvFlagsmithEnabled: raw}))
		if err != nil || cfg.Enabled {
			t.Fatalf("%q: cfg = %+v, err = %v", raw, cfg, err)
		}
	}
}

type flagServer struct {
	mu     sync.Mutex
	body   string
	status int
	delay  time.Duration
	calls  atomic.Int64
}

func (s *flagServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.calls.Add(1)
	if r.URL.Path != "/api/v1/flags/" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("X-Environment-Key") != "server-key" {
		http.Error(w, "wrong key", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	body, status, delay := s.body, s.status, s.delay
	s.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	w.WriteHeader(status)
	_, _ = fmt.Fprint(w, body)
}

func (s *flagServer) set(body string, status int) {
	s.mu.Lock()
	s.body, s.status, s.delay = body, status, 0
	s.mu.Unlock()
}

func newTestGate(rawURL string, fallback bool) *FlagsmithGate {
	return NewFlagsmithGate(Config{
		Enabled: true, ServerKey: "server-key", URL: rawURL,
		PollInterval: 5 * time.Millisecond, Timeout: 50 * time.Millisecond,
	}, Static(map[Key]bool{Dashboard: fallback}), nil)
}

func TestFlagsmithURLHeaderAndRemoteToggles(t *testing.T) {
	for _, withAPIPath := range []bool{false, true} {
		t.Run(fmt.Sprintf("api-path-%v", withAPIPath), func(t *testing.T) {
			remote := &flagServer{body: `[{"feature":{"name":"dashboard"},"enabled":true}]`, status: http.StatusOK}
			server := httptest.NewServer(remote)
			defer server.Close()
			base := server.URL
			if withAPIPath {
				base += "/api/v1/"
			}
			gate := newTestGate(base, false)
			defer gate.Close()
			if gate.Enabled(Dashboard) {
				t.Fatal("fallback before first response = enabled")
			}
			if err := gate.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			waitForValue(t, gate, true)
			remote.set(`[{"feature":{"name":"dashboard"},"enabled":false}]`, http.StatusOK)
			waitForValue(t, gate, false)
		})
	}
}

func TestFlagsmithFailuresRetainFallback(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		status int
		delay  time.Duration
	}{
		{name: "malformed JSON", body: `{`, status: http.StatusOK},
		{name: "null instead of array", body: `null`, status: http.StatusOK},
		{name: "HTTP error", body: `unavailable`, status: http.StatusBadGateway},
		{name: "timeout", body: `[]`, status: http.StatusOK, delay: time.Second},
		{name: "oversized response", body: strings.Repeat(" ", int(maxFlagsResponseBytes+1)), status: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			remote := &flagServer{body: tt.body, status: tt.status, delay: tt.delay}
			server := httptest.NewServer(remote)
			defer server.Close()
			gate := newTestGate(server.URL, true)
			defer gate.Close()
			if err := gate.refresh(context.Background()); err == nil {
				t.Fatal("refresh error = nil")
			}
			if !gate.Enabled(Dashboard) {
				t.Fatal("failed refresh replaced fallback")
			}
		})
	}
}

func TestFlagsmithLastKnownGoodAndUnknownFlags(t *testing.T) {
	remote := &flagServer{body: `[{"feature":{"name":"dashboard"},"enabled":false},{"feature":{"name":"unknown"},"enabled":true}]`, status: http.StatusOK}
	server := httptest.NewServer(remote)
	defer server.Close()
	gate := newTestGate(server.URL, true)
	defer gate.Close()
	if err := gate.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gate.Enabled(Dashboard) || gate.Enabled(Key("unknown")) {
		t.Fatal("remote known/unknown mapping is incorrect")
	}
	for _, response := range []struct {
		body   string
		status int
	}{{body: `{`, status: http.StatusOK}, {body: `error`, status: http.StatusInternalServerError}} {
		remote.set(response.body, response.status)
		if err := gate.refresh(context.Background()); err == nil {
			t.Fatal("refresh error = nil")
		}
		if gate.Enabled(Dashboard) {
			t.Fatal("failure replaced last-known-good value")
		}
	}
	remote.set(`[{"feature":{"name":"other"},"enabled":true}]`, http.StatusOK)
	if err := gate.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gate.Enabled(Dashboard) {
		t.Fatal("unknown-only response changed a known key")
	}
}

func TestFlagsmithSideMenuFlagsIndependentRuntimeStatesAndOutage(t *testing.T) {
	for _, definition := range dashboardSideMenuDefinitions {
		t.Run(string(definition.key), func(t *testing.T) {
			remote := &flagServer{status: http.StatusOK}
			server := httptest.NewServer(remote)
			defer server.Close()
			gate := newTestGate(server.URL, true)
			defer gate.Close()

			remote.set(fmt.Sprintf(`[{"feature":{"name":%q},"enabled":false}]`, definition.key), http.StatusOK)
			if err := gate.refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			if gate.Enabled(definition.key) {
				t.Fatal("remote disablement was ignored")
			}
			for _, other := range dashboardSideMenuDefinitions {
				if other.key != definition.key && !gate.Enabled(other.key) {
					t.Fatalf("unrelated key %q was disabled", other.key)
				}
			}

			remote.set(`{`, http.StatusOK)
			if err := gate.refresh(context.Background()); err == nil {
				t.Fatal("outage refresh error = nil")
			}
			if gate.Enabled(definition.key) {
				t.Fatal("outage replaced last-known-good disabled value")
			}

			remote.set(fmt.Sprintf(`[{"feature":{"name":%q},"enabled":true}]`, definition.key), http.StatusOK)
			if err := gate.refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !gate.Enabled(definition.key) {
				t.Fatal("remote re-enablement was ignored")
			}
		})
	}
}

func TestFlagsmithComparisonGateDefaultsOffAndRetainsLastKnownGood(t *testing.T) {
	remote := &flagServer{body: `[{"feature":{"name":"marketplace_engine_comparison_reports"},"enabled":true}]`, status: http.StatusOK}
	server := httptest.NewServer(remote)
	defer server.Close()
	gate := newTestGate(server.URL, false)
	defer gate.Close()
	if gate.Enabled(MarketplaceComparisons) {
		t.Fatal("comparison fallback = enabled")
	}
	if err := gate.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !gate.Enabled(MarketplaceComparisons) {
		t.Fatal("comparison remote enablement was ignored")
	}
	remote.set(`{`, http.StatusOK)
	if err := gate.refresh(context.Background()); err == nil || !gate.Enabled(MarketplaceComparisons) {
		t.Fatalf("outage did not retain comparison value: err=%v enabled=%v", err, gate.Enabled(MarketplaceComparisons))
	}
}

func TestFlagsmithPublicPortalDefaultsOffAndRetainsLastKnownGood(t *testing.T) {
	remote := &flagServer{body: `[{"feature":{"name":"public_conformance_score_portal"},"enabled":true}]`, status: http.StatusOK}
	server := httptest.NewServer(remote)
	defer server.Close()
	gate := newTestGate(server.URL, false)
	defer gate.Close()
	if gate.Enabled(PublicConformancePortal) {
		t.Fatal("public portal fallback = enabled")
	}
	if err := gate.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !gate.Enabled(PublicConformancePortal) {
		t.Fatal("public portal remote enablement was ignored")
	}
	remote.set(`{`, http.StatusOK)
	if err := gate.refresh(context.Background()); err == nil || !gate.Enabled(PublicConformancePortal) {
		t.Fatalf("outage did not retain public portal value: err=%v enabled=%v", err, gate.Enabled(PublicConformancePortal))
	}
}

func TestFlagsmithCloseCancelsInflightRequestAndIsIdempotent(t *testing.T) {
	entered := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		<-r.Context().Done()
	}))
	defer server.Close()
	gate := newTestGate(server.URL, false)
	gate.cfg.Timeout = time.Second
	gate.client.Timeout = time.Second
	if err := gate.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("poll did not start")
	}
	closed := make(chan struct{})
	go func() {
		_ = gate.Close()
		_ = gate.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel the in-flight request")
	}
}

func TestFlagsmithConcurrentReadsAndRefresh(t *testing.T) {
	remote := &flagServer{body: `[{"feature":{"name":"dashboard"},"enabled":true}]`, status: http.StatusOK}
	server := httptest.NewServer(remote)
	defer server.Close()
	gate := newTestGate(server.URL, false)
	defer gate.Close()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = gate.Enabled(Dashboard)
			}
		}()
	}
	for i := 0; i < 20; i++ {
		remote.set(fmt.Sprintf(`[{"feature":{"name":"dashboard"},"enabled":%t}]`, i%2 == 0), http.StatusOK)
		if err := gate.refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}

func waitForValue(t *testing.T, gate *FlagsmithGate, want bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if gate.Enabled(Dashboard) == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("Enabled(Dashboard) = %v, want %v", gate.Enabled(Dashboard), want)
}
