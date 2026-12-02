// Package admissionctx carries a mutable resource-admission result through a
// provider request without coupling provider or database packages to the
// governance engine. Provider helpers use it only to compensate native state
// when the shared registry rejects an otherwise completed create/update.
package admissionctx

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
)

type key struct{}

type State struct {
	mu  sync.Mutex
	err error
	id  string
}

var (
	nextID  atomic.Uint64
	bridges sync.Map
)

func With(ctx context.Context) (context.Context, *State) {
	state := &State{id: strconv.FormatUint(nextID.Add(1), 36)}
	bridges.Store(state.id, state)
	return context.WithValue(ctx, key{}, state), state
}

// Token and Attach bridge state through legacy protocol helpers that retain
// workspace/location values but reconstruct a context after parsing a form.
// Close removes the short-lived bridge entry at the provider boundary.
func Token(ctx context.Context) string {
	state, _ := ctx.Value(key{}).(*State)
	if state == nil {
		return ""
	}
	return state.id
}

func Attach(ctx context.Context, token string) context.Context {
	if state, ok := bridges.Load(token); ok {
		return context.WithValue(ctx, key{}, state)
	}
	return ctx
}

func (s *State) Close() {
	if s != nil && s.id != "" {
		bridges.Delete(s.id)
	}
}

func Record(ctx context.Context, err error) {
	if ctx == nil || err == nil {
		return
	}
	state, _ := ctx.Value(key{}).(*State)
	if state == nil {
		return
	}
	state.mu.Lock()
	if state.err == nil {
		state.err = err
	}
	state.mu.Unlock()
}

func Err(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.Value(key{}).(*State)
	if state == nil {
		return nil
	}
	return state.Err()
}

func (s *State) Err() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}
