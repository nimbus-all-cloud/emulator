// Package marketplace exposes a vendor-curated view of the public Terraform
// Registry and validates selected modules against Nimbus without applying
// infrastructure. Registry content is untrusted input even when its publisher
// is allowlisted; callers must keep execution inside the runner's disposable,
// non-root workspace and must never add an apply path.
package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	RegistryBaseURL  = "https://registry.terraform.io/v1/modules"
	RegistryHost     = "registry.terraform.io"
	registryBodyMax  = 8 << 20
	registryPageSize = 100
	registryMaxItems = 1000
	defaultCacheTTL  = 15 * time.Minute
)

var (
	ErrInvalidAddress = errors.New("invalid Terraform module address")
	ErrNotOfficial    = errors.New("module publisher is not in the Nimbus official-publisher allowlist")
	ErrModuleNotFound = errors.New("Terraform module not found")
)

// publisherPolicies are deliberately stricter than Registry verified=true.
// Registry verification includes HashiCorp partners, while this marketplace
// promises cloud-vendor-controlled publishers only.
var publisherPolicies = map[string]struct {
	Namespaces map[string]bool
}{
	"aws": {
		Namespaces: map[string]bool{"aws-ia": true},
	},
	"azure": {
		Namespaces: map[string]bool{"azure": true},
	},
	"gcp": {
		Namespaces: map[string]bool{"googlecloudplatform": true, "terraform-google-modules": true},
	},
}

var providerSystems = map[string][]string{
	"aws":   {"aws"},
	"azure": {"azurerm", "azure"},
	"gcp":   {"google"},
}

// ModuleSummary is the safe subset of public Registry metadata rendered by
// the dashboard. SourceURL is informational; validation always uses Address.
type ModuleSummary struct {
	Address        string `json:"address"`
	RegistryURL    string `json:"registry_url,omitempty"`
	Namespace      string `json:"namespace"`
	Name           string `json:"name"`
	Provider       string `json:"provider"`
	System         string `json:"system"`
	Version        string `json:"version"`
	Description    string `json:"description,omitempty"`
	SourceURL      string `json:"source_url,omitempty"`
	PublishedAt    string `json:"published_at,omitempty"`
	Downloads      int64  `json:"downloads"`
	Verified       bool   `json:"verified"`
	Official       bool   `json:"official"`
	CatalogTrusted bool   `json:"catalog_trusted,omitempty"`
	CatalogID      string `json:"catalog_id,omitempty"`
}

type ModuleInput struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
	Default     string `json:"default,omitempty"`
	Required    bool   `json:"required"`
}

