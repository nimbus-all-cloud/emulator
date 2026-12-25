package marketplace

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type testRunCgroup struct {
	fd       int
	closeErr error
	closed   bool
}

func (c *testRunCgroup) FD() int { return c.fd }
func (c *testRunCgroup) Close() error {
	c.closed = true
	return c.closeErr
}

func injectTestIsolation(runner *Runner) *testRunCgroup {
	resources := &testRunCgroup{fd: -1}
	runner.newCgroup = func(config cgroupConfig, _ string) (runCgroup, ResourceEvidence, error) {
		return resources, resourceEvidence(config), nil
	}
	runner.newEgressRun = func(context.Context, validationEndpoints, *egressPolicy) (*egressRun, error) {
		return &egressRun{environment: proxyEnvironment("http://10.0.2.2:18080"), close: func() error { return nil }, passthrough: true}, nil
	}
	return resources
}

func TestEgressPolicyAllowDenyHostPortAndIP(t *testing.T) {
	policy, evidence, err := buildEgressPolicy(validationEndpoints{Base: "http://127.0.0.1:1704"}, "Example.COM,allowed.test:443", "")
	if err == nil {
		t.Fatal("additional allow entry with a port was accepted")
	}
	policy, evidence, err = buildEgressPolicy(validationEndpoints{Base: "http://127.0.0.1:1704"}, "Example.COM,allowed.test", "https://mirror.example/providers")
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []string{"127.0.0.1:1704", "example.com:443", "allowed.test:443", "mirror.example:443"} {
		found := false
		for _, item := range evidence.Allow {
			found = found || item == allowed
		}
		if !found {
			t.Errorf("allow evidence missing %q: %v", allowed, evidence.Allow)
		}
	}
	if slices.Contains(evidence.Allow, "registry.terraform.io:443") {
		t.Fatal("network mirror retained a public Registry fallback rule")
	}
	_, fileEvidence, err := buildEgressPolicy(validationEndpoints{Base: "http://127.0.0.1:1704"}, "", "file:///mnt/providers")
	if err != nil || slices.Contains(fileEvidence.Allow, "registry.terraform.io:443") {
		t.Fatalf("filesystem mirror added network provider rules: %+v, %v", fileEvidence, err)
	}
	policy.resolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("test resolver must not perform network DNS")
	}}
	if _, err := policy.allowedAddress(context.Background(), "example.com", "80"); err == nil {
		t.Fatal("allowed hostname on a non-policy port was accepted")
	}
	if _, err := policy.allowedAddress(context.Background(), "denied.example", "443"); err == nil {
		t.Fatal("default-deny hostname was accepted")
	}
	if addresses, err := policy.allowedAddress(context.Background(), "127.0.0.1", "1704"); err != nil || len(addresses) == 0 {
		t.Fatalf("derived Nimbus loopback endpoint was rejected: %v", err)
	}
	for _, invalid := range []string{"127.0.0.2", "*.example.com", "example.com.", "example.com:443", "https://example.com", "evil_example.com"} {
		other := &egressPolicy{rules: map[string]egressRule{}}
		if err := other.addRule(invalid, "443"); err == nil {
			t.Errorf("invalid additional allow rule %q accepted", invalid)
		}
	}
}

func TestEgressPolicyRejectsRebindingAndPrivateAddresses(t *testing.T) {
	for _, ip := range []string{"10.0.0.8", "127.0.0.1", "169.254.169.254", "::1", "fe80::1", "fd00::1", "224.0.0.1"} {
		t.Run(ip, func(t *testing.T) {
			resolver := &staticResolver{ips: []net.IPAddr{{IP: net.ParseIP(ip)}}}
			policy := &egressPolicy{rules: map[string]egressRule{"allowed.example:443": {host: "allowed.example", port: "443"}}, resolver: resolver}
			if _, err := policy.allowedAddress(context.Background(), "allowed.example", "443"); err == nil {
				t.Fatalf("private/non-global resolved destination %s accepted", ip)
			}
		})
	}
}

type staticResolver struct{ ips []net.IPAddr }

func (r *staticResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return r.ips, nil
}

