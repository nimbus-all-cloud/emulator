package marketplace

import (
	"os"
	"strings"
)

type strongRuntimeEvidence struct {
	gVisor        bool
	seccompFilter bool
}

// probeStrongRuntime uses read-only kernel identity and seccomp capability
// probes. Only explicit gVisor/runsc kernel identity selects the strong path;
// containerization or seccomp alone is not treated as a gVisor boundary.
func probeStrongRuntime(readFile func(string) ([]byte, error)) strongRuntimeEvidence {
	version, err := readFile("/proc/version")
	if err != nil {
		return strongRuntimeEvidence{}
	}
	identity := strings.ToLower(string(version))
	if !strings.Contains(identity, "gvisor") && !strings.Contains(identity, "runsc") {
		return strongRuntimeEvidence{}
	}
	evidence := strongRuntimeEvidence{gVisor: true}
	status, err := readFile("/proc/self/status")
	if err != nil {
		return evidence
	}
	for _, line := range strings.Split(string(status), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if ok && key == "Seccomp" {
			evidence.seccompFilter = strings.TrimSpace(value) == "2"
			break
		}
	}
	return evidence
}

func currentStrongRuntime() strongRuntimeEvidence {
	return probeStrongRuntime(os.ReadFile)
}