type ModuleResource struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type ModuleOutput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ProviderDependency struct {
	Name      string   `json:"name"`
	Namespace string   `json:"namespace,omitempty"`
	Source    string   `json:"source,omitempty"`
	Version   string   `json:"version,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
}

type ModuleDetail struct {
	ModuleSummary
	Versions             []string             `json:"versions"`
	Inputs               []ModuleInput        `json:"inputs"`
	Outputs              []ModuleOutput       `json:"outputs,omitempty"`
	Resources            []ModuleResource     `json:"resources"`
	ProviderDependencies []ProviderDependency `json:"provider_dependencies"`
	Documentation        *ModuleDocumentation `json:"documentation,omitempty"`
	LocalSource          string               `json:"-"`
	ExpectedDigest       string               `json:"-"`
}

type CatalogResult struct {
	Modules []ModuleSummary `json:"modules"`
	Total   int             `json:"total"`
	Limit   int             `json:"limit"`
	Offset  int             `json:"offset"`
	Stale   bool            `json:"stale"`
	Source  string          `json:"source"`
}

type Registry interface {
	List(context.Context, string, string, int, int) (CatalogResult, error)
	Detail(context.Context, string, string, string, string) (ModuleDetail, error)
	ResolveURL(context.Context, string) (ModuleDetail, error)
}

// ModuleReference is an exact or latest public Terraform Registry module URL.
// Only registry.terraform.io is accepted; arbitrary Git/VCS and private
// registry sources are deliberately outside the custom-module boundary.
type ModuleReference struct {
	Namespace string
	Name      string
	System    string
	Version   string
}

type cacheEntry struct {
	modules   []ModuleSummary
	fetchedAt time.Time
}

type RegistryClient struct {
	baseURL    string
	httpClient *http.Client
	cacheTTL   time.Duration
	logger     *slog.Logger
	now        func() time.Time

	mu    sync.Mutex
	cache map[string]cacheEntry
}

func NewRegistryClient(logger *slog.Logger) *RegistryClient {
	if logger == nil {
		logger = slog.Default()
	}
	return &RegistryClient{
		baseURL: RegistryBaseURL,
		httpClient: &http.Client{
			Timeout: 20 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many Registry redirects")
				}
				if !strings.EqualFold(req.URL.Scheme, "https") ||
					!strings.EqualFold(req.URL.Hostname(), RegistryHost) ||
					req.URL.Port() != "" || req.URL.User != nil {
					return fmt.Errorf("Registry redirect to untrusted URL %q", req.URL.Redacted())
				}
				return nil
			},
		},
		cacheTTL: defaultCacheTTL,
		logger:   logger,
		now:      time.Now,
		cache:    map[string]cacheEntry{},
	}
}

func normalizeProvider(provider string) (string, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	switch provider {
	case "", "all":
		return "", nil
	case "aws":
		return "aws", nil
	case "azure", "azurerm":
		return "azure", nil
	case "gcp", "google":
		return "gcp", nil
	default:
		return "", fmt.Errorf("%w: provider must be aws, azure, or gcp", ErrInvalidAddress)
	}
}

func officialPublisher(namespace, system string) (string, bool) {
	namespace = strings.ToLower(strings.TrimSpace(namespace))
	provider, supported := cloudProviderForSystem(system)
	if !supported {
		return "", false
	}
	policy := publisherPolicies[provider]
	if !policy.Namespaces[namespace] {
		return "", false
	}
	return provider, true
}

func cloudProviderForSystem(system string) (string, bool) {
	system = strings.ToLower(strings.TrimSpace(system))
	for provider, systems := range providerSystems {
		for _, candidate := range systems {
			if system == candidate {
				return provider, true
			}
		}
	}
	return "", false
}

func validSegment(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func validVersion(version string) bool {
	if version == "" || len(version) > 128 {
		return false
	}
	for _, r := range version {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || strings.ContainsRune(".-+_", r) {
			continue
		}
		return false
	}
	return true
}

func (c *RegistryClient) List(ctx context.Context, provider, query string, limit, offset int) (CatalogResult, error) {
	provider, err := normalizeProvider(provider)
	if err != nil {
		return CatalogResult{}, err
	}
	if limit <= 0 {
		limit = 24
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	providers := []string{"aws", "azure", "gcp"}
	if provider != "" {
		providers = []string{provider}
	}

	all := make([]ModuleSummary, 0, 200)
	stale := false
	for _, current := range providers {
		modules, usedStale, fetchErr := c.modulesForProvider(ctx, current)
		if fetchErr != nil {
			return CatalogResult{}, fetchErr
		}
		all = append(all, modules...)
		stale = stale || usedStale
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query != "" {
		filtered := all[:0]
		for _, module := range all {
			haystack := strings.ToLower(module.Namespace + " " + module.Name + " " + module.Description)
			if strings.Contains(haystack, query) {
				filtered = append(filtered, module)
			}
		}
		all = filtered
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Downloads != all[j].Downloads {
			return all[i].Downloads > all[j].Downloads
		}
		return all[i].Address < all[j].Address
	})
	total := len(all)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := append([]ModuleSummary(nil), all[offset:end]...)
	return CatalogResult{Modules: page, Total: total, Limit: limit, Offset: offset, Stale: stale, Source: RegistryBaseURL}, nil
}

func (c *RegistryClient) modulesForProvider(ctx context.Context, provider string) ([]ModuleSummary, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, exists := c.cache[provider]
	if exists && c.now().Sub(entry.fetchedAt) < c.cacheTTL {
		return append([]ModuleSummary(nil), entry.modules...), false, nil
	}
	modules, err := c.fetchProvider(ctx, provider)
	if err != nil {
		if exists && len(entry.modules) > 0 {
			c.logger.WarnContext(ctx, "marketplace: Registry refresh failed; serving stale catalog", "provider", provider, "err", err)
			return append([]ModuleSummary(nil), entry.modules...), true, nil
		}
		return nil, false, err
	}
	c.cache[provider] = cacheEntry{modules: modules, fetchedAt: c.now()}
	return append([]ModuleSummary(nil), modules...), false, nil
}

type registryListResponse struct {
	Meta struct {
		NextOffset *int `json:"next_offset"`
	} `json:"meta"`
	Modules []registryModule `json:"modules"`
}

type registryModule struct {
	Namespace   string   `json:"namespace"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Provider    string   `json:"provider"`
	Description string   `json:"description"`
	Source      string   `json:"source"`
	PublishedAt string   `json:"published_at"`
	Downloads   int64    `json:"downloads"`
	Verified    bool     `json:"verified"`
	Versions    []string `json:"versions"`
	Root        struct {
		Inputs               []ModuleInput        `json:"inputs"`
		Outputs              []ModuleOutput       `json:"outputs"`
		Resources            []ModuleResource     `json:"resources"`
		ProviderDependencies []ProviderDependency `json:"provider_dependencies"`
	} `json:"root"`
}

