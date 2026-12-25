package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

func testService(t *testing.T, enabled bool) (*Service, *db.Store) {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "conformance.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.ApplyMigrations(Migrations()); err != nil {
		t.Fatal(err)
	}
	return NewService(store, featuregate.Static(map[featuregate.Key]bool{
		featuregate.PublicConformancePortal: enabled,
	})), store
}

func reportJSON(generatedAt string, passed, failed, skipped int) []byte {
	ops := make([]map[string]string, 0, passed+failed+skipped)
	for _, status := range []struct {
		name  string
		count int
	}{{"passed", passed}, {"failed", failed}, {"skipped", skipped}} {
		for i := 0; i < status.count; i++ {
			ops = append(ops, map[string]string{"op": fmt.Sprintf("%s-%d", status.name, i), "status": status.name, "reason": "private operation reason"})
		}
	}
	body, _ := json.Marshal(map[string]any{
		"suite": Suite, "version": Version, "generated_at": generatedAt,
		"docker_available": true,
		"services":         []any{map[string]any{"provider": "aws", "service": "private-service-name", "ops": ops}},
	})
	return body
}

func perform(t *testing.T, handler http.Handler, method, path string, body []byte, ctx context.Context) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if ctx != nil {
		req = req.WithContext(ctx)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response.Code, response.Body.Bytes()
}

func TestPublicRoutesDefaultDisabledAndEmptyWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%v", enabled), func(t *testing.T) {
			service, _ := testService(t, enabled)
			mux := http.NewServeMux()
			RegisterPublicRoutes(mux, service)
			for _, path := range []string{"/api/v1/public/conformance/scores", "/api/v1/public/conformance/scores/history"} {
				status, body := perform(t, mux, http.MethodGet, path, nil, nil)
				want := http.StatusNotFound
				if enabled {
					want = http.StatusOK
				}
				if status != want {
					t.Fatalf("GET %s status=%d body=%s", path, status, body)
				}
				var payload map[string]any
				if json.Unmarshal(body, &payload) != nil {
					t.Fatalf("non-JSON response: %s", body)
				}
				if !enabled {
					errorObject, ok := payload["error"].(map[string]any)
					if !ok || errorObject["code"] == nil || errorObject["message"] == nil {
						t.Fatalf("missing structured error: %s", body)
					}
				}
			}
			if enabled {
				_, body := perform(t, mux, http.MethodGet, "/api/v1/public/conformance/scores", nil, nil)
				var latest struct {
					Score       *PublicScore `json:"score"`
					Methodology string       `json:"methodology"`
				}
				if err := json.Unmarshal(body, &latest); err != nil || latest.Score != nil || latest.Methodology != Methodology {
					t.Fatalf("empty latest = %+v, body=%s, err=%v", latest, body, err)
				}
			}
		})
	}
}

