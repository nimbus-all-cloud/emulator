package marketplace

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultValidationTimeout = 5 * time.Minute
	maxCommandOutput         = 256 << 10
	maxPlanJSON              = 32 << 20
)

type StageResult struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	Output     string `json:"output,omitempty"`
}

type ValidationLog struct {
	At      string `json:"at"`
	Level   string `json:"level"`
	Stage   string `json:"stage"`
	Message string `json:"message"`
}

type PlanSummary struct {
	Resources int `json:"resources"`
	Add       int `json:"add"`
	Change    int `json:"change"`
	Destroy   int `json:"destroy"`
	Read      int `json:"read"`
	NoOp      int `json:"no_op"`
}

type ValidationReport struct {
	ID                     string                     `json:"id"`
	Status                 string                     `json:"status"`
	Module                 ModuleSummary              `json:"module"`
	ExecutionEngine        string                     `json:"execution_engine"`
	ExecutionEngineVersion string                     `json:"execution_engine_version,omitempty"`
	Terraform              string                     `json:"terraform_binary,omitempty"`
	ModuleDigest           string                     `json:"module_digest,omitempty"`
	DigestAlgorithm        string                     `json:"digest_algorithm,omitempty"`
	StartedAt              string                     `json:"started_at"`
	FinishedAt             string                     `json:"finished_at"`
	DurationMS             int64                      `json:"duration_ms"`
	ProvidedInputs         int                        `json:"provided_inputs"`
	Sandbox                string                     `json:"sandbox"`
	Stages                 []StageResult              `json:"stages"`
	Plan                   PlanSummary                `json:"plan"`
	Compatibility          Compatibility              `json:"compatibility"`
	Cost                   CostPrediction             `json:"cost"`
	Logs                   []ValidationLog            `json:"logs"`
	Warnings               []string                   `json:"warnings"`
	Egress                 EgressEvidence             `json:"egress"`
	Resources              ResourceEvidence           `json:"resources"`
	ProviderResolution     ProviderResolutionEvidence `json:"provider_resolution"`
}

type Validator interface {
	Engines(context.Context) EngineCatalog
	Validate(context.Context, ModuleDetail, map[string]any, string) ValidationReport
}

type Runner struct {
	logger        *slog.Logger
	timeout       time.Duration
	lookPath      func(string) (string, error)
	probeEngine   engineProbeFunc
	defaultEngine string
	runGate       chan struct{}
	sandbox       *sandboxState
	newEgressRun  func(context.Context, validationEndpoints, *egressPolicy) (*egressRun, error)
	newCgroup     func(cgroupConfig, string) (runCgroup, ResourceEvidence, error)
}

func NewRunner(logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	timeout := defaultValidationTimeout
	if raw := strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_TIMEOUT")); raw != "" {
		if parsed, err := time.ParseDuration(raw); err == nil && parsed >= 30*time.Second && parsed <= 15*time.Minute {
			timeout = parsed
		}
	}
	return &Runner{
		logger: logger, timeout: timeout, lookPath: exec.LookPath,
		probeEngine:   probeEngineBinary,
		defaultEngine: configuredDefaultEngine(logger.Warn),
		runGate:       make(chan struct{}, 1),
		sandbox:       newSandboxState(logger.Warn, exec.LookPath),
	}
}

func validationID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "mkt_" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("mkt_%d", time.Now().UnixNano())
}

