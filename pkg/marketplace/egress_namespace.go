package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	slirpGateway         = "10.0.2.2"
	nimbusProxyAlias     = "nimbus.marketplace.internal"
	namespaceShellScript = `set -eu
"$4" ip link set lo up
nft -f "$2"
"$4" touch "$3"
while [ ! -f "$1" ]; do sleep 0.05; done
shift 4
exec bwrap --unshare-user --uid 10001 --gid 10001 --cap-drop ALL --die-with-parent --dev-bind / / --chdir "$PWD" -- "$@"
`
)

type namespaceTools struct {
	bwrap   string
	slirp   string
	nft     string
	shell   string
	busybox string
}

type namespaceHelper interface {
	WaitReady(context.Context) error
	Close() error
}

type egressRun struct {
	environment  []string
	close        func() error
	proxyPort    string
	endpointBase string
	tools        namespaceTools
	startHelper  func(context.Context, namespaceTools, int) (namespaceHelper, error)
	sequence     atomic.Uint64
	passthrough  bool
}

func newNetworkIsolatedEgressRun(ctx context.Context, endpoints validationEndpoints, policy *egressPolicy) (*egressRun, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("default-deny network namespaces require Linux")
	}
	tools := namespaceTools{}
	for name, target := range map[string]*string{"bwrap": &tools.bwrap, "slirp4netns": &tools.slirp, "nft": &tools.nft, "sh": &tools.shell, "busybox": &tools.busybox} {
		path, err := exec.LookPath(name)
		if err != nil {
			return nil, fmt.Errorf("required network isolation tool %s is unavailable: %w", name, err)
		}
		*target = path
	}
	if err := probeSandboxBinary(ctx, tools.bwrap); err != nil {
		return nil, fmt.Errorf("required network isolation namespace unavailable: bwrap probe failed: %w", err)
	}
	if err := probeEgressNamespace(ctx, tools); err != nil {
		return nil, fmt.Errorf("required network isolation unavailable: network namespace probe failed: %w", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for run-scoped egress proxy: %w", err)
	}
	proxy := newEgressProxy(policy)
	serveErrors := make(chan error, 1)
	go func() { serveErrors <- proxy.server.Serve(listener) }()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	run := &egressRun{
		environment: proxyEnvironment("http://" + net.JoinHostPort(slirpGateway, port)),
		proxyPort:   port, tools: tools, startHelper: startSlirpNamespace,
	}
	run.close = func() error {
		err := proxy.server.Close()
		serveErr := <-serveErrors
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("close egress proxy: %w", err)
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return fmt.Errorf("serve egress proxy: %w", serveErr)
		}
		return nil
	}
	run.endpointBase = proxiedNimbusEndpoint(endpoints.Base)
	return run, nil
}