func TestIngestionRequiresWorkspaceAdministratorWhenAuthEnabled(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	service, store := testService(t, false)
	body := reportJSON("2026-12-23T12:00:00Z", 1, 0, 0)
	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Role: auth.RoleDeveloper, Workspace: "default"})
	status, response := perform(t, http.HandlerFunc(service.Ingest), http.MethodPost, "/api/v1/conformance/scores", body, ctx)
	if status != http.StatusForbidden || !strings.Contains(string(response), `"code":"administrator_required"`) {
		t.Fatalf("developer ingestion status=%d body=%s", status, response)
	}
	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM conformance_public_scores`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("denied ingestion stored %d rows, err=%v", count, err)
	}
	ctx = auth.WithPrincipal(context.Background(), &auth.Principal{Role: auth.RoleAdmin, Workspace: "team-a"})
	status, response = perform(t, http.HandlerFunc(service.Ingest), http.MethodPost, "/api/v1/conformance/scores", body, ctx)
	if status != http.StatusCreated {
		t.Fatalf("admin ingestion status=%d body=%s", status, response)
	}
}

func TestStrictReportValidation(t *testing.T) {
	service, _ := testService(t, false)
	valid := reportJSON("2026-12-23T12:00:00Z", 1, 0, 0)
	tests := map[string][]byte{
		"empty":          {},
		"malformed":      []byte(`{`),
		"unknown field":  append(valid[:len(valid)-1], []byte(`,"workspace":"secret"}`)...),
		"trailing value": append(valid, []byte(` {}`)...),
		"null services":  []byte(`{"suite":"nimbus-conformance","version":"v1","generated_at":"2026-12-23T12:00:00Z","services":null}`),
		"wrong suite":    []byte(`{"suite":"other","version":"v1","generated_at":"2026-12-23T12:00:00Z","services":[]}`),
		"wrong version":  []byte(`{"suite":"nimbus-conformance","version":"v2","generated_at":"2026-12-23T12:00:00Z","services":[]}`),
		"bad timestamp":  []byte(`{"suite":"nimbus-conformance","version":"v1","generated_at":"yesterday","services":[]}`),
		"bad provider":   []byte(`{"suite":"nimbus-conformance","version":"v1","generated_at":"2026-12-23T12:00:00Z","services":[{"provider":"other","service":"s3","ops":[]}]}`),
		"bad operation":  []byte(`{"suite":"nimbus-conformance","version":"v1","generated_at":"2026-12-23T12:00:00Z","services":[{"provider":"aws","service":"s3","ops":[{"op":"not valid","status":"passed"}]}]}`),
		"bad status":     []byte(`{"suite":"nimbus-conformance","version":"v1","generated_at":"2026-12-23T12:00:00Z","services":[{"provider":"aws","service":"s3","ops":[{"op":"create","status":"unknown"}]}]}`),
		"oversized body": bytes.Repeat([]byte(" "), maxBodySize+1),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			status, response := perform(t, http.HandlerFunc(service.Ingest), http.MethodPost, "/api/v1/conformance/scores", body, nil)
			if status != http.StatusBadRequest || !strings.Contains(string(response), `"code":"invalid_report"`) {
				t.Fatalf("status=%d body=%s", status, response)
			}
		})
	}
}

func TestScoreMathAndContentAddressedIdempotence(t *testing.T) {
	service, store := testService(t, false)
	body := reportJSON("2026-12-23T12:00:00-03:00", 2, 1, 2)
	status, first := perform(t, http.HandlerFunc(service.Ingest), http.MethodPost, "/api/v1/conformance/scores", body, nil)
	if status != http.StatusCreated {
		t.Fatalf("ingestion status=%d body=%s", status, first)
	}
	var response struct {
		Score PublicScore `json:"score"`
	}
	if err := json.Unmarshal(first, &response); err != nil {
		t.Fatal(err)
	}
	score := response.Score
	if score.Operations != 5 || score.Passed != 2 || score.Failed != 1 || score.Skipped != 2 || score.Score != float64(2)/3*100 {
		t.Fatalf("incorrect aggregate: %+v", score)
	}
	if score.GeneratedAt != "2026-12-23T15:00:00.000000000Z" || !strings.HasPrefix(score.ID, "sha256:") {
		t.Fatalf("noncanonical identity/timestamp: %+v", score)
	}
	var changed map[string]any
	_ = json.Unmarshal(body, &changed)
	changed["docker_available"] = false
	services := changed["services"].([]any)
	services[0].(map[string]any)["service"] = "different-private-name"
	changedBody, _ := json.Marshal(changed)
	status, second := perform(t, http.HandlerFunc(service.Ingest), http.MethodPost, "/api/v1/conformance/scores", changedBody, nil)
	if status != http.StatusCreated || !bytes.Equal(first, second) {
		t.Fatalf("idempotent response differs: status=%d first=%s second=%s", status, first, second)
	}
	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM conformance_public_scores`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("idempotent rows=%d err=%v", count, err)
	}
	zero := Project(Report{Suite: Suite, Version: Version, GeneratedAt: time.Now(), Services: []ServiceResult{{Ops: []OpResult{{Status: "skipped"}}}}})
	if zero.Score != 0 || zero.Operations != 1 {
		t.Fatalf("zero scored operations = %+v", zero)
	}
}

