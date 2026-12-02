package gateway

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestResolveGRPCMethod(t *testing.T) {
	t.Parallel()
	tests := []struct {
		method   string
		provider string
		service  string
	}{
		{"/google.pubsub.v1.Publisher/CreateTopic", "gcp", "pubsub"},
		{"/google.pubsub.v1.Subscriber/Pull", "gcp", "pubsub"},
		{"/google.firestore.v1.Firestore/RunQuery", "gcp", "firestore"},
		{"/nimbus.aws.kms.v1.KMS/Encrypt", "aws", "kms"},
		{"/unknown.Service/Call", "gcp", "grpc"},
	}
	for _, test := range tests {
		test := test
		t.Run(test.method, func(t *testing.T) {
			t.Parallel()
			provider, service := ResolveGRPCMethod(test.method)
			if provider != test.provider || service != test.service {
				t.Fatalf("ResolveGRPCMethod(%q) = %s/%s, want %s/%s", test.method, provider, service, test.provider, test.service)
			}
		})
	}
}

func TestGRPCReadOnlyReleaseMethods(t *testing.T) {
	t.Parallel()
	for _, method := range []string{
		"/google.firestore.v1.Firestore/GetDocument",
		"/google.firestore.v1.Firestore/BatchGetDocuments",
		"/google.firestore.v1.Firestore/RunQuery",
		"/nimbus.aws.kms.v1.KMS/DescribeKey",
		"/nimbus.aws.kms.v1.KMS/ListAliases",
	} {
		if !GRPCReadOnly(method) {
			t.Errorf("%s should be read-only", method)
		}
	}
	for _, method := range []string{
		"/google.firestore.v1.Firestore/CreateDocument",
		"/google.pubsub.v1.Subscriber/Pull",
		"/nimbus.aws.kms.v1.KMS/Encrypt",
		"/nimbus.aws.kms.v1.KMS/CreateAlias",
	} {
		if GRPCReadOnly(method) {
			t.Errorf("%s should be mutating", method)
		}
	}
}

func TestGRPCRequestLoggingHonorsLevelAndFailureSeverity(t *testing.T) {
	var output bytes.Buffer
	deps := testDeps(t)
	deps.Logger = slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelError}))
	router := NewRouter(deps)

	router.recordGRPCCall(context.Background(), "/google.pubsub.v1.Publisher/CreateTopic", nil, 2*time.Millisecond)
	if output.Len() != 0 {
		t.Fatalf("ERROR logger emitted successful gRPC DEBUG record: %s", output.String())
	}

	router.recordGRPCCall(context.Background(), "/google.pubsub.v1.Publisher/CreateTopic", status.Error(codes.Internal, "failed"), 3*time.Millisecond)
	logs := output.String()
	for _, want := range []string{"level=ERROR", `msg="grpc request failed"`, "provider=gcp", "service=pubsub", "status=500", "duration_ms=3", "request_id=grpc_"} {
		if !strings.Contains(logs, want) {
			t.Errorf("gRPC failure log missing %q: %s", want, logs)
		}
	}
}
