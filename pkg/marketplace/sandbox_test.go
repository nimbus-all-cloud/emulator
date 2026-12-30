package marketplace

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewSandboxStateParsesMode(t *testing.T) {
	lookPath := func(string) (string, error) { return "/usr/bin/bwrap", nil }
	cases := []struct {
		name     string
		value    string
		wantMode sandboxMode
		wantBin  bool
		wantWarn bool
	}{
		{name: "unset defaults to auto", value: "", wantMode: sandboxAuto, wantBin: true},
		{name: "explicit auto", value: "AUTO", wantMode: sandboxAuto, wantBin: true},
		{name: "require", value: "require", wantMode: sandboxRequire, wantBin: true},
		{name: "off never resolves bwrap", value: "off", wantMode: sandboxOff, wantBin: false},
		{name: "invalid falls back to auto with warning", value: "sometimes", wantMode: sandboxAuto, wantBin: true, wantWarn: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NIMBUS_MARKETPLACE_SANDBOX", tc.value)
			warnings := 0
			warn := func(string, ...any) { warnings++ }
			state := newSandboxState(warn, lookPath)
			if state.mode != tc.wantMode {
				t.Fatalf("mode = %q, want %q", state.mode, tc.wantMode)
			}
			if (state.binary != "") != tc.wantBin {
				t.Fatalf("binary = %q, wantBin %v", state.binary, tc.wantBin)
			}
			if tc.wantWarn && warnings == 0 {
				t.Fatal("expected a warning for the unrecognized mode")
			}
		})
	}
}

func TestSandboxUsableReportsMissingBinary(t *testing.T) {
	state := &sandboxState{mode: sandboxAuto}
	if err := state.usable(); err == nil || !strings.Contains(err.Error(), "bwrap") {
		t.Fatalf("usable() = %v", err)
	}
	// The probe outcome is cached.
	state.binary = "/nonexistent/bwrap"
	if err := state.usable(); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("cached usable() = %v", err)
	}
}

func argvHasPair(argv []string, key, value string) bool {
	for index := 0; index+1 < len(argv); index++ {
		if argv[index] == key && argv[index+1] == value {
			return true
		}
	}
	return false
}

func argvHasBindTarget(argv []string, target string) bool {
	for index := 0; index+2 < len(argv); index++ {
		if argv[index] == "--ro-bind" && argv[index+2] == target {
			return true
		}
	}
	return false
}

