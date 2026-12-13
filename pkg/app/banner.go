package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/adminapi"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// bannerLogo is the startup wordmark (figlet "standard"-style). Kept as an
// interpreted string because the "m" glyph contains a backtick.
const bannerLogo = "\n" +
	"  _   _  _           _\n" +
	"  | \\ | |(_) _ __ ___ | |__  _   _  ___\n" +
	"  |  \\| || || '_ ` _ \\| '_ \\| | | |/ __|\n" +
	"  | |\\  || || | | | | | |_) || |_| |\\__ \\\n" +
	"  |_| \\_||_||_| |_| |_||_.__/ \\__,_||___/\n"

// bannerRule separates banner sections.
const bannerRule = "  ─────────────────────────────────────────────────────────────\n"

// Banner renders the startup banner printed once the listener is bound and
// the process is ready for use: wordmark, version, the usable URLs, the
// service catalog grouped by provider, storage/region/Docker status, a
// copy-paste first call, and the final "Ready" line with boot time.
func (a *App) Banner() string {
	port := a.cfg.Port
	base := strings.TrimRight(a.cfg.PublicURL, "/")
	if base == "" {
		base = "http://localhost:" + port
	}

	var b strings.Builder
	b.WriteString(bannerLogo)
	fmt.Fprintf(&b, "\n  Unified Cloud Provider Emulator — v%s\n", adminapi.Version)
	b.WriteString(bannerRule)
	fmt.Fprintf(&b, "  ▶ Gateway    %s  (HTTP/1.1 + h2c + gRPC)\n", base)
	if a.FeatureEnabled(featuregate.Dashboard) {
		fmt.Fprintf(&b, "  ▶ Dashboard  %s/dashboard\n", base)
	} else {
		fmt.Fprintln(&b, "  ▶ Dashboard  disabled (enable dashboard in Flagsmith, or set NIMBUS_FLAGSMITH_ENABLED=0 and NIMBUS_DASHBOARD_ENABLED=1)")
	}
	fmt.Fprintf(&b, "  ▶ Docs       %s/docs\n", base)
	fmt.Fprintf(&b, "  ▶ Swagger    %s/swagger\n", base)
	b.WriteString(bannerRule)

	total := 0
	for _, g := range groupServicesByProvider(a.services) {
		total += len(g.names)
		label := fmt.Sprintf("  %-6s(%2d)  ", strings.ToUpper(g.provider), len(g.names))
		writeWrapped(&b, label, strings.Join(g.names, ", "), 72)
	}
	b.WriteString(bannerRule)

	activeDialect := ""
	if a.store != nil {
		activeDialect = a.store.Dialect()
	}
	fmt.Fprintf(&b, "  State        %s\n", stateSummary(a.dbCfg, activeDialect))
	fmt.Fprintf(&b, "  Region       %s\n", a.cfg.DefaultRegion)
	fmt.Fprintf(&b, "  Docker       %s\n", dockerSummary(a.docker))
	b.WriteString(bannerRule)
	if adminapi.AuthenticationEnabled(a.store) {
		if a.FeatureEnabled(featuregate.Dashboard) {
			fmt.Fprintln(&b, "  Auth         enabled → dashboard login required")
		} else {
			fmt.Fprintln(&b, "  Auth         enabled → admin API protected (headless mode)")
		}
		if proxyBase := strings.TrimRight(strings.TrimSpace(os.Getenv("NIMBUS_PROXY_PUBLIC_URL")), "/"); proxyBase != "" {
			fmt.Fprintf(&b, "  SDK proxy    %s  (automatic, workspace %s)\n", proxyBase, envOrDefault("NIMBUS_PROXY_WORKSPACE", "default"))
			fmt.Fprintf(&b, "  Try          aws --endpoint-url %s s3 mb s3://demo\n", proxyBase)
		} else {
			fmt.Fprintln(&b, "  Provider     workspace token required (use nimbus proxy)")
			fmt.Fprintf(&b, "  Try          nimbus proxy --endpoint %s --token $NIMBUS_TOKEN --workspace default\n", base)
		}
	} else {
		fmt.Fprintln(&b, "  Auth         disabled → local open mode")
		fmt.Fprintf(&b, "  Try          aws --endpoint-url %s s3 mb s3://demo\n", base)
	}
	fmt.Fprintf(&b, "\n  Ready — %d services available at %s (region %s, up in %s)\n\n",
		total, base, a.cfg.DefaultRegion, time.Since(a.bootStart).Round(time.Millisecond))
	return b.String()
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

type providerGroup struct {
	provider string
	names    []string
}

// groupServicesByProvider groups registered services by provider, preserving
// registration order (aws, azure, gcp).
func groupServicesByProvider(services []gateway.Service) []providerGroup {
	var groups []providerGroup
	index := map[string]int{}
	for _, svc := range services {
		p := svc.Provider()
		i, ok := index[p]
		if !ok {
			groups = append(groups, providerGroup{provider: p})
			i = len(groups) - 1
			index[p] = i
		}
		groups[i].names = append(groups[i].names, svc.Name())
	}
	return groups
}

// writeWrapped writes label+text, wrapping at width so continuation lines
// align under the first character of text.
func writeWrapped(b *strings.Builder, label, text string, width int) {
	indent := strings.Repeat(" ", len(label))
	cur := label
	for i, word := range strings.Fields(text) {
		cand := cur + word
		if i > 0 && cur != indent {
			cand = cur + " " + word
		}
		if len(cand) > width && cur != label && cur != indent {
			b.WriteString(cur + "\n")
			cur = indent + word
		} else {
			cur = cand
		}
	}
	b.WriteString(cur + "\n")
}

// stateSummary describes the active state backend for the banner.
func stateSummary(cfg db.Config, activeDialect string) string {
	if activeDialect == db.DialectPostgres {
		if cfg.DatabaseURL == "" && cfg.AutoDatabaseURL != "" {
			return "PostgreSQL (auto-detected)"
		}
		return "PostgreSQL (DATABASE_URL)"
	}
	// Keep this fallback for banner unit tests and partially constructed Apps.
	if activeDialect == "" && cfg.DatabaseURL != "" {
		return "PostgreSQL (DATABASE_URL)"
	}
	if cfg.SQLitePath == ":memory:" {
		return "SQLite → :memory: (ephemeral)"
	}
	return "SQLite → " + cfg.SQLitePath
}

// dockerSummary describes container-backed service mode for the banner.
func dockerSummary(d *dockerx.Client) string {
	if d.Available() {
		return "connected → Lambda/EKS/RDS/Functions/AKS/Cloud SQL/GKE use containers"
	}
	return "unavailable → Lambda/EKS/RDS/Functions/AKS/Cloud SQL/GKE use fallbacks"
}