func (c *RegistryClient) fetchProvider(ctx context.Context, provider string) ([]ModuleSummary, error) {
	seen := map[string]bool{}
	modules := []ModuleSummary{}
	for _, system := range providerSystems[provider] {
		offset := 0
		for offset < registryMaxItems {
			query := url.Values{"provider": {system}, "verified": {"true"}, "limit": {fmt.Sprint(registryPageSize)}, "offset": {fmt.Sprint(offset)}}
			var response registryListResponse
			if err := c.getJSON(ctx, c.baseURL+"?"+query.Encode(), &response); err != nil {
				return nil, fmt.Errorf("Terraform Registry %s catalog: %w", system, err)
			}
			for _, raw := range response.Modules {
				logical, official := officialPublisher(raw.Namespace, raw.Provider)
				if !raw.Verified || !official || logical != provider ||
					!validSegment(raw.Namespace) || !validSegment(raw.Name) ||
					!validSegment(raw.Provider) || !validVersion(raw.Version) {
					continue
				}
				address := raw.Namespace + "/" + raw.Name + "/" + raw.Provider
				if seen[strings.ToLower(address)] {
					continue
				}
				seen[strings.ToLower(address)] = true
				modules = append(modules, ModuleSummary{
					Address: address, Namespace: raw.Namespace, Name: raw.Name,
					Provider: logical, System: raw.Provider, Version: raw.Version,
					RegistryURL: canonicalRegistryURL(raw.Namespace, raw.Name, raw.Provider, raw.Version),
					Description: raw.Description, SourceURL: safeSourceURL(raw.Source),
					PublishedAt: raw.PublishedAt, Downloads: raw.Downloads,
					Verified: true, Official: true,
				})
			}
			if response.Meta.NextOffset == nil || *response.Meta.NextOffset <= offset || len(response.Modules) == 0 {
				break
			}
			offset = *response.Meta.NextOffset
		}
	}
	return modules, nil
}

func (c *RegistryClient) Detail(ctx context.Context, namespace, name, system, version string) (ModuleDetail, error) {
	return c.detail(ctx, namespace, name, system, version, true)
}

// ResolveURL resolves a user-supplied public Registry page without applying
// the curated-publisher policy. The caller must enforce explicit trust
// acknowledgement before executing a detail whose Official flag is false.
func (c *RegistryClient) ResolveURL(ctx context.Context, rawURL string) (ModuleDetail, error) {
	reference, err := ParseRegistryModuleURL(rawURL)
	if err != nil {
		return ModuleDetail{}, err
	}
	return c.detail(ctx, reference.Namespace, reference.Name, reference.System, reference.Version, false)
}

// ParseRegistryModuleURL accepts browser module links in these forms:
//
//	https://registry.terraform.io/modules/<namespace>/<name>/<system>/latest
//	https://registry.terraform.io/modules/<namespace>/<name>/<system>/<version>
//
// Omitting the final segment also resolves latest. Browser tab/query state and
// fragments are ignored. Alternate ports, credentials, non-HTTPS schemes, and
// other hosts fail closed so pasted links cannot become an SSRF or arbitrary
// source primitive.
func ParseRegistryModuleURL(rawURL string) (ModuleReference, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") ||
		!strings.EqualFold(parsed.Hostname(), RegistryHost) || parsed.Port() != "" ||
		parsed.User != nil {
		return ModuleReference{}, fmt.Errorf("%w: enter an HTTPS module link from %s", ErrInvalidAddress, RegistryHost)
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) != 4 && len(segments) != 5 {
		return ModuleReference{}, fmt.Errorf("%w: expected /modules/<namespace>/<name>/<provider>[/<version>|latest]", ErrInvalidAddress)
	}
	if segments[0] != "modules" || !validSegment(segments[1]) || !validSegment(segments[2]) || !validSegment(segments[3]) {
		return ModuleReference{}, ErrInvalidAddress
	}
	if _, supported := cloudProviderForSystem(segments[3]); !supported {
		return ModuleReference{}, fmt.Errorf("%w: module provider must target AWS, Azure, or Google Cloud", ErrInvalidAddress)
	}
	reference := ModuleReference{Namespace: segments[1], Name: segments[2], System: segments[3]}
	if len(segments) == 5 && !strings.EqualFold(segments[4], "latest") {
		if !validVersion(segments[4]) {
			return ModuleReference{}, fmt.Errorf("%w: invalid module version", ErrInvalidAddress)
		}
		reference.Version = segments[4]
	}
	return reference, nil
}

