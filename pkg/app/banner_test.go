package app

import (
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

func TestBannerReportsEveryRegisteredService(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "0")
	services := registeredServices(gateway.Deps{})
	a := &App{
		cfg: gateway.Config{
			Port:          "1704",
			DefaultRegion: "us-east-1",
			PublicURL:     "http://localhost:1704/",
		},
		dbCfg:     db.Config{SQLitePath: ":memory:"},
		services:  services,
		docker:    &dockerx.Client{},
		features:  featuregate.Defaults(),
		bootStart: time.Now(),
	}

	banner := a.Banner()
	for _, want := range []string{
		"AWS   (63)",
		"AZURE ( 7)",
		"GCP   ( 7)",
		"Ready — 77 services available at http://localhost:1704",
		"Dashboard  http://localhost:1704/dashboard",
		"SQLite → :memory: (ephemeral)",
		"unavailable → Lambda/EKS/RDS/Functions/AKS/Cloud SQL/GKE use fallbacks",
		"Auth         disabled → local open mode",
		"aws --endpoint-url http://localhost:1704 s3 mb s3://demo",
	} {
		if !strings.Contains(banner, want) {
			t.Errorf("banner missing %q:\n%s", want, banner)
		}
	}
}

func TestBannerReportsHeadlessDashboardGate(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_PROXY_PUBLIC_URL", "http://localhost:1705")
	a := &App{
		cfg: gateway.Config{
			Port:          "1704",
			DefaultRegion: "us-east-1",
			PublicURL:     "http://localhost:1704",
		},
		dbCfg:     db.Config{SQLitePath: ":memory:"},
		services:  registeredServices(gateway.Deps{}),
		docker:    &dockerx.Client{},
		features:  featuregate.Static(map[featuregate.Key]bool{featuregate.Dashboard: false}),
		bootStart: time.Now(),
	}

	banner := a.Banner()
	for _, want := range []string{
		"Dashboard  disabled (enable dashboard in Flagsmith, or set NIMBUS_FLAGSMITH_ENABLED=0 and NIMBUS_DASHBOARD_ENABLED=1)",
		"Auth         enabled → admin API protected (headless mode)",
		"SDK proxy    http://localhost:1705",
	} {
		if !strings.Contains(banner, want) {
			t.Errorf("headless banner missing %q:\n%s", want, banner)
		}
	}
	if strings.Contains(banner, "http://localhost:1704/dashboard") {
		t.Errorf("headless banner advertises dashboard URL:\n%s", banner)
	}
}

func TestBannerDoesNotAdvertiseAnonymousAWSCLIWhenAuthEnabled(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_PROXY_PUBLIC_URL", "")
	a := &App{
		cfg: gateway.Config{
			Port:          "1704",
			DefaultRegion: "us-east-1",
			PublicURL:     "http://localhost:1704",
		},
		dbCfg:     db.Config{SQLitePath: ":memory:"},
		services:  registeredServices(gateway.Deps{}),
		docker:    &dockerx.Client{},
		features:  featuregate.Defaults(),
		bootStart: time.Now(),
	}

	banner := a.Banner()
	for _, want := range []string{
		"Auth         enabled → dashboard login required",
		"Provider     workspace token required (use nimbus proxy)",
		"nimbus proxy --endpoint http://localhost:1704 --token $NIMBUS_TOKEN --workspace default",
	} {
		if !strings.Contains(banner, want) {
			t.Errorf("authenticated banner missing %q:\n%s", want, banner)
		}
	}
	if strings.Contains(banner, "aws --endpoint-url") {
		t.Errorf("authenticated banner advertises an anonymous AWS CLI call:\n%s", banner)
	}
}

func TestBannerAdvertisesAutomaticDockerSDKProxy(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_PROXY_PUBLIC_URL", "http://localhost:1705/")
	t.Setenv("NIMBUS_PROXY_WORKSPACE", "default")
	a := &App{
		cfg: gateway.Config{
			Port:          "1704",
			DefaultRegion: "us-east-1",
			PublicURL:     "http://localhost:1704",
		},
		dbCfg:     db.Config{SQLitePath: ":memory:"},
		services:  registeredServices(gateway.Deps{}),
		docker:    &dockerx.Client{},
		features:  featuregate.Defaults(),
		bootStart: time.Now(),
	}

	banner := a.Banner()
	for _, want := range []string{
		"Auth         enabled → dashboard login required",
		"SDK proxy    http://localhost:1705  (automatic, workspace default)",
		"aws --endpoint-url http://localhost:1705 s3 mb s3://demo",
	} {
		if !strings.Contains(banner, want) {
			t.Errorf("container banner missing %q:\n%s", want, banner)
		}
	}
	if strings.Contains(banner, "--token $NIMBUS_TOKEN") {
		t.Errorf("container banner asks the user to run a second proxy:\n%s", banner)
	}
}

func TestStateSummaryPostgres(t *testing.T) {
	got := stateSummary(db.Config{DatabaseURL: "postgres://example"}, db.DialectPostgres)
	if got != "PostgreSQL (DATABASE_URL)" {
		t.Fatalf("stateSummary() = %q", got)
	}
}

func TestStateSummaryAutoDetectedPostgresUsesActiveStore(t *testing.T) {
	got := stateSummary(db.Config{
		AutoDatabaseURL: "postgres://postgres:postgres@postgres:5432/nimbus",
		SQLitePath:      "./data/nimbus.db",
	}, db.DialectPostgres)
	if got != "PostgreSQL (auto-detected)" {
		t.Fatalf("stateSummary() = %q", got)
	}
}