func TestSandboxEngineCommandArgv(t *testing.T) {
	workdir := t.TempDir()
	engine := filepath.Join(t.TempDir(), "fake-engine")
	if err := os.WriteFile(engine, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(t.TempDir(), "plugin-cache")
	environment := []string{
		"HOME=" + filepath.Join(workdir, "home"),
		"PATH=/usr/local/bin:/usr/bin",
		"TF_PLUGIN_CACHE_DIR=" + cache,
	}
	state := &sandboxState{mode: sandboxAuto, binary: "/usr/bin/bwrap"}
	binary, argv, err := state.engineCommand(workdir, environment, engine, []string{"init", "-input=false"})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(engine)
	if err != nil {
		t.Fatal(err)
	}
	if binary != "/usr/bin/bwrap" {
		t.Fatalf("binary = %q", binary)
	}
	for _, flag := range []string{"--unshare-user", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--die-with-parent", "--clearenv"} {
		if !slices.Contains(argv, flag) {
			t.Fatalf("argv missing %s: %v", flag, argv)
		}
	}
	for _, pair := range [][2]string{
		{"--bind", workdir},
		{"--bind", cache},
		{"--ro-bind", resolved},
		{"--setenv", "PATH"},
		{"--chdir", workdir},
	} {
		if !argvHasPair(argv, pair[0], pair[1]) {
			t.Fatalf("argv missing %s %s: %v", pair[0], pair[1], argv)
		}
	}
	separator := slices.Index(argv, "--")
	if separator < 0 || slices.Compare(argv[separator:], []string{"--", resolved, "init", "-input=false"}) != 0 {
		t.Fatalf("argv tail = %v", argv[max(0, separator):])
	}
	for _, tool := range []string{"git", "ssh"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		if !argvHasBindTarget(argv, path) {
			t.Fatalf("argv does not expose %s for Terraform module downloads: %v", tool, argv)
		}
	}
	if !argvHasBindTarget(argv, "/bin/sh") {
		t.Fatalf("argv does not expose /bin/sh for git-submodule: %v", argv)
	}
	if slices.Contains(argv, "/app") || slices.Contains(argv, "/var/run/docker.sock") {
		t.Fatalf("sandbox exposes server data or the Docker socket: %v", argv)
	}
}

func TestSandboxGitToolchainIsAvailableToModules(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("bubblewrap requires Linux")
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bubblewrap not installed")
	}
	if err := probeSandboxBinary(context.Background(), bwrap); err != nil {
		t.Skipf("unprivileged user namespaces unavailable: %v", err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	workdir := t.TempDir()
	home := filepath.Join(workdir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(workdir, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(git, "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, output)
	}
	state := &sandboxState{mode: sandboxAuto, binary: bwrap, probe: probeSandboxBinary}
	environment := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_TERMINAL_PROMPT=0"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(args ...string) []byte {
		t.Helper()
		binary, argv, err := state.engineCommand(workdir, environment, git, args)
		if err != nil {
			t.Fatal(err)
		}
		output, err := exec.CommandContext(ctx, binary, argv...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v inside the marketplace sandbox failed: %v\n%s", args, err, output)
		}
		return output
	}
	if output := run("--version"); !strings.Contains(string(output), "git version") {
		t.Fatalf("unexpected sandboxed git output: %q", output)
	}
	if output := run("-C", repo, "submodule", "update", "--init", "--recursive"); strings.TrimSpace(string(output)) != "" {
		t.Fatalf("unexpected sandboxed git-submodule output: %q", output)
	}
}

func TestSandboxEngineCommandSkipsCacheBindInsideWorkdir(t *testing.T) {
	workdir := t.TempDir()
	engine := filepath.Join(t.TempDir(), "fake-engine")
	if err := os.WriteFile(engine, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	environment := []string{"TF_PLUGIN_CACHE_DIR=" + filepath.Join(workdir, "plugin-cache")}
	state := &sandboxState{mode: sandboxAuto, binary: "/usr/bin/bwrap"}
	_, argv, err := state.engineCommand(workdir, environment, engine, nil)
	if err != nil {
		t.Fatal(err)
	}
	if argvHasPair(argv, "--bind", filepath.Join(workdir, "plugin-cache")) {
		t.Fatalf("cache inside the workspace must not be bound twice: %v", argv)
	}
}

func TestValidationEnvironmentUsesDisposablePluginCacheByDefault(t *testing.T) {
	t.Setenv("TF_PLUGIN_CACHE_DIR", "")
	workdir := t.TempDir()
	environment, err := validationEnvironment(workdir, validationEndpoints{Base: "http://127.0.0.1:1704"})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(workdir, "plugin-cache")
	if got := environmentValue(environment, "TF_PLUGIN_CACHE_DIR"); got != want {
		t.Fatalf("TF_PLUGIN_CACHE_DIR = %q, want %q", got, want)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("disposable plugin cache was not created: %v", err)
	}
}

func TestValidationEnvironmentHonorsConfiguredPluginCache(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "persistent-cache")
	t.Setenv("TF_PLUGIN_CACHE_DIR", cache)
	workdir := t.TempDir()
	environment, err := validationEnvironment(workdir, validationEndpoints{Base: "http://127.0.0.1:1704"})
	if err != nil {
		t.Fatal(err)
	}
	if got := environmentValue(environment, "TF_PLUGIN_CACHE_DIR"); got != cache {
		t.Fatalf("TF_PLUGIN_CACHE_DIR = %q, want %q", got, cache)
	}
	if info, err := os.Stat(cache); err != nil || !info.IsDir() {
		t.Fatalf("configured plugin cache was not created: %v", err)
	}
}

func sandboxTestRunner(t *testing.T, binary string, sandbox *sandboxState) *Runner {
	t.Helper()
	runner := &Runner{
		logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		timeout:       defaultValidationTimeout,
		lookPath:      func(string) (string, error) { return binary, nil },
		probeEngine:   func(context.Context, string) (string, string, error) { return EngineOpenTofu, "1.12.6", nil },
		defaultEngine: EngineOpenTofu,
		runGate:       make(chan struct{}, 1),
		sandbox:       sandbox,
	}
	injectTestIsolation(runner)
	return runner
}

func sandboxTestDetail() ModuleDetail {
	return ModuleDetail{
		ModuleSummary: ModuleSummary{Address: "aws-ia/test/aws", Namespace: "aws-ia", Name: "test", System: "aws", Version: "1.0.0", Official: true, Verified: true},
		Resources:     []ModuleResource{{Name: "assets", Type: "aws_s3_bucket"}},
	}
}

func writeShellFakeEngine(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "fake-tofu")
	script := `#!/bin/sh
if [ "$1" = "version" ]; then
  printf 'OpenTofu v1.12.6\n'
elif [ "$1" = "show" ]; then
  printf '%s' '{"planned_values":{"root_module":{"child_modules":[{"resources":[{"address":"module.subject.aws_s3_bucket.assets","mode":"managed","type":"aws_s3_bucket","name":"assets","values":{"bucket":"demo"}}]}]}},"resource_changes":[{"mode":"managed","change":{"actions":["create"]}}]}'
elif [ "$1" = "init" ]; then
  mkdir -p "$TF_DATA_DIR/modules/subject"
  printf 'resource "aws_s3_bucket" "assets" {}\n' > "$TF_DATA_DIR/modules/subject/main.tf"
  printf '{"Modules":[{"Key":"subject","Dir":"%s/modules/subject"}]}' "$TF_DATA_DIR" > "$TF_DATA_DIR/modules/modules.json"
  printf 'safe stage output'
else
  printf 'safe stage output'
fi
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

func TestSandboxRequireFailsClosedWithoutBubblewrap(t *testing.T) {
	runner := sandboxTestRunner(t, writeShellFakeEngine(t), &sandboxState{mode: sandboxRequire})
	report := runner.Validate(context.Background(), sandboxTestDetail(), map[string]any{}, EngineOpenTofu)
	if report.Status != "failed" || report.Sandbox != "none" {
		t.Fatalf("report = %+v", report)
	}
	last := report.Stages[len(report.Stages)-1]
	if last.Name != "sandbox" || last.Status != "failed" || !strings.Contains(last.Output, "NIMBUS_MARKETPLACE_SANDBOX=require") {
		t.Fatalf("sandbox stage = %+v", last)
	}
}

func TestSandboxAutoFallsBackWithWarning(t *testing.T) {
	runner := sandboxTestRunner(t, writeShellFakeEngine(t), &sandboxState{mode: sandboxAuto})
	report := runner.Validate(context.Background(), sandboxTestDetail(), map[string]any{}, EngineOpenTofu)
	if report.Status != "passed" || report.Sandbox != "none" {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(strings.Join(report.Warnings, " "), "sandbox") {
		t.Fatalf("fallback warning missing: %+v", report.Warnings)
	}
}

func TestStrongRuntimeProbeRequiresGVisorIdentity(t *testing.T) {
	for _, tc := range []struct {
		name        string
		version     string
		status      string
		wantGVisor  bool
		wantSeccomp bool
		versionErr  error
		statusErr   error
	}{
		{name: "gVisor with seccomp", version: "Linux version 4.4.0 gVisor", status: "Name:\ttofu\nSeccomp:\t2\n", wantGVisor: true, wantSeccomp: true},
		{name: "runsc identity", version: "Linux version 4.4.0 runsc", status: "Seccomp:\t2\n", wantGVisor: true, wantSeccomp: true},
		{name: "ordinary container is insufficient", version: "Linux version 6.8.0", status: "Seccomp:\t2\n", wantSeccomp: false},
		{name: "gVisor without filter evidence", version: "Linux gVisor", status: "Seccomp:\t0\n", wantGVisor: true},
		{name: "identity read failure", versionErr: os.ErrPermission},
		{name: "status read failure", version: "Linux gVisor", statusErr: os.ErrPermission, wantGVisor: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := probeStrongRuntime(func(path string) ([]byte, error) {
				switch path {
				case "/proc/version":
					return []byte(tc.version), tc.versionErr
				case "/proc/self/status":
					return []byte(tc.status), tc.statusErr
				default:
					t.Fatalf("unexpected probe path %q", path)
					return nil, nil
				}
			})
			if evidence.gVisor != tc.wantGVisor || evidence.seccompFilter != tc.wantSeccomp {
				t.Fatalf("evidence = %+v, want gVisor=%v seccomp=%v", evidence, tc.wantGVisor, tc.wantSeccomp)
			}
		})
	}
}

func TestSandboxAutoUsesVerifiedGVisorWithoutBubblewrapWarning(t *testing.T) {
	for _, mode := range []sandboxMode{sandboxAuto, sandboxRequire} {
		t.Run(string(mode), func(t *testing.T) {
			sandbox := &sandboxState{mode: mode, strongRuntime: func() strongRuntimeEvidence {
				return strongRuntimeEvidence{gVisor: true, seccompFilter: true}
			}}
			runner := sandboxTestRunner(t, writeShellFakeEngine(t), sandbox)
			report := runner.Validate(context.Background(), sandboxTestDetail(), map[string]any{}, EngineOpenTofu)
			if report.Status != "passed" || report.Sandbox != "gvisor" {
				t.Fatalf("report = %+v", report)
			}
			if strings.Contains(strings.Join(report.Warnings, " "), "bubblewrap filesystem sandbox is unavailable") {
				t.Fatalf("verified gVisor emitted a Bubblewrap fallback warning: %+v", report.Warnings)
			}
			logs := fmt.Sprint(report.Logs)
			for _, evidence := range []string{"gVisor kernel boundary", "disposable workspace", "filter mode 2"} {
				if !strings.Contains(logs, evidence) {
					t.Fatalf("validation evidence missing %q: %s", evidence, logs)
				}
			}
		})
	}
}

func TestSandboxGVisorWithoutSeccompEvidenceIsExplicit(t *testing.T) {
	sandbox := &sandboxState{mode: sandboxAuto, strongRuntime: func() strongRuntimeEvidence {
		return strongRuntimeEvidence{gVisor: true}
	}}
	runner := sandboxTestRunner(t, writeShellFakeEngine(t), sandbox)
	report := runner.Validate(context.Background(), sandboxTestDetail(), map[string]any{}, EngineOpenTofu)
	warnings := strings.Join(report.Warnings, " ")
	if report.Status != "passed" || report.Sandbox != "gvisor" || !strings.Contains(warnings, "RuntimeDefault") || strings.Contains(warnings, "bubblewrap filesystem sandbox is unavailable") {
		t.Fatalf("report = %+v", report)
	}
}

// sandboxFakeEngineSource is a static (CGO off) fake engine so it can run
// inside the bubblewrap sandbox without depending on a shell interpreter.
const sandboxFakeEngineSource = `package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	switch os.Args[1] {
	case "version":
		fmt.Println("OpenTofu v1.12.6")
	case "init":
		dataDir := os.Getenv("TF_DATA_DIR")
		if err := os.MkdirAll(dataDir+"/modules/subject", 0o755); err != nil {
			fmt.Println("init mkdir:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(dataDir+"/modules/subject/main.tf", []byte("resource \"aws_s3_bucket\" \"assets\" {}\n"), 0o644); err != nil {
			fmt.Println("init write:", err)
			os.Exit(1)
		}
		modules := fmt.Sprintf("{\"Modules\":[{\"Key\":\"subject\",\"Dir\":\"%s/modules/subject\"}]}", dataDir)
		if err := os.WriteFile(dataDir+"/modules/modules.json", []byte(modules), 0o644); err != nil {
			fmt.Println("init modules.json:", err)
			os.Exit(1)
		}
		entries, _ := os.ReadDir("..")
		for _, entry := range entries {
			if strings.Contains(entry.Name(), "nimbus-sandbox-sentinel") {
				fmt.Println("SANDBOX_LEAK_TMP")
			}
		}
		if _, err := os.ReadFile("/app/data/nimbus.db"); err == nil {
			fmt.Println("SANDBOX_LEAK_DB")
		}
		fmt.Println("init complete")
	case "show":
		fmt.Print("{\"planned_values\":{\"root_module\":{\"child_modules\":[{\"resources\":[{\"address\":\"module.subject.aws_s3_bucket.assets\",\"mode\":\"managed\",\"type\":\"aws_s3_bucket\",\"name\":\"assets\",\"values\":{\"bucket\":\"demo\"}}]}]}},\"resource_changes\":[{\"mode\":\"managed\",\"change\":{\"actions\":[\"create\"]}}]}")
	default:
		fmt.Println("stage complete")
	}
}
`

func buildSandboxFakeEngine(t *testing.T) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain unavailable")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte(sandboxFakeEngineSource), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "fake-tofu")
	command := exec.Command(goBin, "build", "-o", binary, "main.go")
	command.Dir = dir
	command.Env = append(os.Environ(), "CGO_ENABLED=0", "GOCACHE="+t.TempDir())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build fake engine: %v\n%s", err, output)
	}
	return binary
}

func TestSandboxIsolatesModuleCodeFromTheHostFilesystem(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("bubblewrap requires Linux")
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bubblewrap not installed")
	}
	if err := probeSandboxBinary(context.Background(), bwrap); err != nil {
		t.Skipf("unprivileged user namespaces unavailable: %v", err)
	}
	sentinel, err := os.MkdirTemp("", "nimbus-sandbox-sentinel-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sentinel)

	binary := buildSandboxFakeEngine(t)
	detail := sandboxTestDetail()

	// Control: without the sandbox the same fake engine sees the sentinel.
	control := sandboxTestRunner(t, binary, nil)
	controlReport := control.Validate(context.Background(), detail, map[string]any{}, EngineOpenTofu)
	controlInit := controlReport.Stages[2].Output
	if controlReport.Status != "passed" || !strings.Contains(controlInit, "SANDBOX_LEAK_TMP") {
		t.Skipf("control run did not observe the sentinel (status=%s init=%q); host /tmp layout unsuitable", controlReport.Status, controlInit)
	}

	sandbox := &sandboxState{mode: sandboxAuto, binary: bwrap, probe: probeSandboxBinary}
	runner := sandboxTestRunner(t, binary, sandbox)
	report := runner.Validate(context.Background(), detail, map[string]any{}, EngineOpenTofu)
	if report.Status != "passed" {
		t.Fatalf("sandboxed report = %+v", report)
	}
	if report.Sandbox != "bubblewrap" {
		t.Fatalf("sandbox evidence = %q", report.Sandbox)
	}
	initOutput := report.Stages[2].Output
	if strings.Contains(initOutput, "SANDBOX_LEAK_TMP") || strings.Contains(initOutput, "SANDBOX_LEAK_DB") {
		t.Fatalf("sandboxed engine escaped to host paths: %q", initOutput)
	}
	if !strings.Contains(initOutput, "init complete") {
		t.Fatalf("sandboxed init output = %q", initOutput)
	}
}

func TestSandboxFilesystemProviderMirrorIsReadOnly(t *testing.T) {
	workdir := t.TempDir()
	mirror := t.TempDir()
	engine := filepath.Join(t.TempDir(), "fake-engine")
	if err := os.WriteFile(engine, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	state := &sandboxState{mode: sandboxAuto, binary: "/usr/bin/bwrap"}
	environment := []string{"NIMBUS_MARKETPLACE_PROVIDER_MIRROR=file://" + mirror}
	_, argv, err := state.engineCommand(workdir, environment, engine, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !argvHasBindTarget(argv, mirror) || !argvHasPair(argv, "--ro-bind", mirror) {
		t.Fatalf("filesystem mirror is not bound read-only: %v", argv)
	}
}
