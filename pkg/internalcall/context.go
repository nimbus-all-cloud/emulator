// Package internalcall marks requests created by trusted Nimbus components.
// The marker cannot be forged over HTTP because its context key is private.
package internalcall

import "context"

type trustedKey struct{}

// WithTrusted marks an in-process request that may reuse an already-resolved
// workspace/identity instead of presenting an external provider credential.
func WithTrusted(ctx context.Context) context.Context {
	return context.WithValue(ctx, trustedKey{}, true)
}

// Trusted reports whether WithTrusted marked ctx inside this process.
func Trusted(ctx context.Context) bool {
	value, _ := ctx.Value(trustedKey{}).(bool)
	return value
}
