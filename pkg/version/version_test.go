package version

import (
	"os"
	"strings"
	"testing"
)

func TestCurrentMatchesVersionFile(t *testing.T) {
	raw, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSpace(string(raw)); Current != want {
		t.Fatalf("version.Current = %q, VERSION = %q", Current, want)
	}
}