func TestHistoryStableDescendingPaginationAndMalformedInputs(t *testing.T) {
	service, _ := testService(t, true)
	for i, timestamp := range []string{
		"2026-12-20T00:00:00Z", "2026-12-21T00:00:00Z", "2026-12-22T00:00:00Z",
		"2026-12-22T00:00:00Z", "2026-12-23T00:00:00Z",
	} {
		status, body := perform(t, http.HandlerFunc(service.Ingest), http.MethodPost, "/api/v1/conformance/scores", reportJSON(timestamp, i+1, 0, 0), nil)
		if status != http.StatusCreated {
			t.Fatalf("ingest %d: %d %s", i, status, body)
		}
	}
	mux := http.NewServeMux()
	RegisterPublicRoutes(mux, service)
	seen := []string{}
	cursor := ""
	for page := 0; page < 3; page++ {
		path := "/api/v1/public/conformance/scores/history?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		status, body := perform(t, mux, http.MethodGet, path, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("history status=%d body=%s", status, body)
		}
		var response struct {
			Items      []PublicScore `json:"items"`
			NextCursor *string       `json:"next_cursor"`
		}
		if err := json.Unmarshal(body, &response); err != nil {
			t.Fatal(err)
		}
		for _, item := range response.Items {
			seen = append(seen, item.ID)
		}
		if response.NextCursor == nil {
			cursor = ""
		} else {
			cursor = *response.NextCursor
		}
	}
	if len(seen) != 5 || len(map[string]bool{seen[0]: true, seen[1]: true, seen[2]: true, seen[3]: true, seen[4]: true}) != 5 {
		t.Fatalf("pagination duplicated or lost records: %v", seen)
	}
	all, next, err := service.History(context.Background(), "", 100)
	if err != nil || next != nil || len(all) != 5 {
		t.Fatalf("full history len=%d next=%v err=%v", len(all), next, err)
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].GeneratedAt < all[i].GeneratedAt || (all[i-1].GeneratedAt == all[i].GeneratedAt && all[i-1].ID < all[i].ID) {
			t.Fatalf("unstable order at %d: %+v", i, all)
		}
	}
	for _, path := range []string{
		"/api/v1/public/conformance/scores/history?cursor=not-a-cursor",
		"/api/v1/public/conformance/scores/history?limit=0",
		"/api/v1/public/conformance/scores/history?limit=101",
	} {
		status, body := perform(t, mux, http.MethodGet, path, nil, nil)
		if status != http.StatusBadRequest || !strings.Contains(string(body), `"error"`) {
			t.Fatalf("GET %s status=%d body=%s", path, status, body)
		}
	}
}

func TestCrossTenantReadsAreIdenticalAndResponsesExcludePrivateFields(t *testing.T) {
	service, store := testService(t, true)
	ctxA := workspacectx.With(context.Background(), "team-a")
	status, body := perform(t, http.HandlerFunc(service.Ingest), http.MethodPost, "/api/v1/conformance/scores", reportJSON("2026-12-23T12:00:00Z", 3, 1, 1), ctxA)
	if status != http.StatusCreated {
		t.Fatalf("ingestion status=%d body=%s", status, body)
	}
	mux := http.NewServeMux()
	RegisterPublicRoutes(mux, service)
	for _, path := range []string{"/api/v1/public/conformance/scores", "/api/v1/public/conformance/scores/history"} {
		statusA, responseA := perform(t, mux, http.MethodGet, path, nil, ctxA)
		statusB, responseB := perform(t, mux, http.MethodGet, path, nil, workspacectx.With(context.Background(), "team-b"))
		if statusA != http.StatusOK || statusB != http.StatusOK || !bytes.Equal(responseA, responseB) {
			t.Fatalf("tenant responses differ: %d/%d %s %s", statusA, statusB, responseA, responseB)
		}
		lower := strings.ToLower(string(responseA) + string(body))
		for _, private := range []string{"workspace", "team-a", "team-b", "provider", "reason", "docker", "private-service", "inputs", "logs", "plan", "module"} {
			if strings.Contains(lower, private) {
				t.Fatalf("response contains private field/value %q: %s", private, lower)
			}
		}
	}
	rows, err := store.DB().Query(`PRAGMA table_info(conformance_public_scores)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns := []string{}
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, typ string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &primaryKey); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	if got := strings.Join(columns, ","); got != "id,suite,version,generated_at,services,operations,passed,failed,skipped,score" {
		t.Fatalf("private persistence columns present: %s", got)
	}
}

func TestStructuredErrorsNormalizeExistingAuthDenials(t *testing.T) {
	handler := StructuredErrors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"authentication required"}`)
	}))
	status, body := perform(t, handler, http.MethodPost, "/api/v1/conformance/scores", nil, nil)
	if status != http.StatusUnauthorized || !strings.Contains(string(body), `"code":"unauthorized"`) || !strings.Contains(string(body), `"details":null`) {
		t.Fatalf("status=%d body=%s", status, body)
	}
}
