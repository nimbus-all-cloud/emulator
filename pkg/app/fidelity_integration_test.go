package app_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func TestFidelityEmulatorCaptureIsolatedReplayAndCleanup(t *testing.T) {
	testApp := bootWorkspaceTestApp(t)
	authService := auth.NewService(testApp.app.Store(), testApp.log)
	_, token, err := authService.CreateToken("fidelity-admin", auth.RoleAdmin, "default", "admin", time.Hour)
	if err != nil {
		t.Fatalf("create admin token: %v", err)
	}

	status, raw := testApp.request(t, token, "default", http.MethodPost, "/api/v1/fidelity/captures", []byte(`{
		"name":"isolated-s3","source":"emulator","provider":"aws","service":"s3",
		"method":"PUT","path_pattern":"/replay-bucket"
	}`), map[string]string{"Content-Type": "application/json"})
	requireStatus(t, status, raw, http.StatusCreated, "create fidelity capture")
	var capture struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &capture); err != nil || capture.ID == "" {
		t.Fatalf("decode capture: %v body=%s", err, raw)
	}

	status, raw = testApp.request(t, token, "default", http.MethodPut, "/aws/replay-bucket", nil, nil)
	requireStatus(t, status, raw, http.StatusOK, "captured S3 create")
	status, raw = testApp.request(t, token, "default", http.MethodPost, "/api/v1/fidelity/captures/"+capture.ID+"/stop", nil, nil)
	requireStatus(t, status, raw, http.StatusOK, "stop fidelity capture")

	status, raw = testApp.request(t, token, "default", http.MethodPost, "/api/v1/fidelity/captures/"+capture.ID+"/replay", []byte(`{}`), map[string]string{"Content-Type": "application/json"})
	requireStatus(t, status, raw, http.StatusCreated, "replay fidelity capture")
	var run struct {
		ID              string `json:"id"`
		Status          string `json:"status"`
		TargetWorkspace string `json:"target_workspace"`
		Total           int    `json:"total"`
		Matched         int    `json:"matched"`
		Errors          int    `json:"errors"`
	}
	if err := json.Unmarshal(raw, &run); err != nil {
		t.Fatalf("decode replay run: %v body=%s", err, raw)
	}
	if run.Status != "completed" || run.Total != 1 || run.Matched != 1 || run.Errors != 0 || run.TargetWorkspace == "" {
		t.Fatalf("replay run=%+v", run)
	}
	exists, err := workspaces.New(testApp.app.Store()).Exists(run.TargetWorkspace)
	if err != nil || exists {
		t.Fatalf("disposable replay workspace exists=%v err=%v", exists, err)
	}
	if count := countWorkspaceRows(t, testApp.app.Store(), "resources", run.TargetWorkspace); count != 0 {
		t.Fatalf("disposable replay resources remain: %d", count)
	}
	status, raw = testApp.request(t, token, "default", http.MethodGet, "/api/v1/fidelity/replays/"+run.ID+"/diffs", nil, nil)
	requireStatus(t, status, raw, http.StatusOK, "read replay evidence")
}
