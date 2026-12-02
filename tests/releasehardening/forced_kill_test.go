//go:build unix

package releasehardening

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const totalRuns = 32
const killedRuns = 8

type workMeta struct {
	PID int `json:"pid"`
}

type processRun struct {
	cmd      *exec.Cmd
	mustKill bool
	childPID int
}

// TestThirtyTwoWayForcedKillAndReap is intentionally opt-in because it starts
// 32 real nimbus test processes. It combines successful parallel lifecycle,
// SIGKILL leakage, orphan-child cleanup, and the public reaper in one gate.
func TestThirtyTwoWayForcedKillAndReap(t *testing.T) {
	if os.Getenv("NIMBUS_RELEASE_HARDENING") != "1" {
		t.Skip("set NIMBUS_RELEASE_HARDENING=1 for the 32-way forced-kill release gate")
	}
	cliRoot, err := filepath.Abs("../../../cli")
	if err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	binary := filepath.Join(temp, "nimbus")
	build := exec.Command("go", "build", "-o", binary, "./cmd/nimbus")
	build.Dir = cliRoot
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		t.Fatalf("build nimbus: %v", err)
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()

	startMarker := filepath.Join(temp, "nimbus-release-start")
	runs := make([]processRun, 0, totalRuns)
	defer func() { terminateRuns(runs, startMarker, temp) }()
	for index := 0; index < totalRuns; index++ {
		mustKill := index < killedRuns
		script := `test -n "$NIMBUS_ENDPOINT" && test -n "$NIMBUS_STATE_DIR"; echo $$ > "$NIMBUS_STATE_DIR/child.pid"; while test ! -f "$TMPDIR/nimbus-release-start"; do sleep 0.05; done; if test "${NIMBUS_HARDENING_HOLD:-0}" = 1; then while :; do sleep 1; done; fi`
		cmd := exec.Command(binary, "test", "--timeout", "45s", "--", "sh", "-c", script)
		cmd.Dir = cliRoot
		hold := "0"
		if mustKill {
			hold = "1"
		}
		cmd.Env = append(os.Environ(), "TMPDIR="+temp, "NIMBUS_AUTH=0", "NIMBUS_HARDENING_HOLD="+hold)
		// Use a real descriptor. io.Discard makes os/exec create copy pipes;
		// an orphan inherits those pipes and can make Cmd.Wait block forever.
		cmd.Stdout, cmd.Stderr = devNull, devNull
		if err := cmd.Start(); err != nil {
			t.Fatalf("start run %d: %v", index, err)
		}
		runs = append(runs, processRun{cmd: cmd, mustKill: mustKill})
	}

	deadline := time.Now().Add(30 * time.Second)
	for countReadyWorkdirs(t, temp) < totalRuns && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if count := countReadyWorkdirs(t, temp); count < totalRuns {
		t.Fatalf("only %d/%d concurrent child processes became ready", count, totalRuns)
	}
	children, err := readyChildPIDs(temp)
	if err != nil || len(children) != totalRuns {
		t.Fatalf("resolve ready child processes: children=%d err=%v", len(children), err)
	}
	for index := range runs {
		parentPID := runs[index].cmd.Process.Pid
		childPID, ok := children[parentPID]
		if !ok {
			t.Fatalf("ready child for parent %d was not found", parentPID)
		}
		runs[index].childPID = childPID
	}

	for _, run := range runs {
		if run.mustKill {
			_ = run.cmd.Process.Kill()
		}
	}
	if err := os.WriteFile(startMarker, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	errorsCh := make(chan error, totalRuns)
	for index, run := range runs {
		index, run := index, run
		wait.Add(1)
		go func() {
			defer wait.Done()
			err := run.cmd.Wait()
			if run.mustKill {
				if err == nil {
					errorsCh <- fmt.Errorf("run %d unexpectedly survived forced kill", index)
				}
				return
			}
			if err != nil {
				errorsCh <- fmt.Errorf("run %d failed: %w", index, err)
			}
		}()
	}
	wait.Wait()
	for index := range runs {
		if !runs[index].mustKill {
			// A successful nimbus parent waited for and cleaned its child group.
			runs[index].childPID = 0
		}
	}
	close(errorsCh)
	for err := range errorsCh {
		t.Error(err)
	}
	if t.Failed() {
		return
	}

	// A SIGKILLed parent cannot clean its process group. Every target PID was
	// captured while its matching parent and isolated workdir were live.
	for index := range runs {
		run := &runs[index]
		if !run.mustKill {
			continue
		}
		group, err := syscall.Getpgid(run.childPID)
		if err != nil || group != run.childPID {
			t.Fatalf("child %d does not own its expected process group: pgid=%d err=%v", run.childPID, group, err)
		}
		if err := syscall.Kill(-run.childPID, syscall.SIGKILL); err != nil {
			t.Fatalf("stop orphan process group %d: %v", run.childPID, err)
		}
		run.childPID = 0
	}

	reap := exec.Command(binary, "reap", "--older-than", "0s")
	reap.Env = append(os.Environ(), "TMPDIR="+temp)
	output, err := reap.CombinedOutput()
	if err != nil {
		t.Fatalf("reap failed: %v: %s", err, output)
	}
	if !strings.Contains(string(output), fmt.Sprintf("reaped %d workdir(s)", killedRuns)) {
		t.Fatalf("reaper output = %q, want %d leaked workdirs", output, killedRuns)
	}
	if remaining := workdirs(t, temp); len(remaining) != 0 {
		t.Fatalf("release gate leaked workdirs: %v", remaining)
	}
}

func workdirs(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	result := []string{}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "nimbus-test-") {
			result = append(result, filepath.Join(root, entry.Name()))
		}
	}
	return result
}

