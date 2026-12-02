package governance

import (
	"context"
	"path"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/nimbus-all-cloud/emulator/pkg/admissionctx"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

func grpcMetadata(ctx context.Context, key string) string {
	values, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	items := values.Get(strings.ToLower(key))
	if len(items) == 0 {
		return ""
	}
	return strings.TrimSpace(items[0])
}

func (e *Engine) blockingGRPCLock(ctx context.Context, provider, service, fullMethod string) *Lock {
	locks, err := e.ListLocks(ctx)
	if err != nil {
		e.logger.Warn("governance: inspect gRPC locks", "err", err)
		return nil
	}
	owner := grpcMetadata(ctx, LockOwnerHeader)
	if owner == "" {
		identity, _ := workspacectx.IdentityFrom(ctx)
		owner = identity.Principal
	}
	resourceID := grpcMetadata(ctx, "X-Nimbus-Resource-ID")
	for _, lock := range locks {
		if owner != "" && lock.Owner == owner {
			continue
		}
		if lock.Provider != "" && lock.Provider != provider {
			continue
		}
		if lock.Service != "" && lock.Service != service {
			continue
		}
		resourceMatch := lock.ResourceID != "" && resourceID != "" && lock.ResourceID == resourceID
		pathMatch := false
		if lock.PathPattern != "" {
			pathMatch, _ = path.Match(lock.PathPattern, fullMethod)
		}
		if resourceMatch || pathMatch {
			copy := lock
			return &copy
		}
	}
	return nil
}

func (e *Engine) grpcPreflight(ctx context.Context, fullMethod string) (string, string, error) {
	provider, service := gateway.ResolveGRPCMethod(fullMethod)
	workspace := workspacectx.From(ctx)
	if err := e.consumeRate(workspace); err != nil {
		if _, ok := err.(*QuotaError); ok {
			return provider, service, status.Error(codes.ResourceExhausted, err.Error())
		}
		return provider, service, status.Error(codes.Unavailable, err.Error())
	}
	if !gateway.GRPCReadOnly(fullMethod) {
		if lock := e.blockingGRPCLock(ctx, provider, service, fullMethod); lock != nil {
			return provider, service, status.Errorf(codes.FailedPrecondition, "resource locked by %s (%s)", lock.Owner, lock.ID)
		}
	}
	return provider, service, nil
}

func (e *Engine) GRPCUnaryInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		started := time.Now()
		provider, service, preflightErr := e.grpcPreflight(ctx, info.FullMethod)
		if preflightErr != nil {
			e.enqueueUsage(usageSample{workspace: workspacectx.From(ctx), provider: provider, service: service,
				latency: time.Since(started), mutation: !gateway.GRPCReadOnly(info.FullMethod), failed: true})
			return nil, preflightErr
		}
		ctx, admissionState := admissionctx.With(ctx)
		defer admissionState.Close()
		response, err := handler(ctx, request)
		if admissionState.Err() != nil {
			err = status.Error(codes.ResourceExhausted, admissionState.Err().Error())
			response = nil
		}
		e.enqueueUsage(usageSample{workspace: workspacectx.From(ctx), provider: provider, service: service,
			latency: time.Since(started), mutation: !gateway.GRPCReadOnly(info.FullMethod), failed: err != nil})
		return response, err
	}
}

func (e *Engine) GRPCStreamInterceptor() grpc.StreamServerInterceptor {
	return func(server any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		started := time.Now()
		ctx := stream.Context()
		provider, service, preflightErr := e.grpcPreflight(ctx, info.FullMethod)
		if preflightErr != nil {
			e.enqueueUsage(usageSample{workspace: workspacectx.From(ctx), provider: provider, service: service,
				latency: time.Since(started), mutation: !gateway.GRPCReadOnly(info.FullMethod), failed: true})
			return preflightErr
		}
		ctx, admissionState := admissionctx.With(ctx)
		defer admissionState.Close()
		stream = &governanceServerStream{ServerStream: stream, ctx: ctx}
		err := handler(server, stream)
		if admissionState.Err() != nil {
			err = status.Error(codes.ResourceExhausted, admissionState.Err().Error())
		}
		e.enqueueUsage(usageSample{workspace: workspacectx.From(ctx), provider: provider, service: service,
			latency: time.Since(started), mutation: !gateway.GRPCReadOnly(info.FullMethod), failed: err != nil})
		return err
	}
}

type governanceServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *governanceServerStream) Context() context.Context { return s.ctx }
