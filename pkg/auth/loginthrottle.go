package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Login throttling slows online password guessing against
// POST /api/v1/auth/login. Argon2id hashing makes offline cracks expensive
// but does nothing against an attacker who simply retries the endpoint, so
// failed attempts are counted per client-IP+username pair and the pair is
// locked out with an exponentially growing cooldown.
const (
	// loginThrottleMaxFailures is the number of consecutive failures allowed
	// before a key starts serving 429 responses.
	loginThrottleMaxFailures = 5
	// loginThrottleBaseDelay is the first lock duration; every further
	// failure doubles it up to loginThrottleMaxDelay.
	loginThrottleBaseDelay = time.Second
	loginThrottleMaxDelay  = 5 * time.Minute
	// loginThrottleEntryTTL bounds how long an idle failure record is kept.
	loginThrottleEntryTTL = 30 * time.Minute
	// loginThrottleSweepAt triggers a lazy sweep once the map grows past
	// this many keys, bounding memory on hostile scanners.
	loginThrottleSweepAt = 1024
)

type loginFailure struct {
	count       int
	lockedUntil time.Time
	updatedAt   time.Time
}

// loginThrottle is an in-memory, per-process failure tracker. Nimbus is a
// single-node local tool, so process-local state is sufficient and keeps the
// store free of scanner noise.
type loginThrottle struct {
	mu    sync.Mutex
	fails map[string]*loginFailure
	now   func() time.Time // replaceable in tests
}

func newLoginThrottle() *loginThrottle {
	return &loginThrottle{fails: map[string]*loginFailure{}, now: now}
}

// loginThrottleKey scopes throttling to one client address and username so a
// attacker guessing one account cannot lock out other users or addresses.
func loginThrottleKey(r *http.Request, username string) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return host + "|" + strings.ToLower(strings.TrimSpace(username))
}

// check reports whether the key is currently locked and, if so, how long the
// caller should wait before retrying.
func (t *loginThrottle) check(key string) (retryAfter time.Duration, locked bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, ok := t.fails[key]
	if !ok {
		return 0, false
	}
	if remaining := f.lockedUntil.Sub(t.now()); remaining > 0 {
		return remaining, true
	}
	return 0, false
}

// recordFailure counts one failed attempt and (re)locks the key once the
// failure threshold is reached, doubling the lock duration each time.
func (t *loginThrottle) recordFailure(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.fails) >= loginThrottleSweepAt {
		t.sweepLocked()
	}
	f, ok := t.fails[key]
	if !ok {
		f = &loginFailure{}
		t.fails[key] = f
	}
	f.count++
	f.updatedAt = t.now()
	if f.count >= loginThrottleMaxFailures {
		delay := loginThrottleBaseDelay << min(f.count-loginThrottleMaxFailures, 10)
		if delay > loginThrottleMaxDelay {
			delay = loginThrottleMaxDelay
		}
		f.lockedUntil = f.updatedAt.Add(delay)
	}
}

// reset clears the key after a successful login.
func (t *loginThrottle) reset(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.fails, key)
}

// sweepLocked drops expired locks and idle records. Callers must hold t.mu.
func (t *loginThrottle) sweepLocked() {
	cutoff := t.now().Add(-loginThrottleEntryTTL)
	for key, f := range t.fails {
		if f.updatedAt.Before(cutoff) && !f.lockedUntil.After(t.now()) {
			delete(t.fails, key)
		}
	}
}
