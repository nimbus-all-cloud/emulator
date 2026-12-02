package dockerx

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
)

func TestContainerConfigsApplySecurityAndHealthSettings(t *testing.T) {
	health := &container.HealthConfig{
		Test:     []string{"CMD", "probe"},
		Interval: time.Second,
	}
	spec := ContainerSpec{
		Image:       "example:test",
		Env:         []string{"A=B"},
		Cmd:         []string{"serve"},
		Privileged:  true,
		Labels:      map[string]string{"managed": "true"},
		Healthcheck: health,
	}

	cfg, host := containerConfigs(spec)
	if !host.Privileged {
		t.Fatal("privileged setting was not copied to Docker HostConfig")
	}
	if cfg.Image != spec.Image || len(cfg.Cmd) != 1 || cfg.Cmd[0] != "serve" {
		t.Fatalf("container config not preserved: %#v", cfg)
	}
	if cfg.Healthcheck != health {
		t.Fatal("healthcheck was not copied to Docker container config")
	}
	if cfg.Labels["managed"] != "true" {
		t.Fatalf("labels not copied: %#v", cfg.Labels)
	}
}

func TestK3sContainerSpecIsPinnedPrivilegedAndReadinessChecked(t *testing.T) {
	t.Setenv(k3sImageEnv, "")
	spec := k3sContainerSpec("nimbus-eks-test", 16443)

	if spec.Image != DefaultK3sImage {
		t.Fatalf("image = %q, want %q", spec.Image, DefaultK3sImage)
	}
	if spec.Image == "rancher/k3s:latest" {
		t.Fatal("k3s image must be pinned, not latest")
	}
	if !spec.Privileged {
		t.Fatal("k3s must be privileged to manage its cgroups and mounts")
	}
	if spec.ExposedPort != "6443/tcp" || spec.HostPort != 16443 {
		t.Fatalf("unexpected port mapping: %q -> %d", spec.ExposedPort, spec.HostPort)
	}
	if spec.Healthcheck == nil || len(spec.Healthcheck.Test) < 2 {
		t.Fatalf("k3s readiness healthcheck missing: %#v", spec.Healthcheck)
	}
	if spec.Healthcheck.Test[0] != "CMD" {
		t.Fatalf("healthcheck must use exec form: %#v", spec.Healthcheck.Test)
	}
	if spec.Labels["io.nimbus.runtime"] != "k3s" {
		t.Fatalf("Nimbus runtime label missing: %#v", spec.Labels)
	}
}

func TestK3sImageOverride(t *testing.T) {
	t.Setenv(k3sImageEnv, "registry.example.test/nimbus/k3s:approved")
	if got := K3sImage(); got != "registry.example.test/nimbus/k3s:approved" {
		t.Fatalf("K3sImage() = %q", got)
	}
}

func TestRunK3sValidatesArguments(t *testing.T) {
	var c *Client
	if _, err := c.RunK3s(context.Background(), "", 6443); err == nil {
		t.Fatal("empty name should fail before accessing Docker")
	}
	if _, err := c.RunK3s(context.Background(), "cluster", 0); err == nil {
		t.Fatal("zero host port should fail before accessing Docker")
	}
}

func TestDiagnosticTailIsBounded(t *testing.T) {
	value := strings.Repeat("x", maxDiagnosticBytes) + "tail"
	got := diagnosticTail(value)
	if len(got) != maxDiagnosticBytes || !strings.HasSuffix(got, "tail") {
		t.Fatalf("diagnostic tail length/suffix = %d/%q", len(got), got[len(got)-4:])
	}
}