func probeEgressNamespace(ctx context.Context, tools namespaceTools) error {
	ctx, cancel := context.WithTimeout(ctx, sandboxProbeTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, tools.bwrap,
		"--unshare-user", "--unshare-net", "--dev-bind", "/", "/", "--",
		tools.shell, "-c",
		`set -eu; "$1" ip link set lo up; "$2" add table inet nimbus_egress_probe`,
		"nimbus-egress-probe", tools.busybox, tools.nft,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func proxiedNimbusEndpoint(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	address, err := netip.ParseAddr(parsed.Hostname())
	if err != nil || !address.IsLoopback() {
		return raw
	}
	parsed.Host = net.JoinHostPort(nimbusProxyAlias, parsed.Port())
	return parsed.String()
}

func (r *egressRun) prepareCommand(workdir, binary string, args, environment []string) (string, []string, []string, *os.File, func(int) error, func() error, error) {
	if r.passthrough {
		return binary, args, environment, nil, func(int) error { return nil }, func() error { return nil }, nil
	}
	if r.startHelper == nil || r.proxyPort == "" {
		return "", nil, nil, nil, nil, nil, errors.New("network namespace runtime is incompletely configured")
	}
	sequence := r.sequence.Add(1)
	ready := filepath.Join(workdir, fmt.Sprintf(".egress-ready-%d", sequence))
	setup := filepath.Join(workdir, fmt.Sprintf(".egress-setup-%d", sequence))
	rules := filepath.Join(workdir, fmt.Sprintf(".egress-rules-%d", sequence))
	ruleset := fmt.Sprintf(`table inet nimbus_marketplace {
  chain output {
    type filter hook output priority filter; policy drop;
    ct state invalid drop
    ct state established,related accept
    oifname "lo" accept
    ip daddr %s tcp dport %s accept
  }
}
`, slirpGateway, r.proxyPort)
	if err := os.WriteFile(rules, []byte(ruleset), 0o600); err != nil {
		return "", nil, nil, nil, nil, nil, fmt.Errorf("write namespace firewall policy: %w", err)
	}
	readInfo, writeInfo, err := os.Pipe()
	if err != nil {
		return "", nil, nil, nil, nil, nil, fmt.Errorf("create Bubblewrap namespace report pipe: %w", err)
	}
	engine := append([]string{binary}, args...)
	wrappedBinary := r.tools.bwrap
	wrappedArgs := []string{}
	if binary == r.tools.bwrap {
		separator := slices.Index(args, "--")
		if separator < 0 || separator+1 >= len(args) {
			_ = readInfo.Close()
			_ = writeInfo.Close()
			return "", nil, nil, nil, nil, nil, errors.New("sandboxed engine command has no executable separator")
		}
		wrappedArgs = append(wrappedArgs, args[:separator]...)
		wrappedArgs = append(wrappedArgs, "--info-fd", "3", "--")
		engine = append([]string{}, args[separator+1:]...)
	} else {
		wrappedArgs = append(wrappedArgs, "--unshare-user", "--unshare-net", "--die-with-parent", "--new-session", "--dev-bind", "/", "/", "--clearenv")
		for _, entry := range environment {
			key, value, ok := strings.Cut(entry, "=")
			if ok && key != "" {
				wrappedArgs = append(wrappedArgs, "--setenv", key, value)
			}
		}
		wrappedArgs = append(wrappedArgs, "--chdir", workdir, "--info-fd", "3", "--")
	}
	wrappedArgs = append(wrappedArgs, r.tools.shell, "-c", namespaceShellScript, "nimbus-network", ready, rules, setup, r.tools.busybox)
	wrappedArgs = append(wrappedArgs, engine...)
	var helper namespaceHelper
	afterStart := func(int) error {
		_ = writeInfo.Close()
		rawInfo, err := io.ReadAll(readInfo)
		_ = readInfo.Close()
		if err != nil {
			return fmt.Errorf("read Bubblewrap namespace child report: %w", err)
		}
		var info struct {
			ChildPID int `json:"child-pid"`
		}
		if err := json.Unmarshal(rawInfo, &info); err != nil || info.ChildPID <= 0 {
			return fmt.Errorf("invalid Bubblewrap namespace child report %q", strings.TrimSpace(string(rawInfo)))
		}
		setupContext, cancelSetup := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancelSetup()
		if err := waitForNamespaceFile(setupContext, setup); err != nil {
			return fmt.Errorf("namespace loopback/firewall setup failed: %w", err)
		}
		helper, err = r.startHelper(context.Background(), r.tools, info.ChildPID)
		if err != nil {
			return fmt.Errorf("start slirp namespace forwarding: %w", err)
		}
		readyContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := helper.WaitReady(readyContext); err != nil {
			return fmt.Errorf("slirp namespace forwarding did not become ready: %w", err)
		}
		if err := os.WriteFile(ready, []byte("ready"), 0o600); err != nil {
			return fmt.Errorf("release namespace engine after firewall setup: %w", err)
		}
		return nil
	}
	cleanup := func() error {
		_ = readInfo.Close()
		_ = writeInfo.Close()
		if helper != nil {
			if err := helper.Close(); err != nil {
				return fmt.Errorf("stop slirp namespace forwarding: %w", err)
			}
		}
		return nil
	}
	return wrappedBinary, wrappedArgs, environment, writeInfo, afterStart, cleanup, nil
}

func waitForNamespaceFile(ctx context.Context, path string) error {
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

type slirpNamespace struct {
	command *exec.Cmd
	ready   *os.File
	output  *synchronizedBuffer
	done    chan error
}

func startSlirpNamespace(_ context.Context, tools namespaceTools, pid int) (namespaceHelper, error) {
	readReady, writeReady, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	output := &synchronizedBuffer{limit: 16 << 10}
	command := exec.Command(tools.slirp, "--configure", "--mtu=65520", "--disable-dns", "--ready-fd=3", strconv.Itoa(pid), "tap0")
	command.Stdout = output
	command.Stderr = output
	command.ExtraFiles = []*os.File{writeReady}
	if err := command.Start(); err != nil {
		_ = readReady.Close()
		_ = writeReady.Close()
		return nil, err
	}
	_ = writeReady.Close()
	helper := &slirpNamespace{command: command, ready: readReady, output: output, done: make(chan error, 1)}
	go func() { helper.done <- command.Wait() }()
	return helper, nil
}

func (s *slirpNamespace) WaitReady(ctx context.Context) error {
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, s.ready)
		done <- err
	}()
	select {
	case err := <-done:
		_ = s.ready.Close()
		return err
	case err := <-s.done:
		_ = s.ready.Close()
		data, _ := s.output.result()
		return fmt.Errorf("slirp exited before readiness: %v: %s", err, strings.TrimSpace(string(data)))
	case <-ctx.Done():
		_ = s.ready.Close()
		data, _ := s.output.result()
		return fmt.Errorf("%w: %s", ctx.Err(), strings.TrimSpace(string(data)))
	}
}

func (s *slirpNamespace) Close() error {
	_ = s.ready.Close()
	if s.command.Process == nil {
		return errors.New("slirp process is unavailable")
	}
	if err := s.command.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	if err := <-s.done; err != nil {
		if _, ok := err.(*exec.ExitError); ok {
			return nil
		}
		return err
	}
	return nil
}
