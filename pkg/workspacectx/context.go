// Package workspacectx defines Nimbus's request-scoped workspace contract.
// It deliberately has no storage or auth dependencies, so database, gateway,
// auth, and provider packages can all share it without import cycles.
package workspacectx

import (
	"context"
	"fmt"
	"strings"
)

const (
	DefaultName   = "default"
	Header        = "X-Nimbus-Workspace"
	TokenHeader   = "X-Nimbus-Token"
	SessionHeader = "X-Nimbus-Session"
)

type key struct{}
type identityKey struct{}

// Identity is the dependency-neutral authenticated actor metadata shared by
// auth, gateway audit, and admin middleware.
type Identity struct {
	Principal string
	Role      string
	Kind      string
	TokenID   string
}

// With returns a child context scoped to name. Callers must validate external
// input first; an empty value is normalized to the backward-compatible
// default workspace.
func With(ctx context.Context, name string) context.Context {
	name = strings.TrimSpace(name)
	if name == "" {
		name = DefaultName
	}
	return context.WithValue(ctx, key{}, name)
}

// From returns the context workspace, defaulting to "default" for legacy
// callers and all requests while authentication is disabled.
func From(ctx context.Context) string {
	if ctx != nil {
		if name, ok := ctx.Value(key{}).(string); ok && name != "" {
			return name
		}
	}
	return DefaultName
}

// Explicit reports whether a workspace was deliberately attached.
func Explicit(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	name, ok := ctx.Value(key{}).(string)
	return name, ok && name != ""
}

func WithIdentity(ctx context.Context, identity Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, identity)
}

func IdentityFrom(ctx context.Context) (Identity, bool) {
	if ctx == nil {
		return Identity{}, false
	}
	identity, ok := ctx.Value(identityKey{}).(Identity)
	return identity, ok
}

// Validate accepts stable DNS-label-like workspace identifiers. Names are
// used as API identifiers, never interpolated into SQL or filesystem paths.
func Validate(name string) error {
	if len(name) < 1 || len(name) > 63 {
		return fmt.Errorf("workspace must be 1-63 characters")
	}
	for i, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-'
		if !ok || (r == '-' && (i == 0 || i == len(name)-1)) {
			return fmt.Errorf("workspace must be a lowercase DNS label")
		}
	}
	return nil
}
