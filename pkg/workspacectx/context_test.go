package workspacectx

import (
	"context"
	"testing"
)

func TestContextDefaultsAndValidation(t *testing.T) {
	if got := From(context.Background()); got != DefaultName {
		t.Fatalf("default = %q", got)
	}
	if got := From(With(context.Background(), "team-a")); got != "team-a" {
		t.Fatalf("scoped = %q", got)
	}
	for _, valid := range []string{"default", "a", "team-42"} {
		if err := Validate(valid); err != nil {
			t.Errorf("Validate(%q): %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "Team", "-team", "team_1"} {
		if err := Validate(invalid); err == nil {
			t.Errorf("Validate(%q) unexpectedly succeeded", invalid)
		}
	}
}
