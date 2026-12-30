package marketplace

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const cgroupPeriod = 100_000

var cgroupWriteFile = writeExistingFile

func writeExistingFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

type ResourceEvidence struct {
	Mode             string `json:"mode"`
	Enforced         bool   `json:"enforced"`
	CPULimit         string `json:"cpu_limit"`
	MemoryLimitBytes int64  `json:"memory_limit_bytes"`
	CPUMax           string `json:"cpu_max,omitempty"`
	MemoryMax        string `json:"memory_max,omitempty"`
	Capability       string `json:"capability,omitempty"`
	Cleanup          string `json:"cleanup,omitempty"`
}

type cgroupConfig struct {
	cores       float64
	cpuLimit    string
	memoryBytes int64
	root        string
}

func cgroupConfigFromValues(cpu, memory, root string) (cgroupConfig, error) {
	if strings.TrimSpace(cpu) == "" {
		cpu = "1"
	}
	if strings.TrimSpace(memory) == "" {
		memory = "1Gi"
	}
	if strings.TrimSpace(root) == "" {
		root = "/sys/fs/cgroup"
	}
	cores, err := strconv.ParseFloat(strings.TrimSpace(cpu), 64)
	if err != nil || math.IsNaN(cores) || math.IsInf(cores, 0) || cores <= 0 || cores > 1024 {
		return cgroupConfig{}, errors.New("NIMBUS_MARKETPLACE_RUN_CPU_LIMIT must be a positive finite core count no greater than 1024")
	}
	memoryBytes, err := parseMemoryLimit(memory)
	if err != nil {
		return cgroupConfig{}, err
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" || strings.Contains(root, "\x00") {
		return cgroupConfig{}, errors.New("NIMBUS_MARKETPLACE_CGROUP_ROOT must be a clean, non-root absolute path")
	}
	return cgroupConfig{cores: cores, cpuLimit: strconv.FormatFloat(cores, 'f', -1, 64), memoryBytes: memoryBytes, root: root}, nil
}

var memoryQuantity = regexp.MustCompile(`^([0-9]+)(B|Ki|Mi|Gi|Ti)?$`)

func parseMemoryLimit(raw string) (int64, error) {
	matches := memoryQuantity.FindStringSubmatch(strings.TrimSpace(raw))
	if matches == nil {
		return 0, errors.New("NIMBUS_MARKETPLACE_RUN_MEMORY_LIMIT must be positive bytes or a binary IEC quantity (Ki, Mi, Gi, Ti)")
	}
	value, err := strconv.ParseUint(matches[1], 10, 63)
	if err != nil || value == 0 {
		return 0, errors.New("NIMBUS_MARKETPLACE_RUN_MEMORY_LIMIT must be positive")
	}
	multipliers := map[string]uint64{"": 1, "B": 1, "Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40}
	multiplier := multipliers[matches[2]]
	if value > math.MaxInt64/multiplier {
		return 0, errors.New("NIMBUS_MARKETPLACE_RUN_MEMORY_LIMIT overflows int64 bytes")
	}
	return int64(value * multiplier), nil
}

type runCgroup interface {
	FD() int
	Close() error
}

type linuxRunCgroup struct {
	path string
	fd   int
}

func (c *linuxRunCgroup) FD() int { return c.fd }

func (c *linuxRunCgroup) Close() error {
	if c.fd >= 0 {
		_ = unix.Close(c.fd)
		c.fd = -1
	}
	if err := cgroupWriteFile(filepath.Join(c.path, "cgroup.kill"), []byte("1")); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("terminate cgroup processes: %w", err)
	}
	if err := unix.Rmdir(c.path); err != nil {
		return fmt.Errorf("remove per-run cgroup: %w", err)
	}
	return nil
}

func createRunCgroup(config cgroupConfig, id string) (runCgroup, ResourceEvidence, error) {
	evidence := resourceEvidence(config)
	if runtime.GOOS != "linux" {
		err := errors.New("cgroup v2 is available only on Linux")
		evidence.Capability = err.Error()
		return nil, evidence, err
	}
	return initializeRunCgroup(config, id)
}

