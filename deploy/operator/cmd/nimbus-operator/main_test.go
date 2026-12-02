package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type recordedRequest struct {
	method, path, authorization, workspace string
	body                                   map[string]any
}

type requestRecorder struct {
	mu       sync.Mutex
	requests []recordedRequest
}

func (r *requestRecorder) add(req *http.Request) recordedRequest {
	recorded := recordedRequest{
		method: req.Method, path: req.URL.RequestURI(),
		authorization: req.Header.Get("Authorization"),
		workspace:     req.Header.Get("X-Nimbus-Workspace"),
	}
	if req.Body != nil {
		_ = json.NewDecoder(req.Body).Decode(&recorded.body)
	}
	r.mu.Lock()
	r.requests = append(r.requests, recorded)
	r.mu.Unlock()
	return recorded
}

func (r *requestRecorder) snapshot() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedRequest(nil), r.requests...)
}

func testController(t *testing.T, kubeHandler, nimbusHandler http.Handler) (*controller, *httptest.Server, *httptest.Server) {
	t.Helper()
	kubeServer := httptest.NewServer(kubeHandler)
	nimbusServer := httptest.NewServer(nimbusHandler)
	t.Cleanup(kubeServer.Close)
	t.Cleanup(nimbusServer.Close)
	return &controller{
		kube:   &kubeClient{apiClient: &apiClient{base: kubeServer.URL, token: "kube-token", http: kubeServer.Client()}, namespace: "operators"},
		nimbus: &nimbusClient{apiClient: &apiClient{base: nimbusServer.URL, token: "admin-token", http: nimbusServer.Client()}},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		image:  "nimbus/emulator:test",
	}, kubeServer, nimbusServer
}

func readyObject(kind, name string) customResource {
	return customResource{
		APIVersion: apiGroup + "/" + apiVersion, Kind: kind,
		Metadata: metadata{Name: name, Namespace: "operators", UID: "uid-123", Generation: 7, Finalizers: []string{finalizer}},
		Spec:     map[string]any{}, Status: map[string]any{},
	}
}

func TestOperatorLicensePolicy(t *testing.T) {
	for name, test := range map[string]struct {
		status  licenseStatus
		wantErr bool
	}{
		"off remains backward compatible": {status: licenseStatus{Enforcement: "off"}},
		"warn remains observable":         {status: licenseStatus{Enforcement: "warn"}},
		"enterprise active":               {status: licenseStatus{Enforcement: licenseModeEnforce, State: licenseStateActive, Tier: "enterprise", Features: []string{operatorFeature}}},
		"enterprise grace":                {status: licenseStatus{Enforcement: licenseModeEnforce, State: licenseStateGrace, Tier: "enterprise", Features: []string{operatorFeature}}},
		"team enforced":                   {status: licenseStatus{Enforcement: licenseModeEnforce, State: licenseStateActive, Tier: "team"}, wantErr: true},
		"expired enterprise":              {status: licenseStatus{Enforcement: licenseModeEnforce, State: "expired", Tier: "enterprise", Features: []string{operatorFeature}}, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			err := operatorLicenseAllowed(test.status)
			if (err != nil) != test.wantErr {
				t.Fatalf("operatorLicenseAllowed(%+v) = %v", test.status, err)
			}
		})
	}
}

func TestReconcileInstanceAppliesOwnedWorkload(t *testing.T) {
	var kubeRequests requestRecorder
	kubeHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := kubeRequests.add(r)
		if r.Method != http.MethodPatch {
			t.Fatalf("unexpected Kubernetes method %s", r.Method)
		}
		if strings.Contains(r.URL.Path, "/deployments/") || strings.Contains(r.URL.Path, "/services/") {
			metadata, _ := request.body["metadata"].(map[string]any)
			owners, _ := metadata["ownerReferences"].([]any)
			if len(owners) != 1 || owners[0].(map[string]any)["uid"] != "uid-123" {
				t.Fatalf("workload owner reference = %#v", owners)
			}
			if r.URL.Query().Get("fieldManager") != "nimbus-operator" {
				t.Fatalf("field manager missing from %s", r.URL.RequestURI())
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})
	ctrl, _, _ := testController(t, kubeHandler, http.NotFoundHandler())
	object := readyObject("NimbusInstance", "team-a")
	object.Spec = map[string]any{"image": "registry.example/nimbus:0.6.0", "replicas": float64(2), "databaseURLSecret": "team-db", "logLevel": "DEBUG"}

	if err := ctrl.reconcileInstance(context.Background(), object); err != nil {
		t.Fatal(err)
	}
	requests := kubeRequests.snapshot()
	if len(requests) != 3 {
		t.Fatalf("Kubernetes requests = %d, want deployment, service, status", len(requests))
	}
	if !strings.Contains(requests[0].path, "/deployments/team-a?") || !strings.Contains(requests[1].path, "/services/team-a?") {
		t.Fatalf("apply paths = %q, %q", requests[0].path, requests[1].path)
	}
	if requests[2].path != "/apis/platform.nimbus.dev/v1alpha1/namespaces/operators/nimbusinstances/team-a/status" {
		t.Fatalf("status path = %q", requests[2].path)
	}
	deploymentJSON, err := json.Marshal(requests[0].body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(deploymentJSON), `"name":"NIMBUS_LOG_LEVEL","value":"DEBUG"`) {
		t.Fatalf("deployment does not carry requested log level: %s", deploymentJSON)
	}
	status := requests[2].body["status"].(map[string]any)
	if status["endpoint"] != "http://team-a.operators.svc:1704" || status["observedGeneration"] != float64(7) {
		t.Fatalf("status = %#v", status)
	}
}

