package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	EngineOpenTofu  = "opentofu"
	EngineTerraform = "terraform"
)

type EngineInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Available      bool   `json:"available"`
	Version        string `json:"version,omitempty"`
	Default        bool   `json:"default"`
	Bundled        bool   `json:"bundled"`
	BringYourOwn   bool   `json:"bring_your_own"`
	UnavailableWhy string `json:"unavailable_reason,omitempty"`
}

type EngineCatalog struct {
	Default string       `json:"default"`
	Engines []EngineInfo `json:"engines"`
}

type resolvedEngine struct {
	ID      string
	Name    string
	Version string
	Binary  string
}

type engineProbeFunc func(context.Context, string) (string, string, error)

var engineVersionPattern = regexp.MustCompile(`(?m)^(OpenTofu|Terraform) v([0-9][0-9A-Za-z.+_-]*)\r?$`)

func normalizeEngineID(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case EngineOpenTofu:
		return EngineOpenTofu, nil
	case EngineTerraform:
		return EngineTerraform, nil
	default:
		return "", errors.New(`engine must be "opentofu" or "terraform"`)
	}
}

func configuredDefaultEngine(loggerWarning func(string, ...any)) string {
	configured := strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_DEFAULT_ENGINE"))
	if configured == "" {
		return EngineTerraform
	}
	engine, err := normalizeEngineID(configured)
	if err != nil {
		if loggerWarning != nil {
			loggerWarning("invalid NIMBUS_MARKETPLACE_DEFAULT_ENGINE; using Terraform", "value", configured)
		}
		return EngineTerraform
	}
	return engine
}

func engineDisplayName(engine string) string {
	if engine == EngineTerraform {
		return "HashiCorp Terraform"
	}
	return "OpenTofu"
}

func (r *Runner) effectiveDefaultEngine() string {
	if engine, err := normalizeEngineID(r.defaultEngine); err == nil {
		return engine
	}
	return EngineTerraform
}

func (r *Runner) Engines(ctx context.Context) EngineCatalog {
	defaultEngine := r.effectiveDefaultEngine()
	catalog := EngineCatalog{Default: defaultEngine, Engines: make([]EngineInfo, 0, 2)}
	for _, id := range []string{EngineOpenTofu, EngineTerraform} {
		info := EngineInfo{
			ID: id, Name: engineDisplayName(id), Default: id == defaultEngine,
			BringYourOwn: id == EngineTerraform,
		}
		resolved, err := r.resolveEngine(ctx, id)
		if err == nil {
			info.Available = true
			info.Version = resolved.Version
			info.Bundled = true
		} else if id == EngineTerraform {
			info.UnavailableWhy = "HashiCorp Terraform is bundled in the official image at /opt/nimbus-tools/terraform; custom builds can supply it with NIMBUS_HASHICORP_TERRAFORM_BIN."
		} else {
			info.UnavailableWhy = "OpenTofu was not found or did not identify itself correctly."
		}
		catalog.Engines = append(catalog.Engines, info)
	}
	return catalog
}

func (r *Runner) resolveEngine(ctx context.Context, requested string) (resolvedEngine, error) {
	engine := strings.TrimSpace(requested)
	if engine == "" {
		engine = r.effectiveDefaultEngine()
	}
	normalized, err := normalizeEngineID(engine)
	if err != nil {
		return resolvedEngine{}, err
	}
	lookPath := r.lookPath
	if lookPath == nil {
		return resolvedEngine{}, errors.New("engine executable lookup is unavailable")
	}
	probe := r.probeEngine
	if probe == nil {
		probe = probeEngineBinary
	}
	var failures []string
	for _, candidate := range engineCandidates(normalized) {
		binary, lookupErr := lookPath(candidate)
		if lookupErr != nil {
			failures = append(failures, candidate+": not found")
			continue
		}
		product, version, probeErr := probe(ctx, binary)
		if probeErr != nil {
			failures = append(failures, candidate+": identity check failed")
			continue
		}
		if product != normalized {
			failures = append(failures, candidate+": identifies as "+product)
			continue
		}
		return resolvedEngine{ID: normalized, Name: engineDisplayName(normalized), Version: version, Binary: binary}, nil
	}
	if r.logger != nil {
		r.logger.DebugContext(ctx, "marketplace execution engine unavailable", "engine", normalized, "checks", failures)
	}
	return resolvedEngine{}, fmt.Errorf("%s is unavailable or did not pass the self-reported product identity check", engineDisplayName(normalized))
}

func engineCandidates(engine string) []string {
	var explicit, fallback string
	switch engine {
	case EngineTerraform:
		explicit = strings.TrimSpace(os.Getenv("NIMBUS_HASHICORP_TERRAFORM_BIN"))
		fallback = "terraform"
	default:
		explicit = strings.TrimSpace(os.Getenv("NIMBUS_OPENTOFU_BIN"))
		fallback = "tofu"
	}
	if explicit != "" {
		return []string{explicit}
	}
	// NIMBUS_TERRAFORM_BIN was the pre-engine-selection generic override.
	// Probe it for either product before falling back to the product's normal
	// command name so existing deployments remain compatible.
	legacy := strings.TrimSpace(os.Getenv("NIMBUS_TERRAFORM_BIN"))
	candidates := []string{}
	for _, candidate := range []string{legacy, fallback} {
		if candidate == "" {
			continue
		}
		duplicate := false
		for _, existing := range candidates {
			if existing == candidate {
				duplicate = true
				break
			}
		}
		if !duplicate {
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}

func probeEngineBinary(parent context.Context, binary string) (string, string, error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	environment := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"CHECKPOINT_DISABLE=1",
		"TF_IN_AUTOMATION=1",
	}
	output, truncated, err := executeCommand(ctx, os.TempDir(), binary, []string{"version"}, environment, 32<<10, nil, nil)
	if err != nil {
		return "", "", err
	}
	if truncated {
		return "", "", errors.New("version output exceeded the identity-check limit")
	}
	match := engineVersionPattern.FindSubmatch(output)
	if len(match) != 3 {
		return "", "", errors.New("unrecognized Terraform-compatible CLI identity")
	}
	product := EngineTerraform
	if string(match[1]) == "OpenTofu" {
		product = EngineOpenTofu
	}
	return product, string(match[2]), nil
}
