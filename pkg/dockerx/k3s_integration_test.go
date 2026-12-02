package dockerx

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

// TestRunK3sIntegration is opt-in because it starts a real privileged K3s
// child container. It is the regression test for Docker Desktop/cgroup-v2
// environments where an unprivileged child exits immediately with a
// read-only /sys/fs/cgroup error.
func TestRunK3sIntegration(t *testing.T) {
	if os.Getenv("NIMBUS_DOCKER_INTEGRATION") != "1" {
		t.Skip("set NIMBUS_DOCKER_INTEGRATION=1 to run the privileged k3s regression test")
	}
	docker := Detect()
	if !docker.Available() {
		t.Skip("Docker daemon unavailable")
	}
	port, err := docker.AllocPort()
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("nimbus-k3s-integration-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	id, err := docker.RunK3s(ctx, name, port)
	cancel()
	if err != nil {
		t.Fatalf("RunK3s: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := docker.StopRemove(ctx, id); err != nil {
			t.Errorf("cleanup k3s container: %v", err)
		}
	}()

	inspectCtx, inspectCancel := context.WithTimeout(context.Background(), 5*time.Second)
	inspect, err := docker.Raw().ContainerInspect(inspectCtx, id, client.ContainerInspectOptions{})
	inspectCancel()
	if err != nil {
		t.Fatalf("inspect k3s container: %v", err)
	}
	if inspect.Container.HostConfig == nil || !inspect.Container.HostConfig.Privileged {
		t.Fatalf("k3s child is not privileged: %#v", inspect.Container.HostConfig)
	}
	if inspect.Container.State == nil || !inspect.Container.State.Running || inspect.Container.State.Health == nil || inspect.Container.State.Health.Status != "healthy" {
		t.Fatalf("k3s child did not remain healthy: %#v", inspect.Container.State)
	}
}