func TestEgressProxyAllowsDerivedNimbusAndDeniesOtherDestinations(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/redirect" {
			http.Redirect(writer, request, "http://denied.example/", http.StatusFound)
			return
		}
		_, _ = writer.Write([]byte("allowed"))
	}))
	defer origin.Close()
	policy, _, err := buildEgressPolicy(validationEndpoints{Base: origin.URL}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(http.HandlerFunc(newEgressProxy(policy).serveHTTP))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	response, err := client.Get(origin.URL + "/ok")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if string(body) != "allowed" {
		t.Fatalf("allowed response = %q", body)
	}
	for _, target := range []string{"http://denied.example/", "http://127.0.0.1:1/", origin.URL + "/redirect"} {
		response, err := client.Get(target)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode != http.StatusForbidden {
				t.Fatalf("denied target %s returned %s", target, response.Status)
			}
		}
	}
}

func TestRunnerEnvironmentCannotInheritArbitraryProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://attacker.invalid:8080")
	t.Setenv("https_proxy", "http://attacker.invalid:8080")
	t.Setenv("NO_PROXY", "*")
	environment, err := validationEnvironment(t.TempDir(), validationEndpoints{Base: "http://127.0.0.1:1704"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		if got := environmentValue(environment, key); got != "" {
			t.Fatalf("inherited %s=%q", key, got)
		}
	}
	controlled := mergeEnvironment(environment, proxyEnvironment("http://10.0.2.2:18080"))
	if got := environmentValue(controlled, "HTTPS_PROXY"); got != "http://10.0.2.2:18080" {
		t.Fatalf("controlled HTTPS_PROXY = %q", got)
	}
	for _, key := range []string{"GIT_CONFIG_KEY_0", "GIT_CONFIG_KEY_1"} {
		if got := environmentValue(controlled, key); !strings.HasSuffix(got, ".proxy") {
			t.Fatalf("Git proxy configuration %s = %q", key, got)
		}
	}
}

func TestRunnerFailsClosedWhenEgressIsolationUnavailable(t *testing.T) {
	runner := sandboxTestRunner(t, writeShellFakeEngine(t), nil)
	resources := &testRunCgroup{fd: -1}
	runner.newCgroup = func(config cgroupConfig, _ string) (runCgroup, ResourceEvidence, error) {
		return resources, resourceEvidence(config), nil
	}
	runner.newEgressRun = nil
	report := runner.Validate(context.Background(), sandboxTestDetail(), map[string]any{}, EngineOpenTofu)
	if report.Status != "failed" || report.Egress.Enforced || !resources.closed {
		t.Fatalf("fail-closed report = %+v, resources closed=%v", report, resources.closed)
	}
	last := report.Stages[len(report.Stages)-1]
	if last.Name != "egress isolation" || !strings.Contains(last.Output, "namespace") {
		t.Fatalf("egress capability stage = %+v", last)
	}
}

func TestRunnerEgressGatePrecedesEverySandboxMode(t *testing.T) {
	for _, mode := range []sandboxMode{sandboxOff, sandboxAuto, sandboxRequire} {
		t.Run(string(mode), func(t *testing.T) {
			runner := sandboxTestRunner(t, writeShellFakeEngine(t), &sandboxState{mode: mode})
			runner.newEgressRun = func(context.Context, validationEndpoints, *egressPolicy) (*egressRun, error) {
				return nil, errors.New("test isolation unavailable")
			}
			report := runner.Validate(context.Background(), sandboxTestDetail(), map[string]any{}, EngineOpenTofu)
			last := report.Stages[len(report.Stages)-1]
			if report.Status != "failed" || last.Name != "egress isolation" {
				t.Fatalf("mode %s did not fail at egress gate: %+v", mode, report)
			}
		})
	}
}

