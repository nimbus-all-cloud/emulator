package idpkit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNamedKits(t *testing.T) {
	for _, provider := range []string{"okta", "entra", "keycloak"} {
		kit, err := Build(Options{Provider: provider, Issuer: "https://idp.example/issuer", ClientID: "client", BaseURL: "https://nimbus.example"})
		if err != nil || kit.RedirectURL != "https://nimbus.example/api/v1/auth/oidc/callback" {
			t.Fatalf("%s kit=%+v err=%v", provider, kit, err)
		}
		env := kit.Env()
		if strings.Contains(strings.ToLower(env), "client_secret=replace") || !strings.Contains(env, "NIMBUS_OIDC_CLIENT_SECRET=\n") {
			t.Fatalf("kit writes a secret: %s", env)
		}
	}
}

func TestDiscoveryExactIssuerAndNoRedirect(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q}`,
			server.URL, server.URL+"/authorize", server.URL+"/token", server.URL+"/keys")
	}))
	defer server.Close()
	kit, err := Build(Options{Provider: "keycloak", Issuer: server.URL, ClientID: "nimbus", BaseURL: "http://127.0.0.1:1704"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckDiscovery(context.Background(), kit, server.Client()); err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", server.URL+"/other")
		w.WriteHeader(http.StatusFound)
	})
	if _, err := CheckDiscovery(context.Background(), kit, server.Client()); err == nil {
		t.Fatal("accepted redirect/non-200 discovery")
	}
}

func TestDiscoveryDoesNotForwardToRedirectTarget(t *testing.T) {
	called := false
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, sink.URL+"/discovery", http.StatusTemporaryRedirect)
	}))
	defer issuer.Close()
	kit, err := Build(Options{Provider: "keycloak", Issuer: issuer.URL, ClientID: "nimbus", BaseURL: "http://127.0.0.1:1704"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckDiscovery(context.Background(), kit, issuer.Client()); err == nil {
		t.Fatal("accepted redirected discovery")
	}
	if called {
		t.Fatal("OIDC discovery followed a redirect target")
	}
}

func TestKitRejectsUnsafeConfiguration(t *testing.T) {
	for _, options := range []Options{
		{Provider: "unknown", Issuer: "https://idp.example", ClientID: "x", BaseURL: "https://nimbus.example"},
		{Provider: "okta", Issuer: "http://idp.example", ClientID: "x", BaseURL: "https://nimbus.example"},
		{Provider: "entra", Issuer: "https://idp.example?x=1", ClientID: "x", BaseURL: "https://nimbus.example"},
	} {
		if _, err := Build(options); err == nil {
			t.Fatalf("accepted %+v", options)
		}
	}
}
