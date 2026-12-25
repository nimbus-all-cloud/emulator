package marketplace

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// sandboxMode controls whether module-driven engine commands (init, validate,
// plan, show) run inside a bubblewrap namespace sandbox or, when Bubblewrap is
// unavailable, rely on a verified gVisor kernel boundary and disposable
// workspace. NIMBUS_MARKETPLACE_SANDBOX selects "auto" (default), "require"
// to require either supported isolation path, or legacy "off". Mandatory
// egress and cgroup controls are independent of this setting.
type sandboxMode string

const (
	sandboxAuto    sandboxMode = "auto"
	sandboxRequire sandboxMode = "require"
	sandboxOff     sandboxMode = "off"
)

const sandboxProbeTimeout = 3 * time.Second

// sandboxState caches the once-per-process availability probe. The engine
// binaries Nimbus runs are static, so the sandbox bind list covers the engine
// binary, the Git/SSH toolchain required by Terraform modules that reference
// git sources, TLS/DNS system files, the disposable workspace, and the plugin
// cache — notably not /app, any data volume, or the Docker socket.
type sandboxState struct {
	mode          sandboxMode
	binary        string
	probe         func(ctx context.Context, binary string) error
	strongRuntime func() strongRuntimeEvidence
	lookPath      func(string) (string, error)
	stat          func(string) (os.FileInfo, error)
	once          sync.Once
	probeErr      error
}

func newSandboxState(warn func(string, ...any), lookPath func(string) (string, error)) *sandboxState {
	mode := sandboxAuto
	switch raw := strings.ToLower(strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_SANDBOX"))); raw {
	case "", string(sandboxAuto):
	case string(sandboxRequire):
		mode = sandboxRequire
	case string(sandboxOff):
		mode = sandboxOff
	default:
		warn("unrecognized NIMBUS_MARKETPLACE_SANDBOX; falling back to auto", "value", raw)
	}
	state := &sandboxState{mode: mode, probe: probeSandboxBinary, strongRuntime: currentStrongRuntime, lookPath: lookPath, stat: os.Stat}
	if mode != sandboxOff {
		if path, err := lookPath("bwrap"); err == nil {
			state.binary = path
		}
	}
	return state
}

// probeSandboxBinary verifies that this kernel and container runtime allow an
// unprivileged process to create user and mount namespaces.
func probeSandboxBinary(ctx context.Context, binary string) error {
	ctx, cancel := context.WithTimeout(ctx, sandboxProbeTimeout)
	defer cancel()
	return exec.CommandContext(ctx, binary,
		"--unshare-user", "--unshare-pid", "--ro-bind", "/", "/", "/bin/true").Run()
}

// usable probes the sandbox once per process and caches the outcome.
func (s *sandboxState) usable() error {
	s.once.Do(func() {
		if s.binary == "" {
			s.probeErr = errors.New("bubblewrap (bwrap) is not installed")
			return
		}
		s.probeErr = s.probe(context.Background(), s.binary)
	})
	return s.probeErr
}

func (s *sandboxState) runtimeEvidence() strongRuntimeEvidence {
	if s.strongRuntime == nil {
		return strongRuntimeEvidence{}
	}
	return s.strongRuntime()
}

func (s *sandboxState) lookup(name string) (string, error) {
	if s.lookPath != nil {
		return s.lookPath(name)
	}
	return exec.LookPath(name)
}

func (s *sandboxState) statPath(path string) (os.FileInfo, error) {
	if s.stat != nil {
		return s.stat(path)
	}
	return os.Stat(path)
}

type sandboxBind struct {
	source string
	target string
}

