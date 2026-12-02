package auth

import (
	"context"
	"net/http"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// GRPCUnaryInterceptor applies the same strict workspace/token contract used
// by HTTP provider endpoints to unary RPCs.
func (s *Service) GRPCUnaryInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		scoped, p, httpStatus, reason := s.authorizeGRPC(ctx, info.FullMethod)
		if reason != "" {
			s.auditDeniedGRPC(ctx, p, info.FullMethod, httpStatus, reason)
			return nil, grpcAuthorizationError(httpStatus, reason)
		}
		return handler(scoped, req)
	}
}

// GRPCStreamInterceptor protects streaming RPCs and replaces the stream
// context with the authenticated workspace context before service code runs.
func (s *Service) GRPCStreamInterceptor() grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		scoped, p, httpStatus, reason := s.authorizeGRPC(stream.Context(), info.FullMethod)
		if reason != "" {
			s.auditDeniedGRPC(stream.Context(), p, info.FullMethod, httpStatus, reason)
			return grpcAuthorizationError(httpStatus, reason)
		}
		return handler(srv, &scopedServerStream{ServerStream: stream, ctx: scoped})
	}
}

type scopedServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *scopedServerStream) Context() context.Context { return s.ctx }

func (s *Service) authorizeGRPC(ctx context.Context, fullMethod string) (context.Context, *Principal, int, string) {
	if s.st == nil || !s.Enabled() {
		return workspacectx.With(ctx, workspacectx.DefaultName), nil, 0, ""
	}
	s.EnsureBootstrap()
	md, _ := metadata.FromIncomingContext(ctx)
	token := firstGRPCMetadata(md, strings.ToLower(workspacectx.TokenHeader))
	if token == "" {
		if authorization := firstGRPCMetadata(md, "authorization"); strings.HasPrefix(authorization, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		}
	}
	p, ok := s.principalFromProviderCredential(token)
	if !ok {
		return ctx, nil, http.StatusUnauthorized, "authentication required; use the bundled nimbus proxy endpoint (default localhost:1705) or send x-nimbus-token"
	}

	request := &http.Request{Header: make(http.Header)}
	if workspace := firstGRPCMetadata(md, strings.ToLower(workspacectx.Header)); workspace != "" {
		request.Header.Set(workspacectx.Header, workspace)
	}
	scoped, httpStatus, err := s.scopePrincipal(request, p)
	if err != nil {
		return ctx, p, httpStatus, err.Error()
	}
	provider, service := gateway.ResolveGRPCMethod(fullMethod)
	if !scopeAllows(scoped.ServiceScopes, provider, service) {
		return ctx, scoped, http.StatusForbidden, "token service scope denied for " + provider + "/" + service
	}
	if enabled, err := s.workspaces.ServiceEnabled(scoped.Workspace, provider, service); err != nil {
		return ctx, scoped, http.StatusInternalServerError, "workspace service permission lookup failed"
	} else if !enabled {
		return ctx, scoped, http.StatusForbidden, "service disabled for workspace"
	}
	if scoped.Role == RoleViewer && !gateway.GRPCReadOnly(fullMethod) {
		return ctx, scoped, http.StatusForbidden, "viewer token is read-only"
	}
	ctx = WithPrincipal(ctx, scoped)
	ctx = workspacectx.With(ctx, scoped.Workspace)
	return ctx, scoped, 0, ""
}

func firstGRPCMetadata(md metadata.MD, key string) string {
	values := md.Get(strings.ToLower(key))
	if len(values) == 0 {
		return ""
	}
	return strings.TrimSpace(values[0])
}

func grpcAuthorizationError(httpStatus int, reason string) error {
	code := codes.Internal
	switch httpStatus {
	case http.StatusBadRequest:
		code = codes.InvalidArgument
	case http.StatusUnauthorized:
		code = codes.Unauthenticated
	case http.StatusForbidden:
		code = codes.PermissionDenied
	case http.StatusNotFound:
		code = codes.NotFound
	}
	return status.Error(code, reason)
}

func (s *Service) auditDeniedGRPC(ctx context.Context, p *Principal, fullMethod string, httpStatus int, reason string) {
	if s == nil || s.st == nil || gateway.GRPCReadOnly(fullMethod) {
		return
	}
	md, _ := metadata.FromIncomingContext(ctx)
	workspace := workspacectx.DefaultName
	if p != nil && p.Workspace != "" {
		workspace = p.Workspace
	} else if requested := firstGRPCMetadata(md, strings.ToLower(workspacectx.Header)); workspacectx.Validate(requested) == nil {
		if exists, err := s.workspaces.Exists(requested); err == nil && exists {
			workspace = requested
		}
	}
	ctx = workspacectx.With(context.Background(), workspace)
	principal := "anonymous"
	if p != nil {
		principal = p.Username
		ctx = WithPrincipal(ctx, p)
	}
	provider, service := gateway.ResolveGRPCMethod(fullMethod)
	requestID := firstGRPCMetadata(md, "x-nimbus-request-id")
	if requestID == "" {
		requestID = "denied_grpc_" + newID()
	}
	if err := s.st.WriteAuditContext(ctx, db.AuditEntry{
		Provider: provider, Service: service, Action: "GRPC " + fullMethod,
		Principal: principal, SessionID: firstGRPCMetadata(md, strings.ToLower(workspacectx.SessionHeader)),
		RequestID: requestID, Status: httpStatus,
		Detail: "authorization denied: " + reason + " (protobuf body omitted by redaction policy)",
	}); err != nil {
		s.log.Warn("auth: write denied gRPC audit", "err", err, "method", fullMethod)
	}
}
