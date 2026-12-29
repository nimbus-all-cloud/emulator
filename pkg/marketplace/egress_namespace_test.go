package marketplace

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type fakeNamespaceHelper struct {
	readyErr error
	closeErr error
	closed   bool
}

func (h *fakeNamespaceHelper) WaitReady(context.Context) error { return h.readyErr }
func (h *fakeNamespaceHelper) Close() error {
	h.closed = true
	return h.closeErr
}

func TestNamespaceCommandInstallsDefaultDenyFirewallBeforeEngine(t *testing.T) {
	workdir := t.TempDir()
	helper := &fakeNamespaceHelper{}
	run := &egressRun{
		proxyPort: "18080",
		tools:     namespaceTools{bwrap: "/usr/bin/bwrap", shell: "/bin/sh"},
		startHelper: func(_ context.Context, tools namespaceTools, pid int) (namespaceHelper, error) {
			if pid != 1234 {
				t.Fatalf("helper pid = %d", pid)
			}
			return helper, nil
		},
	}
	binary, args, _, info, afterStart, cleanup, err := run.prepareCommand(workdir, "/usr/bin/bwrap", []string{"--unshare-net", "--", "/usr/local/bin/tofu", "plan"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if binary != "/usr/bin/bwrap" || !slices.Contains(args, "/bin/sh") {
		t.Fatalf("wrapped command = %s %v", binary, args)
	}
	if slices.Contains(args, "NIMBUS_INTERNAL_ENDPOINT") {
		t.Fatal("unregistered environment name introduced")
	}
	rulesPath := ""
	for _, arg := range args {
		if strings.HasPrefix(arg, filepath.Join(workdir, ".egress-rules-")) {
			rulesPath = arg
		}
	}
	raw, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"policy drop", `oifname "lo" accept`, "ip daddr 10.0.2.2 tcp dport 18080 accept"} {
		if !strings.Contains(string(raw), expected) {
			t.Errorf("firewall missing %q:\n%s", expected, raw)
		}
	}
	if !slices.Contains(args, namespaceShellScript) || !strings.Contains(namespaceShellScript, "--cap-drop ALL") {
		t.Fatalf("engine privilege drop missing from wrapper: %v", args)
	}
	signalNamespaceSetup(t, args)
	if _, err := info.Write([]byte(`{"child-pid":1234}`)); err != nil {
		t.Fatal(err)
	}
	if err := afterStart(1234); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(); err != nil || !helper.closed {
		t.Fatalf("cleanup = %v, closed=%v", err, helper.closed)
	}
}

func signalNamespaceSetup(t *testing.T, args []string) {
	t.Helper()
	for _, arg := range args {
		if strings.Contains(filepath.Base(arg), ".egress-setup-") {
			if err := os.WriteFile(arg, []byte("ready"), 0o600); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("namespace setup signal path missing")
}

func TestUnsandboxedCommandStillGetsNetworkNamespace(t *testing.T) {
	run := &egressRun{proxyPort: "18080", tools: namespaceTools{bwrap: "/usr/bin/bwrap", shell: "/bin/sh"}, startHelper: func(context.Context, namespaceTools, int) (namespaceHelper, error) {
		return &fakeNamespaceHelper{}, nil
	}}
	binary, args, _, _, _, _, err := run.prepareCommand(t.TempDir(), "/usr/local/bin/tofu", []string{"init"}, []string{"HOME=/tmp/home"})
	if err != nil {
		t.Fatal(err)
	}
	if binary != "/usr/bin/bwrap" || !slices.Contains(args, "--unshare-net") || !slices.Contains(args, "--dev-bind") {
		t.Fatalf("unsandboxed network wrapper = %s %v", binary, args)
	}
	if !argvHasPair(args, "--setenv", "HOME") {
		t.Fatalf("controlled environment missing: %v", args)
	}
}

func TestNamespaceHelperFailuresFailClosed(t *testing.T) {
	for _, test := range []struct {
		name  string
		ready error
		close error
	}{
		{name: "readiness", ready: errors.New("not ready")},
		{name: "cleanup", close: errors.New("still running")},
	} {
		t.Run(test.name, func(t *testing.T) {
			helper := &fakeNamespaceHelper{readyErr: test.ready, closeErr: test.close}
			run := &egressRun{proxyPort: "18080", tools: namespaceTools{bwrap: "/usr/bin/bwrap", shell: "/bin/sh"}, startHelper: func(context.Context, namespaceTools, int) (namespaceHelper, error) {
				return helper, nil
			}}
			_, args, _, info, afterStart, cleanup, err := run.prepareCommand(t.TempDir(), "/bin/true", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			signalNamespaceSetup(t, args)
			if _, err := info.Write([]byte(`{"child-pid":42}`)); err != nil {
				t.Fatal(err)
			}
			if err := afterStart(42); test.ready != nil && err == nil {
				t.Fatal("readiness failure accepted")
			}
			if err := cleanup(); test.close != nil && err == nil {
				t.Fatal("cleanup failure accepted")
			}
		})
	}
}

func TestDerivedLoopbackNimbusUsesReservedProxyAlias(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("local"))
	}))
	defer origin.Close()
	aliased := proxiedNimbusEndpoint(origin.URL)
	parsed, _ := url.Parse(aliased)
	if parsed.Hostname() != nimbusProxyAlias {
		t.Fatalf("loopback endpoint was not rewritten: %q", aliased)
	}
	policy, _, err := buildEgressPolicy(validationEndpoints{Base: origin.URL}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := policy.allowedAddress(context.Background(), parsed.Hostname(), parsed.Port())
	if err != nil || len(addresses) != 1 || !strings.HasPrefix(addresses[0], "127.0.0.1:") {
		t.Fatalf("alias forwarding = %v, %v", addresses, err)
	}
	if err := policy.addRule(nimbusProxyAlias, "443"); err == nil {
		t.Fatal("operators can override the reserved Nimbus alias")
	}
}

func TestLinuxNamespaceEgressIntegration(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("NOT-RUN: live network namespaces require Linux")
	}
	origin := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("proxy-allowed"))
	}))
	defer origin.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("direct-secret"))
	}))
	defer direct.Close()
	policy, _, err := buildEgressPolicy(validationEndpoints{Base: origin.URL}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := newNetworkIsolatedEgressRun(context.Background(), validationEndpoints{Base: origin.URL}, policy)
	if err != nil {
		t.Skipf("Linux namespace privileges unavailable: %v", err)
	}
	defer func() {
		if err := run.close(); err != nil {
			t.Errorf("proxy cleanup: %v", err)
		}
	}()
	allowedEnvironment := mergeEnvironment(run.environment, []string{"PATH=" + os.Getenv("PATH"), "HOME=/tmp"})
	directEnvironment := mergeEnvironment(allowedEnvironment, []string{"HTTP_PROXY=", "HTTPS_PROXY=", "http_proxy=", "https_proxy=", "NO_PROXY=*", "no_proxy=*"})
	for _, sandboxed := range []bool{false, true} {
		t.Run(map[bool]string{false: "network-only", true: "bubblewrap"}[sandboxed], func(t *testing.T) {
			workdir := t.TempDir()
			busybox, busyboxErr := exec.LookPath("busybox")
			if busyboxErr != nil {
				t.Skip("busybox is not installed")
			}
			execute := func(environment []string, args ...string) ([]byte, error) {
				binary := busybox
				if sandboxed {
					state := &sandboxState{mode: sandboxRequire, binary: run.tools.bwrap, probe: probeSandboxBinary}
					var wrapErr error
					binary, args, wrapErr = state.engineCommand(workdir, environment, binary, args)
					if wrapErr != nil {
						t.Fatal(wrapErr)
					}
				}
				output, _, err := executeCommand(context.Background(), workdir, binary, args, environment, 32<<10, nil, run)
				return output, err
			}
			allowedURL := proxiedNimbusEndpoint(origin.URL)
			output, err := execute(allowedEnvironment, "wget", "-T", "5", "-q", "-O", "-", allowedURL)
			if err != nil {
				if namespacePrivilegesUnavailable(err, output) {
					t.Skipf("NOT-RUN: Linux user/network namespace privileges unavailable: %v: %s", err, output)
				}
				t.Fatalf("allowed proxy request failed: %v: %s", err, output)
			}
			if !strings.Contains(string(output), "proxy-allowed") {
				t.Fatalf("allowed proxy response = %q", output)
			}
			directURL := "http://10.0.2.2:" + strconv.Itoa(direct.Listener.Addr().(*net.TCPAddr).Port) + "/"
			output, err = execute(directEnvironment, "wget", "-T", "2", "-q", "-O", "-", directURL)
			if err == nil || strings.Contains(string(output), "direct-secret") {
				t.Fatalf("direct namespace egress bypassed firewall: err=%v output=%q", err, output)
			}
			tamperCommand := "nft flush ruleset 2>/dev/null || true; " + busybox + " wget -T 2 -q -O - " + directURL
			output, err = execute(directEnvironment, "sh", "-c", tamperCommand)
			if err == nil || strings.Contains(string(output), "direct-secret") {
				t.Fatalf("engine tampered with namespace firewall: err=%v output=%q", err, output)
			}
		})
	}
}

func namespacePrivilegesUnavailable(err error, output []byte) bool {
	text := strings.ToLower(err.Error() + " " + string(output))
	for _, marker := range []string{"operation not permitted", "permission denied", "no permissions to create", "unshare failed"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}
