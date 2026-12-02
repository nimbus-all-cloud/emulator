package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

// TestSharedInstanceParallelSessionConformance is the organization-scale CI
// isolation gate: many workspace-bound runs intentionally use identical cloud
// names and execute at the same time against one process/store. Every run must
// observe only its own bytes, registry rows, requests, and session evidence.
func TestSharedInstanceParallelSessionConformance(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", "shared-conformance-admin")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	application, err := app.New(app.Options{
		Gateway: gateway.Config{Port: "0", DefaultRegion: "us-east-1"},
		DB:      db.Config{SQLitePath: filepath.Join(t.TempDir(), "shared.db")},
		Logger:  quiet,
	})
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- application.ListenAndServe(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = application.Shutdown(ctx)
		<-serveErr
	})
	base := "http://" + listener.Addr().String()
	if err := waitHealthy(base + "/api/v1/health"); err != nil {
		t.Fatal(err)
	}

	const runs = 32
	manager := workspaces.New(application.Store())
	authService := auth.NewService(application.Store(), quiet)
	if _, err := authService.CreateUser("conformance", "Shared Conformance", auth.RoleDeveloper, "conformance-password", ""); err != nil {
		t.Fatalf("create conformance token owner: %v", err)
	}
	type runScope struct{ workspace, session, token, value string }
	scopes := make([]runScope, 0, runs)
	for i := 0; i < runs; i++ {
		workspace := fmt.Sprintf("parallel-%02d", i)
		session := fmt.Sprintf("run-%02d", i)
		if _, err := manager.Create(workspace, workspace, "parallel conformance", ""); err != nil {
			t.Fatal(err)
		}
		_, token, err := authService.CreateTokenWithScopes(session, auth.RoleDeveloper, workspace, "conformance", []string{"aws/s3"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		scopes = append(scopes, runScope{workspace: workspace, session: session, token: token, value: "payload-from-" + workspace})
	}

	client := &http.Client{Timeout: 15 * time.Second}
	do := func(scope runScope, method, path string, body []byte, provider bool) (int, []byte, error) {
		request, err := http.NewRequest(method, base+path, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		request.Header.Set(workspacectx.Header, scope.workspace)
		request.Header.Set(workspacectx.SessionHeader, scope.session)
		if provider {
			request.Header.Set(workspacectx.TokenHeader, scope.token)
			request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=nimbus/20260826/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00")
		} else {
			request.Header.Set("Authorization", "Bearer "+scope.token)
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := client.Do(request)
		if err != nil {
			return 0, nil, err
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		return response.StatusCode, raw, err
	}

	start := make(chan struct{})
	errorsCh := make(chan error, runs)
	var wait sync.WaitGroup
	for _, scope := range scopes {
		scope := scope
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			createBody, _ := json.Marshal(map[string]any{"id": scope.session, "name": scope.session, "source": "shared-conformance"})
			if status, raw, err := do(scope, http.MethodPost, "/api/v1/sessions", createBody, false); err != nil || status != http.StatusCreated {
				errorsCh <- fmt.Errorf("%s create session: HTTP %d %s: %v", scope.workspace, status, raw, err)
				return
			}
			if status, raw, err := do(scope, http.MethodPut, "/aws/shared-ci-bucket", nil, true); err != nil || status != http.StatusOK {
				errorsCh <- fmt.Errorf("%s create bucket: HTTP %d %s: %v", scope.workspace, status, raw, err)
				return
			}
			if status, raw, err := do(scope, http.MethodPut, "/aws/shared-ci-bucket/result.txt", []byte(scope.value), true); err != nil || status != http.StatusOK {
				errorsCh <- fmt.Errorf("%s put object: HTTP %d %s: %v", scope.workspace, status, raw, err)
				return
			}
			status, raw, err := do(scope, http.MethodGet, "/aws/shared-ci-bucket/result.txt", nil, true)
			if err != nil || status != http.StatusOK || string(raw) != scope.value {
				errorsCh <- fmt.Errorf("%s get own object: HTTP %d value=%q: %v", scope.workspace, status, raw, err)
				return
			}
			finishBody := []byte(`{"status":"passed","exit_code":0}`)
			if status, raw, err := do(scope, http.MethodPatch, "/api/v1/sessions/"+scope.session, finishBody, false); err != nil || status != http.StatusOK {
				errorsCh <- fmt.Errorf("%s finish session: HTTP %d %s: %v", scope.workspace, status, raw, err)
			}
		}()
	}
	close(start)
	wait.Wait()
	close(errorsCh)
	for err := range errorsCh {
		t.Error(err)
	}
	if t.Failed() {
		return
	}

	for _, scope := range scopes {
		status, raw, err := do(scope, http.MethodGet, "/api/v1/resources", nil, false)
		if err != nil || status != http.StatusOK {
			t.Fatalf("%s resources: HTTP %d %s: %v", scope.workspace, status, raw, err)
		}
		var resources struct {
			Resources []db.Resource `json:"resources"`
		}
		if err := json.Unmarshal(raw, &resources); err != nil {
			t.Fatal(err)
		}
		if len(resources.Resources) != 1 || resources.Resources[0].Workspace != scope.workspace || resources.Resources[0].ID != "aws/s3/bucket/shared-ci-bucket" {
			t.Fatalf("%s received cross-contaminated resources: %s", scope.workspace, raw)
		}

		status, raw, err = do(scope, http.MethodGet, "/api/v1/sessions/"+scope.session+"/requests?limit=100", nil, false)
		if err != nil || status != http.StatusOK {
			t.Fatalf("%s session requests: HTTP %d %s: %v", scope.workspace, status, raw, err)
		}
		var requests struct {
			Requests []db.RequestEntry `json:"requests"`
		}
		if err := json.Unmarshal(raw, &requests); err != nil {
			t.Fatal(err)
		}
		if len(requests.Requests) != 3 {
			t.Fatalf("%s request count = %d, want 3: %s", scope.workspace, len(requests.Requests), raw)
		}
		for _, request := range requests.Requests {
			if request.Workspace != scope.workspace || request.SessionID != scope.session {
				t.Fatalf("%s received cross-session request %+v", scope.workspace, request)
			}
			if strings.Contains(request.ResponseBody, "payload-from-") && !strings.Contains(request.ResponseBody, scope.value) {
				t.Fatalf("%s request evidence leaked another payload: %q", scope.workspace, request.ResponseBody)
			}
		}
	}
}
