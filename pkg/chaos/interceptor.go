package chaos

import (
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// NamespaceHeader carries the chaos namespace on a provider call. A rule
// with an empty namespace is global and applies to every request; a
// namespaced rule applies only to requests carrying this header with the
// same value.
const NamespaceHeader = "X-Nimbus-Namespace"

// defaultErrorStatus / defaultErrorBody are the short-circuit response when
// a rule does not specify its own.
const (
	defaultErrorStatus = http.StatusServiceUnavailable
	defaultErrorBody   = `{"error":"chaos injected"}`
)

// Interceptor returns the gateway interceptor applied to every resolved
// provider call. Order of effects: latency first (a REAL wall-clock sleep,
// even under a frozen clock), then the probabilistic error short-circuit,
// then the real handler. With no matching rule the call passes through
// untouched; rules are cached for 1s so an empty ruleset costs ~nothing.
func (e *Engine) Interceptor() gateway.Interceptor {
	return func(provider, service string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			request := matchRequest{
				Workspace: workspacectx.From(r.Context()),
				Namespace: r.Header.Get(NamespaceHeader),
				Provider:  provider,
				Service:   service,
				Path:      r.URL.Path,
			}
			if scenario := e.matchScenario(request); scenario != nil {
				action, err := e.consumeScenario(r.Context(), scenario.ID)
				if err != nil {
					writeError(w, http.StatusInternalServerError, "scenario progress could not be persisted")
					return
				}
				if action != nil {
					if action.Step.LatencyMS > 0 {
						time.Sleep(time.Duration(action.Step.LatencyMS) * time.Millisecond)
					}
					if action.Step.Status != 0 {
						writeScenarioResponse(w, action)
						return
					}
					// A pass-through scenario step deliberately shadows random chaos
					// rules, making a scripted success phase deterministic.
					next.ServeHTTP(w, r)
					return
				}
			}
			rule := e.match(request)
			if rule == nil {
				next.ServeHTTP(w, r)
				return
			}
			if rule.LatencyMS > 0 {
				time.Sleep(time.Duration(rule.LatencyMS) * time.Millisecond)
			}
			if rule.ErrorRate > 0 && rand.Float64() < rule.ErrorRate {
				writeFault(w, rule)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// writeFault short-circuits the request with the rule's error. Status
// defaults to 503, body to {"error":"chaos injected"}; a 429 fault carries
// Retry-After: 1.
func writeFault(w http.ResponseWriter, rule *Rule) {
	status := rule.ErrorStatus
	if status == 0 {
		status = defaultErrorStatus
	}
	body := rule.ErrorBody
	if body == "" {
		body = defaultErrorBody
	}
	w.Header().Set("Content-Type", "application/json")
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "1")
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
