package auth

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLoginThrottleLockoutAndRecovery(t *testing.T) {
	fakeNow := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	throttle := newLoginThrottle()
	throttle.now = func() time.Time { return fakeNow }

	key := "127.0.0.1|admin"
	for i := 0; i < loginThrottleMaxFailures-1; i++ {
		throttle.recordFailure(key)
		if _, locked := throttle.check(key); locked {
			t.Fatalf("locked after %d failures, want open until %d", i+1, loginThrottleMaxFailures)
		}
	}

	throttle.recordFailure(key)
	retry, locked := throttle.check(key)
	if !locked || retry != loginThrottleBaseDelay {
		t.Fatalf("after threshold: locked=%t retry=%v, want locked with %v", locked, retry, loginThrottleBaseDelay)
	}

	fakeNow = fakeNow.Add(loginThrottleBaseDelay)
	if _, locked := throttle.check(key); locked {
		t.Fatal("still locked after the base delay elapsed")
	}

	// The next failure doubles the lock.
	throttle.recordFailure(key)
	retry, locked = throttle.check(key)
	if !locked || retry != 2*loginThrottleBaseDelay {
		t.Fatalf("after repeated failure: locked=%t retry=%v, want locked with %v", locked, retry, 2*loginThrottleBaseDelay)
	}

	throttle.reset(key)
	if _, locked := throttle.check(key); locked {
		t.Fatal("reset did not clear the lock")
	}
}

func TestLoginThrottleBackoffCap(t *testing.T) {
	fakeNow := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	throttle := newLoginThrottle()
	throttle.now = func() time.Time { return fakeNow }

	key := "10.0.0.9|admin"
	for i := 0; i < loginThrottleMaxFailures+20; i++ {
		fakeNow = fakeNow.Add(loginThrottleMaxDelay) // step past any active lock
		throttle.recordFailure(key)
	}
	retry, locked := throttle.check(key)
	if !locked || retry != loginThrottleMaxDelay {
		t.Fatalf("backoff did not cap: locked=%t retry=%v, want locked with %v", locked, retry, loginThrottleMaxDelay)
	}
}

func TestLoginThrottleSweep(t *testing.T) {
	fakeNow := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	throttle := newLoginThrottle()
	throttle.now = func() time.Time { return fakeNow }

	for i := 0; i < loginThrottleSweepAt; i++ {
		throttle.recordFailure(fmt.Sprintf("192.0.%d.%d|user", i/256, i%256))
	}
	fakeNow = fakeNow.Add(loginThrottleEntryTTL + time.Minute)
	throttle.recordFailure("198.51.100.1|user") // crosses the sweep threshold

	throttle.mu.Lock()
	remaining := len(throttle.fails)
	throttle.mu.Unlock()
	// Only entries still inside their lock window or the fresh one survive.
	if remaining > loginThrottleMaxFailures {
		t.Fatalf("sweep left %d entries, want a bounded map", remaining)
	}
}

func TestLoginThrottleKeyUsesHostAndLowercaseUsername(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "203.0.113.7:51000"
	if got := loginThrottleKey(req, "  Admin "); got != "203.0.113.7|admin" {
		t.Fatalf("key = %q, want 203.0.113.7|admin", got)
	}
	req.RemoteAddr = "203.0.113.7" // no port
	if got := loginThrottleKey(req, "admin"); got != "203.0.113.7|admin" {
		t.Fatalf("key without port = %q", got)
	}
}

func TestLoginHandlerThrottlesRepeatedFailures(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", "throttle-test-password")
	service := testService(t)
	fakeNow := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	service.throttle.now = func() time.Time { return fakeNow }
	h := &handlers{s: service}

	attempt := func(username, password string) *httptest.ResponseRecorder {
		t.Helper()
		body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
		req.RemoteAddr = "198.51.100.23:4433"
		rec := httptest.NewRecorder()
		h.login(rec, req)
		return rec
	}

	// Unknown usernames skip password hashing but still count as failures.
	for i := 0; i < loginThrottleMaxFailures-1; i++ {
		if rec := attempt("ghost", "wrong-password"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d, want 401", i+1, rec.Code)
		}
	}

	// The threshold failure still answers 401; subsequent attempts get 429.
	if rec := attempt("ghost", "wrong-password"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("threshold attempt: status %d, want 401", rec.Code)
	}
	rec := attempt("ghost", "wrong-password")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("locked attempt: status %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("locked attempt missing Retry-After")
	}

	// A different username from the same address is not affected.
	if rec := attempt("admin", "wrong-password"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("other username: status %d, want 401", rec.Code)
	}

	// After the lock expires the endpoint answers 401 again.
	fakeNow = fakeNow.Add(loginThrottleBaseDelay + time.Second)
	if rec := attempt("ghost", "wrong-password"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("post-lock attempt: status %d, want 401", rec.Code)
	}

	// A successful login clears the failure history for that key.
	if rec := attempt("admin", "throttle-test-password"); rec.Code != http.StatusOK {
		t.Fatalf("good login: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	for i := 0; i < loginThrottleMaxFailures-1; i++ {
		if rec := attempt("admin", "wrong-password"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("post-success attempt %d: status %d, want 401", i+1, rec.Code)
		}
	}
}