func TestReconcileInstanceRejectsInvalidLogLevel(t *testing.T) {
	ctrl, _, _ := testController(t, http.NotFoundHandler(), http.NotFoundHandler())
	object := readyObject("NimbusInstance", "invalid-logs")
	object.Spec = map[string]any{"logLevel": "TRACE"}
	if err := ctrl.reconcileInstance(context.Background(), object); err == nil || !strings.Contains(err.Error(), "spec.logLevel") {
		t.Fatalf("error = %v, want log-level validation failure", err)
	}
}

func TestReconcileInstanceRejectsReplicatedSQLite(t *testing.T) {
	ctrl, _, _ := testController(t, http.NotFoundHandler(), http.NotFoundHandler())
	object := readyObject("NimbusInstance", "unsafe")
	object.Spec = map[string]any{"replicas": float64(2)}
	if err := ctrl.reconcileInstance(context.Background(), object); err == nil || !strings.Contains(err.Error(), "databaseURLSecret") {
		t.Fatalf("error = %v, want shared database requirement", err)
	}
}

func TestReconcileWorkspaceUsesAdminAPIAndPublishesStatus(t *testing.T) {
	var kubeRequests, nimbusRequests requestRecorder
	kubeHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kubeRequests.add(r)
		w.WriteHeader(http.StatusOK)
	})
	nimbusHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := nimbusRequests.add(r)
		if request.authorization != "Bearer admin-token" {
			t.Fatalf("authorization = %q", request.authorization)
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	ctrl, _, _ := testController(t, kubeHandler, nimbusHandler)
	object := readyObject("NimbusWorkspace", "payments")
	object.Spec = map[string]any{"displayName": "Payments", "description": "CI state", "owner": "platform"}

	if err := ctrl.reconcileWorkspace(context.Background(), object); err != nil {
		t.Fatal(err)
	}
	nimbus := nimbusRequests.snapshot()
	if len(nimbus) != 2 || nimbus[0].method != http.MethodPost || nimbus[0].path != "/api/v1/workspaces" || nimbus[1].method != http.MethodPatch || nimbus[1].path != "/api/v1/workspaces/payments" {
		t.Fatalf("Nimbus calls = %#v", nimbus)
	}
	if nimbus[0].body["owner"] != "platform" || nimbus[1].body["display_name"] != "Payments" {
		t.Fatalf("workspace payloads = %#v, %#v", nimbus[0].body, nimbus[1].body)
	}
	if len(kubeRequests.snapshot()) != 1 || !strings.HasSuffix(kubeRequests.snapshot()[0].path, "/nimbusworkspaces/payments/status") {
		t.Fatalf("status calls = %#v", kubeRequests.snapshot())
	}
}

func TestReconcileChaosRulePersistsExternalID(t *testing.T) {
	var kubeRequests, nimbusRequests requestRecorder
	kubeHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kubeRequests.add(r)
		w.WriteHeader(http.StatusOK)
	})
	nimbusHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := nimbusRequests.add(r)
		if request.workspace != "payments" {
			t.Fatalf("workspace = %q", request.workspace)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":42}`))
	})
	ctrl, _, _ := testController(t, kubeHandler, nimbusHandler)
	object := readyObject("NimbusChaosRule", "slow-s3")
	object.Spec = map[string]any{"workspace": "payments", "provider": "aws", "service": "s3", "latencyMs": float64(250), "errorRate": 0.1}

	if err := ctrl.reconcileChaosRule(context.Background(), object); err != nil {
		t.Fatal(err)
	}
	requests := nimbusRequests.snapshot()
	if len(requests) != 1 || requests[0].path != "/api/v1/chaos/rules" || requests[0].body["latency_ms"] != float64(250) {
		t.Fatalf("Nimbus chaos request = %#v", requests)
	}
	statusRequest := kubeRequests.snapshot()[0]
	status := statusRequest.body["status"].(map[string]any)
	if status["externalID"] != float64(42) || status["workspace"] != "payments" {
		t.Fatalf("chaos status = %#v", status)
	}
}