func countReadyWorkdirs(t *testing.T, root string) int {
	t.Helper()
	ready := 0
	for _, dir := range workdirs(t, root) {
		meta, metaErr := os.ReadFile(filepath.Join(dir, "meta.json"))
		child, childErr := os.ReadFile(filepath.Join(dir, "child.pid"))
		var parsed workMeta
		pid, pidErr := strconv.Atoi(strings.TrimSpace(string(child)))
		if metaErr == nil && childErr == nil && json.Unmarshal(meta, &parsed) == nil && parsed.PID > 1 && pidErr == nil && pid > 1 {
			ready++
		}
	}
	return ready
}

func readyChildPIDs(root string) (map[int]int, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	children := map[int]int{}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "nimbus-test-") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		metaRaw, metaErr := os.ReadFile(filepath.Join(dir, "meta.json"))
		childRaw, childErr := os.ReadFile(filepath.Join(dir, "child.pid"))
		var meta workMeta
		childPID, childParseErr := strconv.Atoi(strings.TrimSpace(string(childRaw)))
		if metaErr != nil || childErr != nil || json.Unmarshal(metaRaw, &meta) != nil || childParseErr != nil || meta.PID <= 1 || childPID <= 1 {
			continue
		}
		if _, duplicate := children[meta.PID]; duplicate {
			return nil, fmt.Errorf("duplicate workdir for parent %d", meta.PID)
		}
		children[meta.PID] = childPID
	}
	return children, nil
}

func terminateRuns(runs []processRun, startMarker, temp string) {
	_ = os.WriteFile(startMarker, []byte("stop\n"), 0o600)
	validated, _ := readyChildPIDs(temp)
	parents := map[int]bool{}
	for _, run := range runs {
		if run.cmd.Process != nil {
			parents[run.cmd.Process.Pid] = true
		}
		if run.childPID > 1 {
			_ = syscall.Kill(-run.childPID, syscall.SIGKILL)
		}
	}
	for parent, child := range validated {
		if parents[parent] && child > 1 {
			_ = syscall.Kill(-child, syscall.SIGKILL)
		}
	}
	for _, run := range runs {
		if run.cmd.Process != nil {
			_ = run.cmd.Process.Kill()
		}
	}
}
