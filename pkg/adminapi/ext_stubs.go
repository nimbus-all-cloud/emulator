package adminapi

import (
	"google.golang.org/grpc"

	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

// ProviderInterceptor assigns the backward-compatible default workspace while
// auth is disabled and enforces workspace-bound API tokens or signed dashboard
// sessions on provider calls while auth is enabled. It also runs first-boot
// admin bootstrap when auth is on.
//
// Implemented by the auth feature (internal/auth, adminapi/auth.go).
func ProviderInterceptor(st *db.Store) gateway.Interceptor {
	svc := authService(Deps{Store: st})
	if svc.Enabled() {
		svc.EnsureBootstrap()
	}
	return svc.ProviderInterceptor()
}

// AuthenticationEnabled reports the effective environment/settings policy.
// It is used by startup diagnostics so an authenticated deployment never
// advertises an AWS CLI command that cannot succeed without a Nimbus token.
func AuthenticationEnabled(st *db.Store) bool {
	return authService(Deps{Store: st}).Enabled()
}

// GRPCMiddleware applies the same auth/workspace policy to gRPC provider
// calls. Request/audit recording is appended by internal/app after auth so it
// observes the resolved workspace and identity.
func GRPCMiddleware(st *db.Store) gateway.GRPCMiddleware {
	svc := authService(Deps{Store: st})
	if svc.Enabled() {
		svc.EnsureBootstrap()
	}
	return gateway.GRPCMiddleware{
		Unary:  []grpc.UnaryServerInterceptor{svc.GRPCUnaryInterceptor()},
		Stream: []grpc.StreamServerInterceptor{svc.GRPCStreamInterceptor()},
	}
}

// ExtraMigrations returns the auth schema (auth_users, auth_tokens,
// auth_meta). Always applied — empty tables are harmless while auth is off.
//
// Implemented by the auth feature.
func ExtraMigrations() []db.Migration {
	out := auth.Migrations()
	out = append(out, workspaces.Migrations()...)
	return out
}
