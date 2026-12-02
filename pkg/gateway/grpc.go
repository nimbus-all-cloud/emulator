package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/nimbus-all-cloud/emulator/pkg/cloudctx"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// ResolveGRPCMethod maps a registered RPC method to Nimbus's provider/service
// catalog. Keeping resolution here gives Pub/Sub, Firestore, KMS, auth,
// permissions, logging, and future gRPC services one source of truth.
func ResolveGRPCMethod(fullMethod string) (provider, service string) {
	switch {
	case strings.HasPrefix(fullMethod, "/google.pubsub.v1.Publisher/"),
		strings.HasPrefix(fullMethod, "/google.pubsub.v1.Subscriber/"):
		return "gcp", "pubsub"
	case strings.HasPrefix(fullMethod, "/google.firestore.v1.Firestore/"):
		return "gcp", "firestore"
	case strings.HasPrefix(fullMethod, "/nimbus.aws.kms.v1.KMS/"):
		return "aws", "kms"
	default:
		return "gcp", "grpc"
	}
}

// GRPCReadOnly reports whether an RPC is safe for a viewer token. Pull and
// StreamingPull are deliberately treated as mutations because they lease and
// update delivery state.
func GRPCReadOnly(fullMethod string) bool {
	operation := fullMethod
	if slash := strings.LastIndexByte(operation, '/'); slash >= 0 {
		operation = operation[slash+1:]
	}
	return strings.HasPrefix(operation, "Get") || strings.HasPrefix(operation, "List") ||
		strings.HasPrefix(operation, "Describe") || strings.HasPrefix(operation, "BatchGet") ||
		strings.HasPrefix(operation, "RunQuery")
}

// GRPCUnaryInterceptor records every unary provider call and audits mutating
// calls. It is chained after auth so the workspace and principal attached by
// the auth interceptor are available here.
func (r *Router) GRPCUnaryInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		provider, _ := ResolveGRPCMethod(info.FullMethod)
		var err error
		ctx, err = r.grpcLocationContext(ctx, provider)
		if err != nil {
			return nil, err
		}
		start := time.Now()
		response, err := handler(ctx, req)
		r.recordGRPCCall(ctx, info.FullMethod, err, time.Since(start))
		return response, err
	}
}

// GRPCStreamInterceptor is the streaming counterpart to
// GRPCUnaryInterceptor. It records one entry when the stream finishes.
func (r *Router) GRPCStreamInterceptor() grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		provider, _ := ResolveGRPCMethod(info.FullMethod)
		ctx, err := r.grpcLocationContext(stream.Context(), provider)
		if err != nil {
			return err
		}
		stream = &locationServerStream{ServerStream: stream, ctx: ctx}
		start := time.Now()
		err = handler(srv, stream)
		r.recordGRPCCall(stream.Context(), info.FullMethod, err, time.Since(start))
		return err
	}
}

type locationServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *locationServerStream) Context() context.Context { return s.ctx }

func (r *Router) grpcLocationContext(ctx context.Context, provider string) (context.Context, error) {
	region := grpcMetadataValue(ctx, strings.ToLower(cloudctx.RegionHeader))
	partition := grpcMetadataValue(ctx, strings.ToLower(cloudctx.PartitionHeader))
	if region == "" {
		if provider == "gcp" {
			region = "us-central1"
		} else {
			region = r.deps.Config.DefaultRegion
		}
	}
	if partition == "" {
		partition = provider
	}
	if !cloudctx.ValidRegion(region) || !cloudctx.ValidPartition(partition) || !partitionMatchesProvider(provider, partition) {
		return ctx, status.Error(codes.InvalidArgument, "invalid Nimbus region or partition metadata")
	}
	return cloudctx.With(ctx, region, partition), nil
}

func (r *Router) recordGRPCCall(ctx context.Context, fullMethod string, callErr error, elapsed time.Duration) {
	if r == nil {
		return
	}
	provider, service := ResolveGRPCMethod(fullMethod)
	httpStatus := grpcHTTPStatus(status.Code(callErr))
	requestID := "grpc_" + strings.TrimPrefix(randomRequestID(), "req_")
	sessionID := grpcMetadataValue(ctx, strings.ToLower(workspacectx.SessionHeader))
	logLevel := slog.LevelDebug
	message := "grpc request completed"
	if httpStatus >= http.StatusInternalServerError {
		logLevel = slog.LevelError
		message = "grpc request failed"
	}
	r.deps.LoggerOrDefault().LogAttrs(ctx, logLevel, message,
		slog.String("provider", provider),
		slog.String("service", service),
		slog.String("method", fullMethod),
		slog.Int("status", httpStatus),
		slog.Int64("duration_ms", elapsed.Milliseconds()),
		slog.String("request_id", requestID),
	)
	if r.deps.Observer != nil {
		r.deps.Observer.ObserveProvider(provider, service, "GRPC", httpStatus, elapsed)
	}
	if r.deps.Store == nil {
		return
	}
	identity, _ := workspacectx.IdentityFrom(ctx)
	entry := db.RequestEntry{
		Provider: provider, Service: service, Method: "GRPC", Path: fullMethod,
		Status: httpStatus, LatencyMs: elapsed.Milliseconds(), Principal: identity.Principal,
		SessionID: sessionID, RequestID: requestID,
		RequestBody: "[protobuf body omitted]", ResponseBody: grpcErrorDetail(callErr),
	}
	if err := r.deps.Store.WriteRequestContext(ctx, entry); err != nil {
		r.deps.LoggerOrDefault().Warn("gateway: write gRPC request log", "err", err)
	}
	if !GRPCReadOnly(fullMethod) {
		detail := "gRPC mutation (protobuf body omitted by redaction policy)"
		if callErr != nil {
			detail += ": " + grpcErrorDetail(callErr)
		}
		if err := r.deps.Store.WriteAuditContext(ctx, db.AuditEntry{
			Provider: provider, Service: service, Action: "GRPC " + fullMethod,
			Principal: identity.Principal, SessionID: sessionID, RequestID: requestID,
			Detail: detail, Status: httpStatus,
		}); err != nil {
			r.deps.LoggerOrDefault().Warn("gateway: write gRPC audit log", "err", err)
		}
	}
}

func grpcMetadataValue(ctx context.Context, key string) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	values := md.Get(strings.ToLower(key))
	if len(values) == 0 {
		return ""
	}
	return strings.TrimSpace(values[0])
}

func grpcHTTPStatus(code codes.Code) int {
	switch code {
	case codes.OK:
		return 200
	case codes.InvalidArgument, codes.FailedPrecondition, codes.OutOfRange:
		return 400
	case codes.Unauthenticated:
		return 401
	case codes.PermissionDenied:
		return 403
	case codes.NotFound:
		return 404
	case codes.AlreadyExists, codes.Aborted:
		return 409
	case codes.ResourceExhausted:
		return 429
	case codes.Unimplemented:
		return 501
	case codes.Unavailable:
		return 503
	case codes.DeadlineExceeded:
		return 504
	default:
		return 500
	}
}

func grpcErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	message := status.Convert(err).Message()
	if len(message) > db.MaxCapturedBody {
		return message[:db.MaxCapturedBody]
	}
	return message
}
