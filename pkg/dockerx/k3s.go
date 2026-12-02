package dockerx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
)

// DefaultK3sImage is intentionally versioned. The rancher/k3s project does
// not maintain the latest tag, so cluster behavior must not change merely
// because an operator pulls images again.
const DefaultK3sImage = "rancher/k3s:v1.34.1-k3s1"

const k3sImageEnv = "NIMBUS_K3S_IMAGE"

// K3sImage returns the tested default image, or the explicit operator
// override used by air-gapped/private registries.
func K3sImage() string {
	if image := strings.TrimSpace(os.Getenv(k3sImageEnv)); image != "" {
		return image
	}
	return DefaultK3sImage
}

// RunK3s starts a privileged single-node k3s server and waits for its
// in-container Kubernetes /readyz probe to pass. Running the healthcheck in
// the child container works both when Nimbus runs directly on the host and
// when it runs as a sibling container through a mounted Docker socket.
//
// If k3s exits or never becomes ready, the failed child is removed and the
// detailed error includes its recent logs so the provider can safely fall
// back to simulated mode without publishing a dead API endpoint.
func (c *Client) RunK3s(ctx context.Context, name string, hostPort int) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("dockerx: k3s container name is required")
	}
	if hostPort <= 0 {
		return "", errors.New("dockerx: k3s host port must be positive")
	}

	id, err := c.RunContainer(ctx, k3sContainerSpec(name, hostPort))
	if err != nil {
		return "", err
	}
	if err := c.WaitHealthy(ctx, id); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		cleanupErr := c.StopRemove(cleanupCtx, id)
		cancel()
		if cleanupErr != nil {
			return "", fmt.Errorf("dockerx: k3s readiness failed: %w; cleanup failed: %v", err, cleanupErr)
		}
		return "", fmt.Errorf("dockerx: k3s readiness failed: %w", err)
	}
	return id, nil
}

func k3sContainerSpec(name string, hostPort int) ContainerSpec {
	return ContainerSpec{
		Image:       K3sImage(),
		Name:        name,
		Cmd:         []string{"server", "--disable", "traefik", "--tls-san", "127.0.0.1"},
		ExposedPort: "6443/tcp",
		HostPort:    hostPort,
		// A normal k3s server runs kubelet/containerd and must manage cgroups
		// and mounts. Privilege is deliberately scoped to this child only.
		Privileged: true,
		Labels: map[string]string{
			"io.nimbus.managed": "true",
			"io.nimbus.runtime": "k3s",
		},
		Healthcheck: &container.HealthConfig{
			Test:        []string{"CMD", "kubectl", "get", "--raw=/readyz", "--request-timeout=2s"},
			Interval:    time.Second,
			Timeout:     3 * time.Second,
			StartPeriod: 30 * time.Second,
			Retries:     30,
		},
	}
}
