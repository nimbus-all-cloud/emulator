package marketplace

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestLinuxCgroupIntegration(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("NOT-RUN: cgroup v2 requires Linux")
	}
	config, err := cgroupConfigFromValues("0.5", "64Mi", "/sys/fs/cgroup")
	if err != nil {
		t.Fatal(err)
	}
	id := validationID()
	resources, evidence, err := createRunCgroup(config, id)
	if err != nil {
		t.Skipf("NOT-RUN: delegated writable cgroup v2 CPU/memory controllers unavailable: %v", err)
	}
	defer func() {
		if err := resources.Close(); err != nil {
			t.Errorf("cgroup cleanup: %v", err)
		}
	}()
	if !evidence.Enforced || resources.FD() < 0 {
		t.Fatalf("cgroup capability evidence = %+v", evidence)
	}
	output, _, err := executeCommand(context.Background(), t.TempDir(), "/bin/sh", []string{"-c", "cat /proc/self/cgroup"}, []string{"PATH=/usr/bin:/bin"}, 32<<10, resources, nil)
	if err != nil {
		t.Skipf("NOT-RUN: atomic cgroup placement privileges unavailable: %v: %s", err, output)
	}
	if !strings.Contains(string(output), "nimbus-marketplace/"+id) {
		t.Fatalf("engine process is outside per-run cgroup: %q", output)
	}
	for path, want := range map[string]string{"cpu.max": "50000 100000", "memory.max": "67108864"} {
		raw, err := os.ReadFile("/sys/fs/cgroup/nimbus-marketplace/" + id + "/" + path)
		if err != nil || strings.TrimSpace(string(raw)) != want {
			t.Fatalf("live %s = %q, %v; want %q", path, raw, err, want)
		}
	}
}
