package gateway

import "testing"

func TestConfigFromEnvUsesCanonicalDefaultPort(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("NIMBUS_PUBLIC_URL", "")
	t.Setenv("NIMBUS_PROXY_PUBLIC_URL", "")

	cfg := ConfigFromEnv()
	if cfg.Port != "1704" {
		t.Fatalf("Port = %q, want canonical default 1704", cfg.Port)
	}
	if cfg.PublicURL != "http://localhost:1704" {
		t.Fatalf("PublicURL = %q", cfg.PublicURL)
	}
	if cfg.ProviderURL != cfg.PublicURL {
		t.Fatalf("ProviderURL = %q, want PublicURL %q", cfg.ProviderURL, cfg.PublicURL)
	}
}

func TestConfigFromEnvBuildsDefaultPublicURL(t *testing.T) {
	t.Setenv("PORT", "19090")
	t.Setenv("NIMBUS_DEFAULT_REGION", "eu-west-1")
	t.Setenv("NIMBUS_PUBLIC_URL", "")
	t.Setenv("NIMBUS_PROXY_PUBLIC_URL", "")

	cfg := ConfigFromEnv()
	if cfg.Port != "19090" || cfg.DefaultRegion != "eu-west-1" {
		t.Fatalf("ConfigFromEnv() = %+v", cfg)
	}
	if cfg.PublicURL != "http://localhost:19090" {
		t.Fatalf("PublicURL = %q", cfg.PublicURL)
	}
}

func TestConfigFromEnvKeepsAdvertisedPublicURL(t *testing.T) {
	t.Setenv("PORT", "1704")
	t.Setenv("NIMBUS_PUBLIC_URL", "https://nimbus.example.test")
	t.Setenv("NIMBUS_PROXY_PUBLIC_URL", "https://sdk.nimbus.example.test")

	cfg := ConfigFromEnv()
	if cfg.PublicURL != "https://nimbus.example.test" {
		t.Fatalf("PublicURL = %q", cfg.PublicURL)
	}
	if cfg.ProviderURL != "https://sdk.nimbus.example.test" {
		t.Fatalf("ProviderURL = %q", cfg.ProviderURL)
	}
}