// toolBinds returns read-only binds for the Git toolchain Terraform uses when a
// module source references git. Git and SSH are dynamically linked, so the
// library directories plus Git's helper and template trees are included.
// git-submodule is a POSIX shell script, so a shell and the few utilities it
// invokes are exposed as well. The bind list still exposes no /app, data
// volume, or Docker socket.
func (s *sandboxState) toolBinds() []sandboxBind {
	binds := make([]sandboxBind, 0, 16)
	seen := make(map[string]struct{})
	add := func(path string, wantDir bool) {
		if path == "" {
			return
		}
		if _, ok := seen[path]; ok {
			return
		}
		info, err := s.statPath(path)
		if err != nil || info.IsDir() != wantDir {
			return
		}
		source := path
		if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != path {
			if info, err := s.statPath(resolved); err == nil && info.IsDir() == wantDir {
				source = resolved
			}
		}
		seen[path] = struct{}{}
		binds = append(binds, sandboxBind{source: source, target: path})
	}
	// Dynamic loader and libraries shared by git, its remote helpers, and ssh.
	for _, dir := range []string{"/lib", "/lib64", "/usr/lib", "/usr/lib64"} {
		add(dir, true)
	}
	// Git's exec-path and template trees. Alpine uses /usr/libexec/git-core,
	// Debian/Ubuntu use /usr/lib/git-core; absent paths are skipped.
	for _, dir := range []string{"/usr/libexec/git-core", "/usr/lib/git-core", "/usr/share/git-core"} {
		add(dir, true)
	}
	// SSH client configuration and DH moduli for git+ssh module sources.
	add("/etc/ssh/ssh_config", false)
	add("/etc/ssh/moduli", false)
	add("/etc/ssh/ssh_config.d", true)
	// ssh may resolve the invoking user; neither file contains credentials.
	add("/etc/passwd", false)
	add("/etc/group", false)
	// git-submodule runs as a shell script and invokes basename/sed/uname while
	// setting up; bind only the resolved executables rather than all of /bin.
	for _, name := range []string{"git", "ssh", "ssh-keygen", "sh", "basename", "sed", "uname", "nft", "sleep", "busybox", "bwrap"} {
		path, err := s.lookup(name)
		if err != nil {
			continue
		}
		add(path, false)
	}
	// git-submodule starts with #!/bin/sh. On Debian/Ubuntu LookPath("sh")
	// resolves to /usr/bin/sh, so bind the shebang path explicitly.
	add("/bin/sh", false)
	return binds
}

// engineCommand returns the binary and argument vector for one module-driven
// engine command wrapped in the bubblewrap sandbox. Every bind uses an
// identical host path so the environment assembled for direct execution
// (HOME, TMPDIR, TF_DATA_DIR, TF_PLUGIN_CACHE_DIR) stays valid inside.
func (s *sandboxState) engineCommand(workdir string, environment []string, binary string, args []string) (string, []string, error) {
	resolved, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return "", nil, fmt.Errorf("resolve engine binary: %w", err)
	}
	argv := []string{
		"--unshare-user", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup", "--unshare-net",
		"--die-with-parent", "--new-session",
	}
	for _, path := range []string{"/etc/ssl", "/etc/ca-certificates", "/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf"} {
		if _, err := os.Stat(path); err == nil {
			argv = append(argv, "--ro-bind", path, path)
		}
	}
	for _, bind := range s.toolBinds() {
		argv = append(argv, "--ro-bind", bind.source, bind.target)
	}
	argv = append(argv,
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--dev", "/dev",
		"--ro-bind", resolved, resolved,
		"--bind", workdir, workdir,
	)
	if cache := environmentValue(environment, "TF_PLUGIN_CACHE_DIR"); cache != "" && !withinPath(workdir, cache) {
		argv = append(argv, "--bind", cache, cache)
	}
	if mirror := environmentValue(environment, "NIMBUS_MARKETPLACE_PROVIDER_MIRROR"); strings.HasPrefix(mirror, "file://") {
		if parsed, err := url.Parse(mirror); err == nil && parsed.Scheme == "file" && filepath.IsAbs(parsed.Path) && !withinPath(workdir, parsed.Path) {
			argv = append(argv, "--ro-bind", parsed.Path, parsed.Path)
		}
	}
	argv = append(argv, "--clearenv")
	for _, entry := range environment {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		argv = append(argv, "--setenv", key, value)
	}
	argv = append(argv, "--chdir", workdir, "--", resolved)
	return s.binary, append(argv, args...), nil
}

func environmentValue(environment []string, key string) string {
	prefix := key + "="
	for _, entry := range environment {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix)
		}
	}
	return ""
}

func withinPath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
