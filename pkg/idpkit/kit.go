// Package idpkit creates reviewed deployment templates for Nimbus's tested
// OIDC contract. It never accepts or writes a client secret.
package idpkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Options struct {
	Provider string
	Issuer   string
	ClientID string
	BaseURL  string
}

type Kit struct {
	Provider    string   `json:"provider"`
	Issuer      string   `json:"issuer"`
	ClientID    string   `json:"client_id"`
	RedirectURL string   `json:"redirect_url"`
	Checklist   []string `json:"checklist"`
}

func Build(options Options) (Kit, error) {
	provider := strings.ToLower(strings.TrimSpace(options.Provider))
	var checklist []string
	switch provider {
	case "okta":
		checklist = []string{"Create an OIDC Web Application with Authorization Code enabled.", "Register the exact sign-in redirect URI below and assign users/groups.", "Add a groups claim to the ID token when Nimbus group mappings are used."}
	case "entra":
		checklist = []string{"Create a Microsoft Entra Web app registration for one tenant.", "Register the exact Web redirect URI below and create a client secret in the secret store.", "Add the groups ID-token claim when Nimbus group mappings are used; map immutable group IDs."}
	case "keycloak":
		checklist = []string{"Create a confidential OpenID Connect client with Standard Flow enabled.", "Set the exact valid redirect URI below and store the client secret separately.", "Add a groups mapper to the ID token when Nimbus group mappings are used."}
	default:
		return Kit{}, errors.New("provider must be okta, entra, or keycloak")
	}
	issuer, err := safeURL(options.Issuer, true)
	if err != nil {
		return Kit{}, fmt.Errorf("issuer: %w", err)
	}
	base, err := safeURL(options.BaseURL, true)
	if err != nil {
		return Kit{}, fmt.Errorf("base URL: %w", err)
	}
	clientID := strings.TrimSpace(options.ClientID)
	if clientID == "" || len(clientID) > 512 || strings.ContainsAny(clientID, "\x00\r\n") {
		return Kit{}, errors.New("client ID is required and must be a single line")
	}
	return Kit{Provider: provider, Issuer: strings.TrimRight(issuer.String(), "/"), ClientID: clientID,
		RedirectURL: strings.TrimRight(base.String(), "/") + "/api/v1/auth/oidc/callback", Checklist: checklist}, nil
}

func safeURL(raw string, allowLoopbackHTTP bool) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" || parsed.Opaque != "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, errors.New("must be an absolute URL without userinfo, query, or fragment")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "https" && !(allowLoopbackHTTP && parsed.Scheme == "http" && isLoopback(parsed.Hostname())) {
		return nil, errors.New("must use HTTPS (loopback HTTP is allowed for local testing)")
	}
	return parsed, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (kit Kit) Env() string {
	var output strings.Builder
	fmt.Fprintf(&output, "# Nimbus %s OIDC adoption kit. Keep the client secret in your secret store.\n", kit.Provider)
	for _, step := range kit.Checklist {
		fmt.Fprintf(&output, "# - %s\n", step)
	}
	fmt.Fprintf(&output, "# IdP redirect URI: %s\n", kit.RedirectURL)
	fmt.Fprintln(&output, "NIMBUS_AUTH=1")
	fmt.Fprintf(&output, "NIMBUS_OIDC_ISSUER=%s\n", kit.Issuer)
	fmt.Fprintf(&output, "NIMBUS_OIDC_CLIENT_ID=%s\n", kit.ClientID)
	fmt.Fprintln(&output, "NIMBUS_OIDC_CLIENT_SECRET=")
	fmt.Fprintf(&output, "NIMBUS_OIDC_REDIRECT_URL=%s\n", kit.RedirectURL)
	return output.String()
}

type Discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

func CheckDiscovery(ctx context.Context, kit Kit, client *http.Client) (Discovery, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	safeClient := *client
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("OIDC discovery redirects are disabled")
	}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, kit.Issuer+"/.well-known/openid-configuration", nil)
	response, err := safeClient.Do(request)
	if err != nil {
		return Discovery{}, fmt.Errorf("fetch discovery: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Discovery{}, fmt.Errorf("discovery returned HTTP %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return Discovery{}, errors.New("discovery document is unreadable or exceeds 1 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var discovery Discovery
	if err := decoder.Decode(&discovery); err != nil {
		return Discovery{}, errors.New("discovery document is invalid JSON")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return Discovery{}, errors.New("discovery document contains trailing data")
	}
	if strings.TrimRight(discovery.Issuer, "/") != kit.Issuer {
		return Discovery{}, errors.New("discovery issuer does not exactly match the configured issuer")
	}
	for name, rawURL := range map[string]string{"authorization_endpoint": discovery.AuthorizationEndpoint, "token_endpoint": discovery.TokenEndpoint, "jwks_uri": discovery.JWKSURI} {
		if _, err := safeURL(rawURL, isLoopbackURL(kit.Issuer)); err != nil {
			return Discovery{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	return discovery, nil
}

func isLoopbackURL(raw string) bool {
	parsed, _ := url.Parse(raw)
	return parsed != nil && isLoopback(parsed.Hostname())
}