func TestCgroupConfigurationValidation(t *testing.T) {
	config, err := cgroupConfigFromValues("1.5", "2Gi", "/sys/fs/cgroup")
	if err != nil || config.memoryBytes != 2<<30 {
		t.Fatalf("valid config = %+v, %v", config, err)
	}
	for _, cpu := range []string{"0", "-1", "NaN", "+Inf", "1.2.3", "1025"} {
		if _, err := cgroupConfigFromValues(cpu, "1Gi", "/sys/fs/cgroup"); err == nil {
			t.Errorf("CPU limit %q accepted", cpu)
		}
	}
	for _, memory := range []string{"0", "-1", "1GB", "1.5Gi", "max", "9223372036854775807Ti"} {
		if _, err := cgroupConfigFromValues("1", memory, "/sys/fs/cgroup"); err == nil {
			t.Errorf("memory limit %q accepted", memory)
		}
	}
	for _, root := range []string{"relative", "/", "/sys/fs/cgroup/../..", "/sys/fs/cgroup/"} {
		if _, err := cgroupConfigFromValues("1", "1Gi", root); err == nil {
			t.Errorf("cgroup root %q accepted", root)
		}
	}
}

func TestCgroupWritesLimitsBeforeExecutionAndCleansUp(t *testing.T) {
	originalWrite := cgroupWriteFile
	cgroupWriteFile = func(path string, data []byte) error {
		if filepath.Base(path) == "cgroup.kill" {
			return nil
		}
		return os.WriteFile(path, data, 0o600)
	}
	t.Cleanup(func() { cgroupWriteFile = originalWrite })
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cgroup.controllers"), []byte("cpu memory io"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cgroup.subtree_control"), []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := cgroupConfigFromValues("0.25", "512Mi", root)
	if err != nil {
		t.Fatal(err)
	}
	resources, evidence, err := initializeRunCgroup(config, "mkt_test")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "nimbus-marketplace", "mkt_test")
	if raw, err := os.ReadFile(filepath.Join(root, "nimbus-marketplace", "cgroup.subtree_control")); err != nil || string(raw) != "+cpu +memory" {
		t.Fatalf("parent controller delegation = %q, %v", raw, err)
	}
	for name, want := range map[string]string{"cpu.max": "25000 100000", "memory.max": "536870912"} {
		raw, err := os.ReadFile(filepath.Join(path, name))
		if err != nil || string(raw) != want {
			t.Fatalf("%s = %q, %v; want %q", name, raw, err, want)
		}
	}
	if !evidence.Enforced || evidence.CPUMax != "25000 100000" || evidence.MemoryMax != "536870912" {
		t.Fatalf("resource evidence = %+v", evidence)
	}
	for _, name := range []string{"cpu.max", "memory.max"} {
		if err := os.Remove(filepath.Join(path, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := resources.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("per-run cgroup remains after cleanup: %v", err)
	}
}

func TestCgroupDelegationAndWriteFailuresFailClosed(t *testing.T) {
	root := t.TempDir()
	config, _ := cgroupConfigFromValues("1", "1Gi", root)
	if _, evidence, err := initializeRunCgroup(config, "mkt_missing"); err == nil || evidence.Enforced {
		t.Fatal("missing delegated controllers accepted")
	}
	if err := os.WriteFile(filepath.Join(root, "cgroup.controllers"), []byte("cpu memory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "cgroup.subtree_control"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, evidence, err := initializeRunCgroup(config, "mkt_no_subtree"); err == nil || evidence.Enforced || !strings.Contains(evidence.Capability, "subtree") {
		t.Fatalf("subtree write failure = %+v, %v", evidence, err)
	}
}

func TestCgroupCleanupFailureChangesPassedResultToFailed(t *testing.T) {
	runner := sandboxTestRunner(t, writeShellFakeEngine(t), nil)
	resources := injectTestIsolation(runner)
	resources.closeErr = errors.New("busy")
	report := runner.Validate(context.Background(), sandboxTestDetail(), map[string]any{}, EngineOpenTofu)
	if report.Status != "failed" || report.Resources.Cleanup != "busy" {
		t.Fatalf("cleanup evidence = %+v", report.Resources)
	}
}

func TestProductionControlsFailClosedOnUnsupportedHost(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("macOS/unsupported-host capability assertion")
	}
	config, _ := cgroupConfigFromValues("", "", t.TempDir())
	_, evidence, err := createRunCgroup(config, "mkt_test")
	if err == nil || evidence.Enforced || !strings.Contains(evidence.Capability, "Linux") {
		t.Fatalf("unsupported cgroup result = %+v, %v", evidence, err)
	}
}