func resourceEvidence(config cgroupConfig) ResourceEvidence {
	quota := uint64(math.Ceil(config.cores * cgroupPeriod))
	return ResourceEvidence{
		Mode: "cgroup-v2", CPULimit: config.cpuLimit, MemoryLimitBytes: config.memoryBytes,
		CPUMax: fmt.Sprintf("%d %d", quota, cgroupPeriod), MemoryMax: strconv.FormatInt(config.memoryBytes, 10),
	}
}

func initializeRunCgroup(config cgroupConfig, id string) (runCgroup, ResourceEvidence, error) {
	evidence := resourceEvidence(config)
	root, err := filepath.EvalSymlinks(config.root)
	if err != nil {
		evidence.Capability = "delegated cgroup root is unavailable: " + err.Error()
		return nil, evidence, errors.New(evidence.Capability)
	}
	root = filepath.Clean(root)
	if !filepath.IsAbs(root) || root == "/" {
		evidence.Capability = "delegated cgroup root resolved to an unsafe path"
		return nil, evidence, errors.New(evidence.Capability)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "cgroup.controllers")); err != nil || !controllerListed(string(raw), "cpu") || !controllerListed(string(raw), "memory") {
		evidence.Capability = "cgroup v2 root does not delegate both cpu and memory controllers"
		return nil, evidence, errors.New(evidence.Capability)
	}
	if err := cgroupWriteFile(filepath.Join(root, "cgroup.subtree_control"), []byte("+cpu +memory")); err != nil {
		evidence.Capability = "enable delegated cpu/memory subtree controllers: " + err.Error()
		return nil, evidence, errors.New(evidence.Capability)
	}
	parent := filepath.Join(root, "nimbus-marketplace")
	if err := os.Mkdir(parent, 0o755); err != nil && !os.IsExist(err) {
		evidence.Capability = "create marketplace cgroup parent: " + err.Error()
		return nil, evidence, errors.New(evidence.Capability)
	}
	if err := cgroupWriteFile(filepath.Join(parent, "cgroup.subtree_control"), []byte("+cpu +memory")); err != nil {
		evidence.Capability = "enable marketplace child cpu/memory controllers: " + err.Error()
		return nil, evidence, errors.New(evidence.Capability)
	}
	path := filepath.Join(parent, id)
	if !withinPath(parent, path) {
		evidence.Capability = "per-run cgroup path escapes delegated root"
		return nil, evidence, errors.New(evidence.Capability)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		evidence.Capability = "create unique per-run cgroup: " + err.Error()
		return nil, evidence, errors.New(evidence.Capability)
	}
	cleanupOnError := func() { _ = unix.Rmdir(path) }
	for name, value := range map[string]string{"cpu.max": evidence.CPUMax, "memory.max": evidence.MemoryMax} {
		if err := cgroupWriteFile(filepath.Join(path, name), []byte(value)); err != nil {
			cleanupOnError()
			evidence.Capability = fmt.Sprintf("write %s before engine execution: %v", name, err)
			return nil, evidence, errors.New(evidence.Capability)
		}
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		cleanupOnError()
		evidence.Capability = "open per-run cgroup for atomic process placement: " + err.Error()
		return nil, evidence, errors.New(evidence.Capability)
	}
	evidence.Enforced = true
	return &linuxRunCgroup{path: path, fd: fd}, evidence, nil
}

func controllerListed(raw, wanted string) bool {
	for _, controller := range strings.Fields(raw) {
		if controller == wanted {
			return true
		}
	}
	return false
}

func configuredRunCgroup(runner *Runner, id string) (runCgroup, ResourceEvidence, error) {
	config, err := cgroupConfigFromValues(os.Getenv("NIMBUS_MARKETPLACE_RUN_CPU_LIMIT"), os.Getenv("NIMBUS_MARKETPLACE_RUN_MEMORY_LIMIT"), os.Getenv("NIMBUS_MARKETPLACE_CGROUP_ROOT"))
	if err != nil {
		return nil, ResourceEvidence{Mode: "cgroup-v2"}, err
	}
	factory := runner.newCgroup
	if factory == nil {
		factory = createRunCgroup
	}
	return factory(config, id)
}
