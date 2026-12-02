package gateway

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// Middleware per SPEC §3.6, applied to every provider call:
// recovery → request inspector (+ audit on mutating methods, principal extraction).

// wrapProviderCall chains the gateway middleware around a resolved service mux.
func (r *Router) wrapProviderCall(provider, service string, next http.Handler) http.Handler {
	return r.recovery(r.inspector(provider, service, next))
}

// recovery turns a panic into a 500 JSON response.
func (r *Router) recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				r.deps.LoggerOrDefault().Error("gateway: panic recovered",
					"panic", rec, "method", req.Method, "path", req.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				json.NewEncoder(w).Encode(map[string]string{"error": "internal error"})
			}
		}()
		next.ServeHTTP(w, req)
	})
}

// inspector records EVERY provider call into api_requests and mutating calls
// into audit_logs. Store failures are logged, never fatal.
func (r *Router) inspector(provider, service string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		start := time.Now()
		principal := extractPrincipal(req)
		requestID := strings.TrimSpace(req.Header.Get("X-Nimbus-Request-ID"))
		if requestID == "" {
			requestID = randomRequestID()
		}
		req.Header.Set("X-Nimbus-Request-ID", requestID)
		w.Header().Set("X-Nimbus-Request-ID", requestID)
		sessionID := strings.TrimSpace(req.Header.Get(workspacectx.SessionHeader))

		var reqBody string
		if raw, ok := readAndRestore(req); ok {
			reqBody = redactBody(truncate(string(raw), db.MaxCapturedBody), req.Header.Get("Content-Type"))
		}

		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK, limit: db.MaxCapturedBody}
		next.ServeHTTP(rec, req)
		elapsed := time.Since(start)
		latency := elapsed.Milliseconds()
		if r.deps.Observer != nil {
			r.deps.Observer.ObserveProvider(provider, service, req.Method, rec.status, elapsed)
		}

		store := r.deps.Store
		if store == nil {
			return
		}
		log := r.deps.LoggerOrDefault()
		if err := store.WriteRequestContext(req.Context(), db.RequestEntry{
			Provider: provider, Service: service,
			Method: req.Method, Path: req.URL.Path,
			Status: rec.status, LatencyMs: latency,
			Principal: principal, SessionID: sessionID, RequestID: requestID,
			RequestBody:  reqBody,
			ResponseBody: redactBody(rec.body.String(), rec.Header().Get("Content-Type")),
		}); err != nil {
			log.Warn("gateway: write request log failed", "err", err)
		}
		if isMutating(req.Method) {
			if err := store.WriteAuditContext(req.Context(), db.AuditEntry{
				Provider: provider, Service: service,
				Action:    req.Method + " " + req.URL.Path,
				Principal: principal, SessionID: sessionID, RequestID: requestID,
				Detail: truncate(reqBody, db.MaxCapturedBody),
				Status: rec.status,
			}); err != nil {
				log.Warn("gateway: write audit log failed", "err", err)
			}
		}
	})
}

func randomRequestID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return "req_" + hex.EncodeToString(raw[:])
}

func redactBody(body, contentType string) string {
	if body == "" {
		return body
	}
	var value any
	if strings.Contains(strings.ToLower(contentType), "json") && json.Unmarshal([]byte(body), &value) == nil {
		redactValue(value)
		if raw, err := json.Marshal(value); err == nil {
			return string(raw)
		}
	}
	if strings.Contains(strings.ToLower(contentType), "x-www-form-urlencoded") {
		if values, err := url.ParseQuery(body); err == nil {
			for key := range values {
				if sensitiveKey(key) {
					values[key] = []string{"[REDACTED]"}
				}
			}
			return values.Encode()
		}
	}
	return body
}

func redactValue(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if sensitiveKey(key) {
				typed[key] = "[REDACTED]"
			} else {
				redactValue(child)
			}
		}
	case []any:
		for _, child := range typed {
			redactValue(child)
		}
	}
}

func sensitiveKey(key string) bool {
	key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "-", ""), "_", ""))
	for _, fragment := range []string{"password", "passwd", "secret", "token", "authorization", "credential", "privatekey", "accesskey", "session"} {
		if strings.Contains(key, fragment) {
			return true
		}
	}
	return false
}

func isMutating(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// responseRecorder captures status and up to `limit` bytes of the body.
type responseRecorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
	limit  int
}

func (r *responseRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(p []byte) (int, error) {
	remaining := r.limit - r.body.Len()
	if remaining > 0 {
		if len(p) > remaining {
			r.body.Write(p[:remaining])
		} else {
			r.body.Write(p)
		}
	}
	return r.ResponseWriter.Write(p)
}

// Flush implements http.Flusher so streaming handlers keep working.
func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// readAndRestore buffers the entire request body and puts it back so
// downstream handlers can read it again. Bodies are small in practice for an
// emulator; capture truncation happens at the call site.
func readAndRestore(req *http.Request) ([]byte, bool) {
	if req.Body == nil {
		return nil, false
	}
	raw, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, false
	}
	req.Body = io.NopCloser(bytes.NewReader(raw))
	req.ContentLength = int64(len(raw))
	return raw, len(raw) > 0
}

// parseFormValues parses an application/x-www-form-urlencoded body.
func parseFormValues(body []byte) (url.Values, error) {
	return url.ParseQuery(string(body))
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// extractPrincipal best-effort extracts the caller principal for the audit
// log (SPEC §3.4): SigV4 access key id, basic-auth user, JWT subject/email,
// Azure client id header, or a truncated bearer token.
func extractPrincipal(req *http.Request) string {
	if identity, ok := workspacectx.IdentityFrom(req.Context()); ok && identity.Principal != "" {
		return identity.Principal
	}
	auth := req.Header.Get("Authorization")
	if strings.HasPrefix(auth, "AWS4-HMAC-SHA256") {
		for _, part := range strings.Split(strings.TrimPrefix(auth, "AWS4-HMAC-SHA256"), ",") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(part, "Credential=") {
				cred := strings.TrimPrefix(part, "Credential=")
				if i := strings.IndexByte(cred, '/'); i > 0 {
					return cred[:i]
				}
				return cred
			}
		}
		return ""
	}
	if v := req.Header.Get("x-ms-client-id"); v != "" {
		return v
	}
	if strings.HasPrefix(auth, "Basic ") {
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "Basic ")); err == nil {
			if i := strings.IndexByte(string(raw), ':'); i > 0 {
				return string(raw[:i])
			}
		}
		return ""
	}
	if strings.HasPrefix(auth, "Bearer ") {
		tok := strings.TrimPrefix(auth, "Bearer ")
		if p := jwtClaim(tok, "email", "sub", "appid", "client_id"); p != "" {
			return p
		}
		if len(tok) > 16 {
			return "bearer:" + tok[:16]
		}
		if tok != "" {
			return "bearer:" + tok
		}
	}
	return ""
}

// jwtClaim decodes the payload of an unsigned JWT and returns the first
// matching claim. Best-effort; tokens are never validated (SPEC §3.4).
func jwtClaim(tok string, claims ...string) string {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(payload, &m) != nil {
		return ""
	}
	for _, c := range claims {
		if v, ok := m[c].(string); ok && v != "" {
			return v
		}
	}
	return ""
}
