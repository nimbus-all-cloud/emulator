// Package dockerx wraps Docker operations and preserves simulated fallbacks.
//
// Every Docker-backed service follows the contract:
//
//	if docker.Available() { real } else { simulated }
//
// Simulated resources carry "simulated": true in attributes. Never error
// because Docker is missing.
package dockerx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// ErrUnavailable is returned by operations when Docker is not reachable.
var ErrUnavailable = errors.New("dockerx: docker not available")

const maxDiagnosticBytes = 4096

// Client wraps the Docker SDK client. The inner client is nil when Docker is
// unavailable; all methods are nil-safe.
type Client struct {
	cli *client.Client
}

// Detect checks DOCKER_HOST or /var/run/docker.sock and pings the daemon with
// a 2s timeout. It always returns a non-nil Client; check Available().
func Detect() *Client {
	if os.Getenv("DOCKER_HOST") == "" {
		if _, err := os.Stat("/var/run/docker.sock"); err != nil {
			return &Client{}
		}
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return &Client{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := cli.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true}); err != nil {
		cli.Close()
		return &Client{}
	}
	return &Client{cli: cli}
}

// Available reports whether a reachable Docker daemon was detected.
func (c *Client) Available() bool { return c != nil && c.cli != nil }

// Raw exposes the underlying SDK client for advanced use, or nil.
func (c *Client) Raw() *client.Client {
	if c == nil {
		return nil
	}
	return c.cli
}

// ContainerSpec describes a container to run.
type ContainerSpec struct {
	Image       string   // e.g. "postgres:16-alpine"; pulled when missing
	Name        string   // optional container name
	Env         []string // KEY=VALUE pairs
	Cmd         []string // optional command override
	ExposedPort string   // container port, e.g. "5432/tcp"; empty = no port binding
	HostPort    int      // host port to bind; 0 = allocate a random free port
	Privileged  bool     // opt-in only for runtimes such as containerized k3s
	Labels      map[string]string
	Healthcheck *container.HealthConfig
}

// RunContainer pulls (when missing), creates and starts a container,
// returning its id.
func (c *Client) RunContainer(ctx context.Context, spec ContainerSpec) (string, error) {
	if !c.Available() {
		return "", ErrUnavailable
	}
	if spec.Image == "" {
		return "", errors.New("dockerx: image is required")
	}
	if _, err := c.cli.ImageInspect(ctx, spec.Image); err != nil {
		rc, perr := c.cli.ImagePull(ctx, spec.Image, client.ImagePullOptions{})
		if perr != nil {
			return "", fmt.Errorf("dockerx: pull %s: %w", spec.Image, perr)
		}
		io.Copy(io.Discard, rc)
		rc.Close()
	}

	cfg, host := containerConfigs(spec)
	if spec.ExposedPort != "" {
		port := network.MustParsePort(spec.ExposedPort)
		hostPort := spec.HostPort
		if hostPort == 0 {
			p, err := c.AllocPort()
			if err != nil {
				return "", err
			}
			hostPort = p
		}
		cfg.ExposedPorts = network.PortSet{port: struct{}{}}
		host.PortBindings = network.PortMap{port: []network.PortBinding{
			{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: fmt.Sprintf("%d", hostPort)},
		}}
	}

	resp, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: cfg, HostConfig: host, Name: spec.Name,
	})
	if err != nil {
		return "", fmt.Errorf("dockerx: create %s: %w", spec.Image, err)
	}
	if _, err := c.cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		_, _ = c.cli.ContainerRemove(ctx, resp.ID, client.ContainerRemoveOptions{Force: true})
		return "", fmt.Errorf("dockerx: start %s: %w", spec.Image, err)
	}
	return resp.ID, nil
}

func containerConfigs(spec ContainerSpec) (*container.Config, *container.HostConfig) {
	cfg := &container.Config{
		Image:       spec.Image,
		Env:         spec.Env,
		Cmd:         spec.Cmd,
		Labels:      spec.Labels,
		Healthcheck: spec.Healthcheck,
	}
	return cfg, &container.HostConfig{Privileged: spec.Privileged}
}

// WaitHealthy waits until Docker reports the container's configured
// healthcheck as healthy. It also detects a process that exits after the
// Docker start call succeeds, returning recent healthcheck/container output
// so callers can log a useful fallback reason.
func (c *Client) WaitHealthy(ctx context.Context, id string) error {
	if !c.Available() {
		return ErrUnavailable
	}
	if id == "" {
		return errors.New("dockerx: container id is required")
	}

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		inspect, err := c.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("dockerx: wait for container %s readiness: %w%s",
					shortID(id), ctx.Err(), c.readinessDiagnostic(id, ""))
			}
			return fmt.Errorf("dockerx: inspect container %s: %w", shortID(id), err)
		}
		state := inspect.Container.State
		if state == nil {
			return fmt.Errorf("dockerx: container %s has no runtime state", shortID(id))
		}
		lastHealthOutput := ""
		if state.Health != nil && len(state.Health.Log) > 0 {
			lastHealthOutput = state.Health.Log[len(state.Health.Log)-1].Output
		}
		if !state.Running {
			return fmt.Errorf("dockerx: container %s exited with code %d%s",
				shortID(id), state.ExitCode, c.readinessDiagnostic(id, lastHealthOutput))
		}
		if state.Health == nil {
			return fmt.Errorf("dockerx: container %s has no healthcheck", shortID(id))
		}
		switch state.Health.Status {
		case "healthy":
			return nil
		case "unhealthy":
			return fmt.Errorf("dockerx: container %s is unhealthy%s",
				shortID(id), c.readinessDiagnostic(id, lastHealthOutput))
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("dockerx: wait for container %s readiness: %w%s",
				shortID(id), ctx.Err(), c.readinessDiagnostic(id, lastHealthOutput))
		case <-ticker.C:
		}
	}
}

func (c *Client) readinessDiagnostic(id, health string) string {
	detail := ""
	if health = strings.TrimSpace(health); health != "" {
		detail = "; last healthcheck: " + diagnosticTail(health)
	}
	return detail + c.containerLogDiagnostic(id)
}

func (c *Client) containerLogDiagnostic(id string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rc, err := c.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Tail:       "50",
	})
	if err != nil {
		return ""
	}
	defer rc.Close()
	var stdout, stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdout, &stderr, rc); err != nil {
		return ""
	}
	logs := strings.TrimSpace(strings.TrimSpace(stdout.String()) + "\n" + strings.TrimSpace(stderr.String()))
	if logs == "" {
		return ""
	}
	return "; recent logs: " + diagnosticTail(logs)
}

func diagnosticTail(value string) string {
	if len(value) > maxDiagnosticBytes {
		return value[len(value)-maxDiagnosticBytes:]
	}
	return value
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// StopRemove stops (5s timeout) then removes the container. Missing
// containers are not an error.
func (c *Client) StopRemove(ctx context.Context, id string) error {
	if !c.Available() {
		return ErrUnavailable
	}
	if id == "" {
		return nil
	}
	timeout := 5
	_, _ = c.cli.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &timeout})
	if _, err := c.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true}); err != nil {
		if errdefs.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("dockerx: remove %s: %w", id, err)
	}
	return nil
}

// AllocPort reserves a free host port and returns it. The port is released
// immediately, so callers should bind a container to it promptly.
func (c *Client) AllocPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("dockerx: alloc port: %w", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