func canonicalRegistryURL(namespace, name, system, version string) string {
	return "https://" + RegistryHost + "/modules/" + namespace + "/" + name + "/" + system + "/" + version
}

func (c *RegistryClient) detail(ctx context.Context, namespace, name, system, version string, requireOfficial bool) (ModuleDetail, error) {
	if !validSegment(namespace) || !validSegment(name) || !validSegment(system) {
		return ModuleDetail{}, ErrInvalidAddress
	}
	logical, supported := cloudProviderForSystem(system)
	if !supported {
		return ModuleDetail{}, fmt.Errorf("%w: module provider must target AWS, Azure, or Google Cloud", ErrInvalidAddress)
	}
	_, official := officialPublisher(namespace, system)
	if requireOfficial && !official {
		return ModuleDetail{}, ErrNotOfficial
	}
	path := c.baseURL + "/" + url.PathEscape(namespace) + "/" + url.PathEscape(name) + "/" + url.PathEscape(system)
	if version != "" {
		if !validVersion(version) {
			return ModuleDetail{}, fmt.Errorf("%w: invalid version", ErrInvalidAddress)
		}
		path += "/" + url.PathEscape(version)
	}
	var raw registryModule
	if err := c.getJSON(ctx, path, &raw); err != nil {
		return ModuleDetail{}, err
	}
	returnedProvider, returnedSupported := cloudProviderForSystem(raw.Provider)
	_, returnedOfficial := officialPublisher(raw.Namespace, raw.Provider)
	identityMatches := returnedSupported && returnedProvider == logical &&
		strings.EqualFold(raw.Namespace, namespace) && strings.EqualFold(raw.Name, name) && strings.EqualFold(raw.Provider, system)
	if !identityMatches || (requireOfficial && (!raw.Verified || !returnedOfficial)) {
		return ModuleDetail{}, ErrNotOfficial
	}
	if !validSegment(raw.Namespace) || !validSegment(raw.Name) || !validSegment(raw.Provider) || !validVersion(raw.Version) {
		return ModuleDetail{}, errors.New("Terraform Registry returned invalid module identity metadata")
	}
	if version != "" && raw.Version != version {
		return ModuleDetail{}, fmt.Errorf("Terraform Registry returned version %q for requested version %q", raw.Version, version)
	}
	versions := make([]string, 0, len(raw.Versions))
	seenVersions := map[string]bool{}
	for _, candidate := range raw.Versions {
		if validVersion(candidate) && !seenVersions[candidate] {
			versions = append(versions, candidate)
			seenVersions[candidate] = true
		}
	}
	for left, right := 0, len(versions)-1; left < right; left, right = left+1, right-1 {
		versions[left], versions[right] = versions[right], versions[left]
	}
	detail := ModuleDetail{
		ModuleSummary: ModuleSummary{
			Address:   raw.Namespace + "/" + raw.Name + "/" + raw.Provider,
			Namespace: raw.Namespace, Name: raw.Name, Provider: logical,
			System: raw.Provider, Version: raw.Version, Description: raw.Description,
			RegistryURL: canonicalRegistryURL(raw.Namespace, raw.Name, raw.Provider, raw.Version),
			SourceURL:   safeSourceURL(raw.Source), PublishedAt: raw.PublishedAt, Downloads: raw.Downloads,
			Verified: raw.Verified, Official: raw.Verified && returnedOfficial,
		},
		Versions:             versions,
		Inputs:               append([]ModuleInput(nil), raw.Root.Inputs...),
		Outputs:              append([]ModuleOutput(nil), raw.Root.Outputs...),
		Resources:            append([]ModuleResource(nil), raw.Root.Resources...),
		ProviderDependencies: append([]ProviderDependency(nil), raw.Root.ProviderDependencies...),
	}
	doc := GenerateTerraformDocs(ctx, detail)
	detail.Documentation = &doc
	if detail.Version == "" {
		detail.Version = version
	}
	return detail, nil
}

func safeSourceURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	return parsed.String()
}

func (c *RegistryClient) getJSON(ctx context.Context, endpoint string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Nimbus/1.0 module-marketplace")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrModuleNotFound
	}
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("Registry returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, registryBodyMax+1))
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode Registry response: %w", err)
	}
	return nil
}