func (r *Runner) Validate(parent context.Context, detail ModuleDetail, variables map[string]any, requestedEngine string) (result ValidationReport) {
	started := time.Now().UTC()
	compatibility, prediction := analyzeDeclared(detail.Resources)
	engineID := strings.TrimSpace(requestedEngine)
	if engineID == "" {
		engineID = r.effectiveDefaultEngine()
	}
	report := ValidationReport{
		ID: validationID(), Status: "running", Module: detail.ModuleSummary,
		ExecutionEngine: engineID,
		StartedAt:       started.Format(time.RFC3339Nano), ProvidedInputs: len(variables),
		Stages: []StageResult{}, Compatibility: compatibility, Cost: prediction,
		Logs: []ValidationLog{}, Warnings: []string{},
	}
	if detail.Official {
		report.addLog("info", "preflight", fmt.Sprintf("Curated publisher accepted and exact module version %s resolved through Terraform Registry metadata.", detail.Version))
	} else if detail.CatalogTrusted {
		report.addLog("info", "preflight", fmt.Sprintf("Signed catalog %s accepted exact offline/private module version %s.", detail.CatalogID, detail.Version))
	} else {
		report.Warnings = append(report.Warnings, customModuleWarnings(detail)...)
		report.addLog("warning", "preflight", fmt.Sprintf("User-supplied Registry module version %s accepted after explicit untrusted-code acknowledgement.", detail.Version))
	}
	report.addLog("info", "preflight", fmt.Sprintf("Declared resources: %d supported, %d unsupported, %d local helpers.", compatibility.Supported, compatibility.Unsupported, compatibility.Local))
	report.Stages = append(report.Stages, StageResult{Name: "registry preflight", Status: "passed"})

	engine, err := r.resolveEngine(parent, requestedEngine)
	if err != nil {
		report.Stages = append(report.Stages, StageResult{Name: "toolchain", Status: "failed", Output: err.Error()})
		report.addLog("error", "toolchain", "The selected execution engine is unavailable or failed its product identity check.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	report.ExecutionEngine = engine.ID
	report.ExecutionEngineVersion = engine.Version
	report.Terraform = filepath.Base(engine.Binary)
	report.addLog("info", "toolchain", fmt.Sprintf("Selected %s %s after checking the CLI's self-reported product identity.", engine.Name, engine.Version))
	providerConfig, providerErr := configuredProviderResolution()
	report.ProviderResolution = providerConfig.evidence
	if providerErr != nil {
		report.Stages = append(report.Stages, StageResult{Name: "provider reproducibility", Status: "failed", Output: providerErr.Error()})
		report.addLog("error", "provider reproducibility", "Provider mirror/lock preflight failed closed before provider selection.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	ctx, cancel := context.WithTimeout(parent, r.timeout)
	defer cancel()
	queuedAt := time.Now()
	select {
	case r.runGate <- struct{}{}:
		defer func() { <-r.runGate }()
		if waited := time.Since(queuedAt); waited >= 10*time.Millisecond {
			report.addLog("info", "queue", fmt.Sprintf("Validation started after waiting %s for the plan runner.", waited.Round(time.Millisecond)))
		}
	case <-ctx.Done():
		report.Stages = append(report.Stages, StageResult{Name: "queue", Status: "failed", Output: "validation canceled or timed out while waiting for the plan runner"})
		report.addLog("error", "queue", "Validation was canceled or timed out before the plan-only runner became available.")
		report.Status = "failed"
		return finishReport(report, started)
	}

	resources, resourceEvidence, resourceErr := configuredRunCgroup(r, report.ID)
	report.Resources = resourceEvidence
	if resourceErr != nil {
		report.Resources.Enforced = false
		report.Resources.Capability = resourceErr.Error()
		report.Stages = append(report.Stages, StageResult{Name: "resource isolation", Status: "failed", Output: resourceErr.Error()})
		report.addLog("error", "resource isolation", "Validation failed closed because mandatory cgroup v2 CPU/memory limits are unavailable.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	defer func() {
		if err := resources.Close(); err != nil {
			result.Resources.Cleanup = err.Error()
			if result.Status != "failed" {
				result.Status = "failed"
				result.addLog("error", "resource isolation", "Validation result failed closed because per-run cgroup cleanup was incomplete.")
			}
		} else {
			result.Resources.Cleanup = "removed"
		}
	}()

	endpoints := validationEndpointsFromEnv()
	egress, egressEvidence, egressErr := configuredEgressEnvironment(ctx, endpoints, r)
	report.Egress = egressEvidence
	if egressErr != nil {
		report.Egress.Enforced = false
		report.Egress.Capability = egressErr.Error()
		report.Stages = append(report.Stages, StageResult{Name: "egress isolation", Status: "failed", Output: egressErr.Error()})
		report.addLog("error", "egress isolation", "Validation failed closed because mandatory default-deny network isolation is unavailable.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	defer func() {
		if err := egress.close(); err != nil {
			result.Egress.Enforced = false
			result.Egress.Capability = "egress cleanup failed: " + err.Error()
			result.Status = "failed"
		}
	}()

	workdir, err := os.MkdirTemp("", "nimbus-marketplace-")
	if err != nil {
		report.Stages = append(report.Stages, StageResult{Name: "workspace", Status: "failed", Output: "create disposable workspace: " + err.Error()})
		report.addLog("error", "workspace", "Nimbus could not create the disposable validation workspace.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	defer os.RemoveAll(workdir)
	if err := os.Chmod(workdir, 0o700); err != nil {
		report.Stages = append(report.Stages, StageResult{Name: "workspace", Status: "failed", Output: err.Error()})
		report.Status = "failed"
		return finishReport(report, started)
	}
	if err := writeValidationWorkspace(workdir, detail, variables); err != nil {
		report.Stages = append(report.Stages, StageResult{Name: "workspace", Status: "failed", Output: err.Error()})
		report.addLog("error", "workspace", "Nimbus rejected the generated module wrapper before execution.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	providerEnvironment, err := providerConfig.apply(workdir)
	if err != nil {
		report.Stages = append(report.Stages, StageResult{Name: "workspace", Status: "failed", Output: err.Error()})
		report.addLog("error", "provider reproducibility", "Nimbus could not install the exact operator lock in the disposable workspace.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	report.Stages = append(report.Stages, StageResult{Name: "workspace", Status: "passed"})
	report.addLog("info", "workspace", "Created a disposable plan-only workspace; input values will not be persisted or logged.")

	if !endpoints.Proxy {
		report.Warnings = append(report.Warnings, "The automatic Nimbus proxy was not advertised; provider planning uses direct gateway endpoints and may fail when provider authentication is required.")
	}
	if egress.endpointBase != "" {
		endpoints.Base = egress.endpointBase
	}
	environment, envErr := validationEnvironment(workdir, endpoints)
	environment = mergeEnvironment(environment, providerEnvironment)
	environment = mergeEnvironment(environment, egress.environment)
	if envErr != nil {
		report.Stages = append(report.Stages, StageResult{Name: "workspace", Status: "failed", Output: envErr.Error()})
		report.Status = "failed"
		return finishReport(report, started)
	}

	report.Sandbox = "none"
	execBinary := engine.Binary
	execPrefix := []string(nil)
	if r.sandbox != nil && r.sandbox.mode != sandboxOff {
		strongRuntime := r.sandbox.runtimeEvidence()
		usableErr := r.sandbox.usable()
		var prefix []string
		var wrapErr error
		if usableErr == nil {
			execBinary, prefix, wrapErr = r.sandbox.engineCommand(workdir, environment, engine.Binary, nil)
		}
		switch {
		case usableErr == nil && wrapErr == nil:
			execPrefix = prefix
			report.Sandbox = "bubblewrap"
			report.addLog("info", "workspace", "Engine execution uses bubblewrap user/PID/IPC/UTS/cgroup/network namespaces, a read-only system view, Slirp forwarding, and an nftables default-deny egress policy.")
			if strongRuntime.gVisor {
				report.addLog("info", "sandbox", "A read-only kernel identity probe verified the outer gVisor runtime boundary; Bubblewrap remains active inside it.")
			}
		case strongRuntime.gVisor:
			report.Sandbox = "gvisor"
			report.addLog("info", "sandbox", "Bubblewrap is unavailable; a read-only kernel identity probe verified gVisor, so the engine uses the gVisor kernel boundary and disposable workspace with mandatory network and cgroup isolation.")
			if strongRuntime.seccompFilter {
				report.addLog("info", "sandbox", "The process seccomp capability probe reports filter mode 2.")
			} else {
				report.Warnings = append(report.Warnings, "gVisor was identified, but seccomp filter mode 2 was not verified; check that the pod uses the RuntimeDefault seccomp profile.")
			}
		case r.sandbox.mode == sandboxRequire:
			detail := usableErr
			if detail == nil {
				detail = wrapErr
			}
			report.Stages = append(report.Stages, StageResult{Name: "sandbox", Status: "failed", Output: "NIMBUS_MARKETPLACE_SANDBOX=require but neither Bubblewrap nor a verified gVisor runtime is available: " + detail.Error()})
			report.addLog("error", "sandbox", "Validation failed closed because neither the required Bubblewrap sandbox nor a verified gVisor kernel boundary is available.")
			report.Status = "failed"
			return finishReport(report, started)
		default:
			report.Warnings = append(report.Warnings, "The bubblewrap filesystem sandbox is unavailable and no gVisor kernel boundary was verified; mandatory network and cgroup isolation still apply and no strong filesystem-isolation claim is made.")
			r.logger.WarnContext(parent, "marketplace sandbox unavailable; no verified gVisor fallback", "err", usableErr, "wrap_err", wrapErr)
		}
	}

	sandboxArgs := func(args []string) []string {
		if execPrefix == nil {
			return args
		}
		return slices.Concat(execPrefix, args)
	}

	initArgs := []string{"init", "-backend=false", "-input=false", "-no-color"}
	if providerConfig.evidence.Reproducibility == "enabled" {
		initArgs = append(initArgs, "-lockfile=readonly")
	}
	commands := []struct {
		name string
		args []string
	}{
		{name: "init", args: initArgs},
		{name: "validate", args: []string{"validate", "-json"}},
		{name: "plan", args: []string{"plan", "-input=false", "-lock=false", "-refresh=false", "-no-color", "-out=module.tfplan"}},
	}
	for _, command := range commands {
		stageStarted := time.Now()
		output, truncated, commandErr := executeCommand(ctx, workdir, execBinary, sandboxArgs(command.args), environment, maxCommandOutput, resources, egress)
		safeOutput := providerConfig.redactPaths(sanitizeCommandOutput(output, variables))
		stage := StageResult{Name: command.name, Status: "passed", DurationMS: time.Since(stageStarted).Milliseconds()}
		if truncated {
			safeOutput += "\n[output truncated by Nimbus]"
		}
		if commandErr != nil {
			stage.Status = "failed"
			stage.Output = safeOutput
			if stage.Output == "" {
				stage.Output = commandErr.Error()
			}
			report.Stages = append(report.Stages, stage)
			message := fmt.Sprintf("%s failed; no infrastructure was applied.", upperFirst(command.name))
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				message = fmt.Sprintf("Validation exceeded the %s safety timeout; the process group was terminated.", r.timeout)
			}
			report.addLog("error", command.name, message)
			r.logger.WarnContext(parent, "marketplace module validation failed", "validation_id", report.ID, "module", detail.Address, "version", detail.Version, "stage", command.name, "err", commandErr)
			report.Status = "failed"
			return finishReport(report, started)
		}
		if command.name != "validate" {
			stage.Output = safeOutput
		}
		report.Stages = append(report.Stages, stage)
		report.addLog("info", command.name, command.name+" completed successfully.")
		if command.name == "init" {
			digestStarted := time.Now()
			digest, digestErr := moduleSourceDigest(workdir)
			digestStage := StageResult{Name: "source integrity", Status: "passed", DurationMS: time.Since(digestStarted).Milliseconds()}
			if digestErr != nil {
				digestStage.Status = "failed"
				digestStage.Output = digestErr.Error()
				report.Stages = append(report.Stages, digestStage)
				report.addLog("error", "source integrity", "Nimbus could not produce immutable evidence for the downloaded module source.")
				report.Status = "failed"
				return finishReport(report, started)
			}
			report.ModuleDigest = digest
			report.DigestAlgorithm = "sha256-tree-v1"
			if detail.ExpectedDigest != "" && digest != detail.ExpectedDigest {
				digestStage.Status = "failed"
				digestStage.Output = "initialized module source does not match its signed catalog digest"
				report.Stages = append(report.Stages, digestStage)
				report.addLog("error", "source integrity", "The initialized module source changed after its signed-catalog verification.")
				report.Status = "failed"
				return finishReport(report, started)
			}
			report.Stages = append(report.Stages, digestStage)
			report.addLog("info", "source integrity", "Recorded a canonical SHA-256 tree digest for the exact downloaded module source.")
		}
	}

	stageStarted := time.Now()
	planJSON, truncated, showErr := executeCommand(ctx, workdir, execBinary, sandboxArgs([]string{"show", "-json", "module.tfplan"}), environment, maxPlanJSON, resources, egress)
	showStage := StageResult{Name: "analyze plan", Status: "passed", DurationMS: time.Since(stageStarted).Milliseconds()}
	if showErr != nil || truncated {
		showStage.Status = "failed"
		if truncated {
			showStage.Output = "Plan JSON exceeded Nimbus's 32 MiB analysis limit."
		} else {
			showStage.Output = providerConfig.redactPaths(sanitizeCommandOutput(planJSON, variables))
		}
		report.Stages = append(report.Stages, showStage)
		report.addLog("error", "analyze plan", "The plan completed, but Nimbus could not safely parse its machine-readable result.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	planned, summary, parseErr := parsePlan(planJSON)
	if parseErr != nil {
		showStage.Status = "failed"
		showStage.Output = parseErr.Error()
		report.Stages = append(report.Stages, showStage)
		report.addLog("error", "analyze plan", engine.Name+" returned an invalid plan document; sensitive plan values were discarded.")
		report.Status = "failed"
		return finishReport(report, started)
	}
	report.Stages = append(report.Stages, showStage)
	report.Plan = summary
	report.Compatibility, report.Cost = analyzeResources(engine.Name+" plan", planned)
	report.addLog("info", "analyze plan", fmt.Sprintf("Plan analyzed without retaining attributes: %d planned resources, %d supported, %d unsupported.", report.Plan.Resources, report.Compatibility.Supported, report.Compatibility.Unsupported))
	if report.Compatibility.Unsupported > 0 {
		report.Status = "incompatible"
		report.addLog("warning", "result", "The module plan uses cloud resource types Nimbus does not currently emulate.")
	} else {
		report.Status = "passed"
		report.addLog("info", "result", "The module plan is compatible with Nimbus's currently registered Terraform mappings.")
	}
	r.logger.InfoContext(parent, "marketplace module validation completed", "validation_id", report.ID, "module", detail.Address, "version", detail.Version, "engine", engine.ID, "engine_version", engine.Version, "status", report.Status, "planned_resources", summary.Resources, "supported", report.Compatibility.Supported, "unsupported", report.Compatibility.Unsupported, "monthly_usd", report.Cost.TotalMonthly)
	return finishReport(report, started)
}

const (
	maxDigestFiles = 10_000
	maxDigestBytes = int64(512 << 20)
)

// moduleSourceDigest hashes the exact module tree selected by init. The
// relative path, entry kind, and content all participate in a deterministic
// sha256-tree-v1 digest; timestamps and platform-specific modes do not.
func moduleSourceDigest(workdir string) (string, error) {
	manifestPath := filepath.Join(workdir, ".terraform-data", "modules", "modules.json")
	manifestRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		return "", fmt.Errorf("read initialized module manifest: %w", err)
	}
	var manifest struct {
		Modules []struct {
			Key string `json:"Key"`
			Dir string `json:"Dir"`
		} `json:"Modules"`
	}
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		return "", fmt.Errorf("decode initialized module manifest: %w", err)
	}
	var moduleDir string
	for _, module := range manifest.Modules {
		if module.Key == "subject" {
			moduleDir = module.Dir
			break
		}
	}
	if moduleDir == "" {
		return "", errors.New("initialized module manifest does not contain module.subject")
	}
	if !filepath.IsAbs(moduleDir) {
		moduleDir = filepath.Join(workdir, moduleDir)
	}
	moduleDir, err = filepath.Abs(moduleDir)
	if err != nil {
		return "", fmt.Errorf("resolve initialized module directory: %w", err)
	}
	workdirAbs, err := filepath.Abs(workdir)
	if err != nil {
		return "", err
	}
	relativeToWorkdir, err := filepath.Rel(workdirAbs, moduleDir)
	if err != nil || relativeToWorkdir == ".." || strings.HasPrefix(relativeToWorkdir, ".."+string(filepath.Separator)) {
		return "", errors.New("initialized module directory escapes the disposable workspace")
	}
	return canonicalTreeDigest(moduleDir)
}

func canonicalTreeDigest(moduleDir string) (string, error) {
	resolvedRoot, err := filepath.EvalSymlinks(moduleDir)
	if err != nil {
		return "", fmt.Errorf("resolve module source root: %w", err)
	}
	rootInfo, err := os.Stat(resolvedRoot)
	if err != nil || !rootInfo.IsDir() {
		return "", errors.New("module source root is not a readable directory")
	}
	moduleDir = resolvedRoot
	type digestEntry struct {
		path string
		mode byte
		data []byte
	}
	entries := []digestEntry{}
	var totalBytes int64
	err = filepath.WalkDir(moduleDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(moduleDir, path)
		if err != nil || relative == "." {
			return err
		}
		relative = filepath.ToSlash(relative)
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if len(entries) >= maxDigestFiles {
			return fmt.Errorf("module source exceeds %d files", maxDigestFiles)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var mode byte = 'f'
		var data []byte
		if info.Mode()&os.ModeSymlink != 0 {
			mode = 'l'
			target, readErr := os.Readlink(path)
			if readErr != nil {
				return readErr
			}
			if err := validateConfinedSymlink(moduleDir, path, target); err != nil {
				return fmt.Errorf("module source symlink %q: %w", relative, err)
			}
			data = []byte(filepath.ToSlash(target))
		} else if info.Mode().IsRegular() {
			if info.Size() < 0 || totalBytes+info.Size() > maxDigestBytes {
				return fmt.Errorf("module source exceeds %d bytes", maxDigestBytes)
			}
			data, err = os.ReadFile(path)
			if err != nil {
				return err
			}
			totalBytes += int64(len(data))
		} else {
			return fmt.Errorf("module source contains unsupported filesystem entry %q", relative)
		}
		entries = append(entries, digestEntry{path: relative, mode: mode, data: data})
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("hash module source: %w", err)
	}
	if len(entries) == 0 {
		return "", errors.New("initialized module source is empty")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	hash := sha256.New()
	_, _ = hash.Write([]byte("nimbus:sha256-tree-v1\x00"))
	for _, entry := range entries {
		_, _ = hash.Write([]byte{entry.mode, 0})
		_, _ = hash.Write([]byte(entry.path))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write(entry.data)
		_, _ = hash.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

// ModuleTreeDigest returns Nimbus's immutable source-tree evidence digest for
// an operator-managed offline/private module directory.
func ModuleTreeDigest(moduleDir string) (string, error) {
	absolute, err := filepath.Abs(moduleDir)
	if err != nil {
		return "", err
	}
	return canonicalTreeDigest(absolute)
}

func validateConfinedSymlink(root, path, target string) error {
	if filepath.IsAbs(target) {
		return errors.New("absolute target is not allowed")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve source root: %w", err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(path), target))
	if err != nil {
		return fmt.Errorf("target is not resolvable: %w", err)
	}
	relative, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return errors.New("target escapes its source tree")
	}
	return nil
}

func finishReport(report ValidationReport, started time.Time) ValidationReport {
	finished := time.Now().UTC()
	report.FinishedAt = finished.Format(time.RFC3339Nano)
	report.DurationMS = finished.Sub(started).Milliseconds()
	return report
}

func (r *ValidationReport) addLog(level, stage, message string) {
	r.Logs = append(r.Logs, ValidationLog{At: time.Now().UTC().Format(time.RFC3339Nano), Level: level, Stage: stage, Message: message})
}

func writeValidationWorkspace(dir string, detail ModuleDetail, variables map[string]any) error {
	if !validSegment(detail.Namespace) || !validSegment(detail.Name) || !validSegment(detail.System) || !validVersion(detail.Version) {
		return ErrInvalidAddress
	}
	if _, supported := cloudProviderForSystem(detail.System); !supported {
		return fmt.Errorf("%w: module provider must target AWS, Azure, or Google Cloud", ErrInvalidAddress)
	}
	names := make([]string, 0, len(variables))
	for name := range variables {
		if !validVariableName(name) {
			return fmt.Errorf("invalid module input name %q", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	moduleSource := RegistryHost + "/" + detail.Address
	localSource := false
	if detail.LocalSource != "" {
		localSource = true
		destination := filepath.Join(dir, "module-source")
		if err := copyModuleTree(detail.LocalSource, destination); err != nil {
			return fmt.Errorf("copy signed catalog module: %w", err)
		}
		digest, err := canonicalTreeDigest(destination)
		if err != nil {
			return err
		}
		if digest != detail.ExpectedDigest {
			return errors.New("signed catalog module digest changed before validation")
		}
		moduleSource = "./module-source"
	}
	var config strings.Builder
	config.WriteString("terraform {\n  required_version = \">= 1.5.0\"\n}\n\n")
	switch detail.System {
	case "aws":
		config.WriteString(`provider "aws" {
  region                       = "us-east-1"
  access_key                   = "nimbus"
  secret_key                   = "nimbus"
  skip_credentials_validation = true
  skip_metadata_api_check      = true
  skip_requesting_account_id   = true
  skip_region_validation       = true
  s3_use_path_style            = true
}

`)
	case "azurerm":
		config.WriteString(`provider "azurerm" {
  features {}
  subscription_id            = "00000000-0000-0000-0000-000000000000"
  client_id                  = "00000000-0000-0000-0000-000000000001"
  client_secret              = "nimbus"
  tenant_id                  = "00000000-0000-0000-0000-000000000002"
  skip_provider_registration = true
}

`)
	case "google":
		config.WriteString(`provider "google" {
  project      = "nimbus"
  region       = "us-central1"
  access_token = "nimbus"
}

`)
	}
	config.WriteString(`variable "module_inputs" {
  type    = any
  default = {}
}

module "subject" {
  source  = `)
	// Public modules are fully qualified so a compatible CLI cannot silently
	// select another Registry. Signed catalog modules use the verified local
	// copy and intentionally omit Registry-only version syntax.
	config.WriteString(strconv.Quote(moduleSource))
	if !localSource {
		config.WriteString("\n  version = ")
		config.WriteString(strconv.Quote(detail.Version))
	}
	config.WriteString("\n")
	for _, name := range names {
		config.WriteString("  ")
		config.WriteString(name)
		config.WriteString(" = var.module_inputs[")
		config.WriteString(strconv.Quote(name))
		config.WriteString("]\n")
	}
	config.WriteString("}\n")
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(config.String()), 0o600); err != nil {
		return err
	}
	encoded, err := json.Marshal(map[string]any{"module_inputs": variables})
	if err != nil {
		return fmt.Errorf("encode module inputs: %w", err)
	}
	return os.WriteFile(filepath.Join(dir, "terraform.tfvars.json"), encoded, 0o600)
}

func copyModuleTree(source, destination string) error {
	if err := os.MkdirAll(destination, 0o700); err != nil {
		return err
	}
	files := 0
	var totalBytes int64
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil || relative == "." {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		files++
		if files > maxDigestFiles {
			return fmt.Errorf("module source exceeds %d files", maxDigestFiles)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return fmt.Errorf("invalid module source symlink %q", relative)
			}
			if err := validateConfinedSymlink(source, path, link); err != nil {
				return fmt.Errorf("module source symlink %q: %w", relative, err)
			}
			return os.Symlink(link, target)
		}
		if !info.Mode().IsRegular() || info.Size() < 0 || totalBytes+info.Size() > maxDigestBytes {
			return fmt.Errorf("module source entry %q is unsupported or exceeds size limits", relative)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		totalBytes += int64(len(data))
		mode := os.FileMode(0o600)
		if info.Mode().Perm()&0o100 != 0 {
			mode = 0o700
		}
		return os.WriteFile(target, data, mode)
	})
}

func validVariableName(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for index, r := range value {
		if index == 0 && !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_') {
			return false
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

type validationEndpoints struct {
	Base  string
	Proxy bool
}

func validationEndpointsFromEnv() validationEndpoints {
	if endpoint := strings.TrimRight(strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_ENDPOINT")), "/"); endpoint != "" {
		return validationEndpoints{Base: endpoint, Proxy: true}
	}
	if endpoint := strings.TrimRight(strings.TrimSpace(os.Getenv("NIMBUS_PROXY_PUBLIC_URL")), "/"); endpoint != "" {
		return validationEndpoints{Base: endpoint, Proxy: true}
	}
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "1704"
	}
	return validationEndpoints{Base: "http://127.0.0.1:" + port}
}

func validationEnvironment(workdir string, endpoints validationEndpoints) ([]string, error) {
	parsed, err := url.Parse(endpoints.Base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("NIMBUS_MARKETPLACE_ENDPOINT must be an absolute http(s) URL")
	}
	home := filepath.Join(workdir, "home")
	tmp := filepath.Join(workdir, "tmp")
	cache := filepath.Join(workdir, "plugin-cache")
	if configured := strings.TrimSpace(os.Getenv("TF_PLUGIN_CACHE_DIR")); configured != "" {
		cache = configured
	}
	for _, path := range []string{home, tmp, cache} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
	}
	awsEndpoint := endpoints.Base
	if !endpoints.Proxy {
		awsEndpoint += "/aws/"
	}
	cloudBase := endpoints.Base + "/gcp/"
	values := map[string]string{
		"PATH": os.Getenv("PATH"), "HOME": home, "TMPDIR": tmp,
		"TF_DATA_DIR": filepath.Join(workdir, ".terraform-data"), "TF_PLUGIN_CACHE_DIR": cache,
		"TF_IN_AUTOMATION": "1", "TF_INPUT": "0", "CHECKPOINT_DISABLE": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"AWS_ENDPOINT_URL":    awsEndpoint, "AWS_REGION": "us-east-1", "AWS_DEFAULT_REGION": "us-east-1",
		"AWS_ACCESS_KEY_ID": "nimbus", "AWS_SECRET_ACCESS_KEY": "nimbus", "AWS_EC2_METADATA_DISABLED": "true",
		"AWS_S3_USE_PATH_STYLE": "true", "AZURE_ENDPOINT": endpoints.Base + "/azure/",
		"ARM_ENDPOINT": endpoints.Base + "/azure/", "ARM_SUBSCRIPTION_ID": "00000000-0000-0000-0000-000000000000",
		"ARM_CLIENT_ID": "00000000-0000-0000-0000-000000000001", "ARM_CLIENT_SECRET": "nimbus",
		"ARM_TENANT_ID": "00000000-0000-0000-0000-000000000002", "ARM_SKIP_PROVIDER_REGISTRATION": "true",
		"GOOGLE_PROJECT": "nimbus", "GOOGLE_REGION": "us-central1", "GOOGLE_OAUTH_ACCESS_TOKEN": "nimbus",
		"GCP_ENDPOINT": cloudBase, "GOOGLE_STORAGE_CUSTOM_ENDPOINT": cloudBase,
		"GOOGLE_PUBSUB_CUSTOM_ENDPOINT": cloudBase, "GOOGLE_SQL_CUSTOM_ENDPOINT": cloudBase,
		"GOOGLE_FIRESTORE_CUSTOM_ENDPOINT": cloudBase,
	}
	for _, name := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value := os.Getenv(name); value != "" {
			values[name] = value
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	environment := make([]string, 0, len(keys))
	for _, key := range keys {
		environment = append(environment, key+"="+values[key])
	}
	return environment, nil
}

func upperFirst(value string) string {
	if value == "" {
		return value
	}
	return strings.ToUpper(value[:1]) + value[1:]
}

type synchronizedBuffer struct {
	mu        sync.Mutex
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (b *synchronizedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	written := len(data)
	remaining := b.limit - b.buffer.Len()
	if remaining <= 0 {
		b.truncated = true
		return written, nil
	}
	if len(data) > remaining {
		_, _ = b.buffer.Write(data[:remaining])
		b.truncated = true
		return written, nil
	}
	_, _ = b.buffer.Write(data)
	return written, nil
}

func (b *synchronizedBuffer) result() ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buffer.Bytes()...), b.truncated
}

func executeCommand(ctx context.Context, dir, binary string, args, environment []string, limit int, resources runCgroup, network *egressRun) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	afterStart := func(int) error { return nil }
	networkCleanup := func() error { return nil }
	var networkInfo *os.File
	if network != nil {
		var err error
		binary, args, environment, networkInfo, afterStart, networkCleanup, err = network.prepareCommand(dir, binary, args, environment)
		if err != nil {
			return nil, false, err
		}
	}
	output := &synchronizedBuffer{limit: limit}
	command := exec.Command(binary, args...)
	command.Dir = dir
	command.Env = environment
	command.Stdout = output
	command.Stderr = output
	if networkInfo != nil {
		command.ExtraFiles = []*os.File{networkInfo}
	}
	if err := configureCommandProcess(command, resources); err != nil {
		_ = networkCleanup()
		return nil, false, err
	}
	if err := command.Start(); err != nil {
		_ = networkCleanup()
		return nil, false, err
	}
	if err := afterStart(command.Process.Pid); err != nil {
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		_ = command.Wait()
		data, truncated := output.result()
		if cleanupErr := networkCleanup(); cleanupErr != nil {
			return data, truncated, errors.Join(err, cleanupErr)
		}
		return data, truncated, err
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	var commandErr error
	select {
	case commandErr = <-done:
	case <-ctx.Done():
		if command.Process != nil {
			_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
		<-done
		commandErr = ctx.Err()
	}
	if cleanupErr := networkCleanup(); commandErr == nil && cleanupErr != nil {
		commandErr = cleanupErr
	}
	data, truncated := output.result()
	return data, truncated, commandErr
}

var ansiSequence = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)

func sanitizeCommandOutput(raw []byte, variables map[string]any) string {
	value := ansiSequence.ReplaceAllString(string(raw), "")
	var cleaned strings.Builder
	for _, r := range value {
		if r == '\n' || r == '\t' || (r >= 32 && r != 127) {
			cleaned.WriteRune(r)
		}
	}
	value = strings.TrimSpace(cleaned.String())
	for _, secret := range inputRepresentations(variables) {
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
	}
	if len(value) > 16<<10 {
		value = value[:16<<10] + "\n[log excerpt truncated by Nimbus]"
	}
	return value
}

func inputRepresentations(variables map[string]any) []string {
	seen := map[string]bool{}
	var values []string
	var walk func(any)
	walk = func(value any) {
		switch typed := value.(type) {
		case string:
			// Keep even very short strings private when Terraform renders them
			// as JSON/HCL string literals. Replacing their unquoted form would
			// corrupt ordinary log text (for example, every occurrence of "id").
			if encoded, err := json.Marshal(typed); err == nil {
				text := string(encoded)
				if !seen[text] {
					seen[text] = true
					values = append(values, text)
				}
			}
			if len(typed) >= 3 && !seen[typed] {
				seen[typed] = true
				values = append(values, typed)
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		case map[string]any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	for _, value := range variables {
		walk(value)
		if encoded, err := json.Marshal(value); err == nil && len(encoded) >= 3 {
			text := string(encoded)
			if !seen[text] {
				seen[text] = true
				values = append(values, text)
			}
		}
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	return values
}

type rawPlan struct {
	PlannedValues struct {
		RootModule *rawPlanModule `json:"root_module"`
	} `json:"planned_values"`
	ResourceChanges []struct {
		Mode    string `json:"mode"`
		Actions struct {
			Actions []string `json:"actions"`
		} `json:"change"`
	} `json:"resource_changes"`
}

type rawPlanModule struct {
	Resources []struct {
		Address string         `json:"address"`
		Mode    string         `json:"mode"`
		Type    string         `json:"type"`
		Name    string         `json:"name"`
		Values  map[string]any `json:"values"`
	} `json:"resources"`
	ChildModules []rawPlanModule `json:"child_modules"`
}

func parsePlan(data []byte) ([]resourceSpec, PlanSummary, error) {
	var plan rawPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		return nil, PlanSummary{}, fmt.Errorf("decode Terraform-compatible plan: %w", err)
	}
	specs := []resourceSpec{}
	var walk func(*rawPlanModule)
	walk = func(module *rawPlanModule) {
		if module == nil {
			return
		}
		for _, resource := range module.Resources {
			if resource.Mode != "" && resource.Mode != "managed" {
				continue
			}
			specs = append(specs, resourceSpec{Address: resource.Address, Type: resource.Type, Name: resource.Name, Values: resource.Values})
		}
		for index := range module.ChildModules {
			walk(&module.ChildModules[index])
		}
	}
	walk(plan.PlannedValues.RootModule)
	summary := PlanSummary{Resources: len(specs)}
	for _, change := range plan.ResourceChanges {
		if change.Mode != "" && change.Mode != "managed" {
			continue
		}
		actions := change.Actions.Actions
		for _, action := range actions {
			switch action {
			case "create":
				summary.Add++
			case "update":
				summary.Change++
			case "delete":
				summary.Destroy++
			case "read":
				summary.Read++
			case "no-op":
				summary.NoOp++
			}
		}
	}
	return specs, summary, nil
}
