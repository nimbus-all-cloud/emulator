package app

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/licensing"
)

// loadLicensing loads the signed license and explicit enforcement mode. A
// missing/invalid license remains a Community process, but warn/enforce mode
// will surface or reject commercial mutations at the shared admin boundary.
func loadLicensing(logger *slog.Logger) (*licensing.Enforcer, error) {
	enforcer, err := licensing.EnforcerFromEnv()
	if enforcer == nil {
		return nil, err
	}
	if err != nil {
		logger.Warn("nimbus: license not loaded, running as community tier",
			"env", licensing.EnvFile, "err", err, "enforcement", enforcer.Status().Enforcement)
	}
	status := enforcer.Status()
	if status.State == licensing.StateActive || status.State == licensing.StateCommunity {
		logger.Info("nimbus: license policy", "tier", status.Tier, "subject", status.Subject,
			"state", status.State, "enforcement", status.Enforcement)
	} else {
		logger.Warn("nimbus: license requires attention", "tier", status.Tier, "subject", status.Subject,
			"state", status.State, "expires_at", status.ExpiresAt, "grace_ends_at", status.GraceEndsAt,
			"enforcement", status.Enforcement)
	}
	if err := validateCommercialRuntime(enforcer); err != nil {
		return nil, err
	}
	return enforcer, err
}

func enabledEnv(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func validateCommercialRuntime(enforcer *licensing.Enforcer) error {
	requirements := []struct {
		env     string
		feature licensing.Feature
	}{
		{"NIMBUS_HA", licensing.FeatureHA},
		{"NIMBUS_OFFLINE", licensing.FeatureAirgap},
	}
	for _, requirement := range requirements {
		if !enabledEnv(requirement.env) {
			continue
		}
		decision := enforcer.Authorize(requirement.feature, "POST")
		if !decision.Allowed {
			return fmt.Errorf("%s requires %s: %s", requirement.env, requirement.feature, decision.Message)
		}
	}
	return nil
}
