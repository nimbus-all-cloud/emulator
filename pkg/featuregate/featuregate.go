// Package featuregate provides Nimbus's process-local feature delivery seam.
//
// Gates are evaluated once during application startup. Core correctness,
// authentication, authorization, migrations, licensing, and destructive
// operations must never depend on a feature gate. A remote evaluator may
// implement Gate in the future, but the built-in environment evaluator stays
// deterministic and has no network dependency.
package featuregate

import (
	"fmt"
	"os"
	"strings"
)

// Key identifies a remotely deliverable product surface.
type Key string

const (
	// Dashboard controls the embedded operational dashboard. It defaults on in
	// the all-in-one distribution and remains reversible for recovery/testing.
	Dashboard Key = "dashboard"
)

// Gate answers whether a feature is available for this process.
type Gate interface {
	Enabled(Key) bool
}

type definition struct {
	env       string
	defaultOn bool
}

var definitions = map[Key]definition{
	Dashboard: {env: "NIMBUS_DASHBOARD_ENABLED", defaultOn: true},
}

// Set is an immutable, process-local gate snapshot.
type Set struct {
	values map[Key]bool
}

// Defaults returns the source-build defaults.
func Defaults() Set {
	return Static(nil)
}

// Static builds a gate snapshot from explicit overrides. Missing known keys
// retain their source-build defaults; unknown keys always evaluate false.
func Static(overrides map[Key]bool) Set {
	values := make(map[Key]bool, len(definitions))
	for key, def := range definitions {
		values[key] = def.defaultOn
	}
	for key, enabled := range overrides {
		if _, known := definitions[key]; known {
			values[key] = enabled
		}
	}
	return Set{values: values}
}

// FromEnv evaluates all built-in gates once from the process environment.
func FromEnv() (Set, error) {
	return FromLookup(os.LookupEnv)
}

// FromLookup is the testable form of FromEnv.
func FromLookup(lookup func(string) (string, bool)) (Set, error) {
	set := Defaults()
	for key, def := range definitions {
		raw, present := lookup(def.env)
		if !present {
			continue
		}
		enabled, err := parseBool(raw)
		if err != nil {
			return Set{}, fmt.Errorf("%s: %w", def.env, err)
		}
		set.values[key] = enabled
	}
	return set, nil
}

// Enabled implements Gate.
func (s Set) Enabled(key Key) bool {
	enabled, known := s.values[key]
	return known && enabled
}

// EnvName returns the environment variable for a known gate.
func EnvName(key Key) string {
	return definitions[key].env
}

func parseBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("expected one of 1, true, yes, on, 0, false, no, or off; got %q", raw)
	}
}
