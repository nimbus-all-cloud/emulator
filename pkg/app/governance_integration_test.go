package app_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func TestGovernanceQuotaRejectsAndCompensatesProviderNativeState(t *testing.T) {
	testApp := bootWorkspaceTestApp(t)
	manager := workspaces.New(testApp.app.Store())
	authService := auth.NewService(testApp.app.Store(), testApp.log)

	type providerCase struct {
		name, table, firstPath, secondPath string
		method                             string
		headers                            map[string]string
	}
	cases := []providerCase{
		{name: "aws-s3", table: "aws_s3_buckets", method: http.MethodPut, firstPath: "/aws/quota-one", secondPath: "/aws/quota-two"},
		{name: "aws-query", table: "aws_sqs_queues", method: http.MethodPost, firstPath: "/aws/?Action=CreateQueue&QueueName=quota-one", secondPath: "/aws/?Action=CreateQueue&QueueName=quota-two"},
		{name: "gcp", table: "gcp_gcs_buckets", method: http.MethodPost, firstPath: "/gcp/storage/v1/b?project=nimbus-project", secondPath: "/gcp/storage/v1/b?project=nimbus-project", headers: map[string]string{"Content-Type": "application/json"}},
		{name: "azure", table: "azure_blob_containers", method: http.MethodPut, firstPath: "/azure/quota-one?restype=container", secondPath: "/azure/quota-two?restype=container"},
	}

	for index, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			workspace := fmt.Sprintf("quota-%d", index)
			if _, err := manager.Create(workspace, workspace, "governance integration", "admin"); err != nil {
				t.Fatalf("create workspace: %v", err)
			}
			_, token, err := authService.CreateToken(testCase.name, auth.RoleAdmin, workspace, "admin", time.Hour)
			if err != nil {
				t.Fatalf("create token: %v", err)
			}
			status, body := testApp.request(t, token, workspace, http.MethodPut, "/api/v1/governance/quota",
				[]byte(`{"max_resources":1}`), map[string]string{"Content-Type": "application/json"})
			requireStatus(t, status, body, http.StatusOK, "set quota")

			firstBody := []byte(nil)
			secondBody := []byte(nil)
			if testCase.name == "gcp" {
				firstBody = []byte(`{"name":"quota-one"}`)
				secondBody = []byte(`{"name":"quota-two"}`)
			}
			status, body = testApp.request(t, token, workspace, testCase.method, testCase.firstPath, firstBody, testCase.headers)
			if status < 200 || status >= 300 {
				t.Fatalf("first create status %d: %s", status, body)
			}
			status, body = testApp.request(t, token, workspace, testCase.method, testCase.secondPath, secondBody, testCase.headers)
			requireStatus(t, status, body, http.StatusTooManyRequests, "quota-rejected create")

			if got := countWorkspaceRows(t, testApp.app.Store(), testCase.table, workspace); got != 1 {
				t.Fatalf("%s native rows = %d, want 1 after compensation", testCase.table, got)
			}
			if got := countWorkspaceRows(t, testApp.app.Store(), "resources", workspace); got != 1 {
				t.Fatalf("registry rows = %d, want 1", got)
			}
			ctx := workspacectx.With(context.Background(), workspace)
			var rejectedEvents int
			if err := testApp.app.Store().DB().QueryRowContext(ctx, testApp.app.Store().Rebind(`SELECT COUNT(*)
				FROM governance_resource_events WHERE workspace=? AND action='create'`), workspace).Scan(&rejectedEvents); err != nil {
				t.Fatalf("count resource events: %v", err)
			}
			if rejectedEvents != 1 {
				t.Fatalf("create ledger events = %d, want 1", rejectedEvents)
			}
		})
	}
}
