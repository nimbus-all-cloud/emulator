package marketplace

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	SignedCatalogFormat = "nimbus-marketplace-catalog-v1"
	maxCatalogBytes     = 16 << 20
	maxCatalogModules   = 1_000
)

type CatalogModule struct {
	Module    ModuleDetail `json:"module"`
	SourceDir string       `json:"source_dir"`
	Digest    string       `json:"digest,omitempty"`
}

type CatalogPayload struct {
	Format      string          `json:"format"`
	CatalogID   string          `json:"catalog_id"`
	GeneratedAt string          `json:"generated_at"`
	ExpiresAt   string          `json:"expires_at"`
	Modules     []CatalogModule `json:"modules"`
}

type SignedCatalog struct {
	Payload   CatalogPayload `json:"payload"`
	Algorithm string         `json:"algorithm"`
	KeyID     string         `json:"key_id"`
	Signature string         `json:"signature"`
}

func CatalogKeyID(public ed25519.PublicKey) string {
	digest := sha256.Sum256(public)
	return hex.EncodeToString(digest[:8])
}

func catalogPayloadBytes(payload CatalogPayload) ([]byte, error) {
	return json.Marshal(payload)
}

func ParseCatalogPublicKey(reference string) (ed25519.PublicKey, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return nil, errors.New("signed marketplace catalog requires a trusted public key")
	}
	if info, err := os.Stat(reference); err == nil && !info.IsDir() {
		raw, err := os.ReadFile(filepath.Clean(reference))
		if err != nil {
			return nil, err
		}
		reference = strings.TrimSpace(string(raw))
	}
	reference = strings.TrimPrefix(reference, "ed25519:")
	decoded, err := base64.StdEncoding.DecodeString(reference)
	if err != nil || len(decoded) != ed25519.PublicKeySize {
		return nil, errors.New("catalog public key must be a base64 ed25519 public key or readable key file")
	}
	return ed25519.PublicKey(decoded), nil
}

// SignCatalog hashes every source tree before signing. Source paths are
// relative to baseDir, so a catalog directory can be mounted and verified as
// one self-contained offline unit.
func SignCatalog(private ed25519.PrivateKey, payload CatalogPayload, baseDir string, now time.Time) ([]byte, error) {
	if len(private) != ed25519.PrivateKeySize {
		return nil, errors.New("catalog signing requires an ed25519 private key")
	}
	if payload.Format == "" {
		payload.Format = SignedCatalogFormat
	}
	if payload.GeneratedAt == "" {
		payload.GeneratedAt = now.UTC().Format(time.RFC3339)
	}
	if err := prepareCatalogModules(&payload, baseDir); err != nil {
		return nil, err
	}
	if err := validateCatalogPayload(payload, baseDir, now, false); err != nil {
		return nil, err
	}
	canonical, err := catalogPayloadBytes(payload)
	if err != nil {
		return nil, err
	}
	public := private.Public().(ed25519.PublicKey)
	document := SignedCatalog{
		Payload: payload, Algorithm: "ed25519-json-v1", KeyID: CatalogKeyID(public),
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(private, canonical)),
	}
	return json.MarshalIndent(document, "", "  ")
}

func prepareCatalogModules(payload *CatalogPayload, baseDir string) error {
	for index := range payload.Modules {
		source, err := resolveCatalogSource(baseDir, payload.Modules[index].SourceDir)
		if err != nil {
			return fmt.Errorf("modules[%d]: %w", index, err)
		}
		digest, err := canonicalTreeDigest(source)
		if err != nil {
			return fmt.Errorf("modules[%d]: %w", index, err)
		}
		if existing := payload.Modules[index].Digest; existing != "" && existing != digest {
			return fmt.Errorf("modules[%d]: configured digest does not match source", index)
		}
		payload.Modules[index].Digest = digest
	}
	return nil
}

func LoadSignedCatalog(path string, public ed25519.PublicKey, now time.Time) (*SignedCatalog, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxCatalogBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read signed marketplace catalog: %w", err)
	}
	if len(raw) > maxCatalogBytes {
		return nil, errors.New("signed marketplace catalog exceeds 16 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var document SignedCatalog
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("decode signed marketplace catalog: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("signed marketplace catalog must contain one JSON document")
	}
	if document.Algorithm != "ed25519-json-v1" || document.KeyID != CatalogKeyID(public) {
		return nil, errors.New("signed marketplace catalog key metadata is invalid")
	}
	canonical, err := catalogPayloadBytes(document.Payload)
	if err != nil {
		return nil, err
	}
	signature, err := base64.StdEncoding.DecodeString(document.Signature)
	if err != nil || !ed25519.Verify(public, canonical, signature) {
		return nil, errors.New("signed marketplace catalog signature does not verify")
	}
	baseDir := filepath.Dir(path)
	if err := validateCatalogPayload(document.Payload, baseDir, now, true); err != nil {
		return nil, err
	}
	return &document, nil
}

func validateCatalogPayload(payload CatalogPayload, baseDir string, now time.Time, verifyDigest bool) error {
	if payload.Format != SignedCatalogFormat {
		return fmt.Errorf("catalog format must be %q", SignedCatalogFormat)
	}
	if !validSegment(payload.CatalogID) {
		return errors.New("catalog_id must be a safe non-empty identifier")
	}
	generated, err := time.Parse(time.RFC3339, payload.GeneratedAt)
	if err != nil || generated.After(now.Add(5*time.Minute)) {
		return errors.New("catalog generated_at is invalid or in the future")
	}
	expires, err := time.Parse(time.RFC3339, payload.ExpiresAt)
	if err != nil || !expires.After(now) {
		return errors.New("signed marketplace catalog is expired or has invalid expires_at")
	}
	if len(payload.Modules) == 0 || len(payload.Modules) > maxCatalogModules {
		return fmt.Errorf("catalog must contain 1-%d modules", maxCatalogModules)
	}
	seen := map[string]bool{}
	for index, entry := range payload.Modules {
		detail := entry.Module
		if !validSegment(detail.Namespace) || !validSegment(detail.Name) || !validSegment(detail.System) || !validVersion(detail.Version) {
			return fmt.Errorf("modules[%d] has invalid identity", index)
		}
		logical, supported := cloudProviderForSystem(detail.System)
		address := detail.Namespace + "/" + detail.Name + "/" + detail.System
		if !supported || (detail.Address != "" && !strings.EqualFold(detail.Address, address)) ||
			(detail.Provider != "" && detail.Provider != logical) {
			return fmt.Errorf("modules[%d] identity/provider is inconsistent", index)
		}
		key := strings.ToLower(address + "@" + detail.Version)
		if seen[key] {
			return fmt.Errorf("modules[%d] duplicates %s", index, key)
		}
		seen[key] = true
		digestBytes, digestErr := hex.DecodeString(strings.TrimPrefix(entry.Digest, "sha256:"))
		if !strings.HasPrefix(entry.Digest, "sha256:") || len(digestBytes) != sha256.Size || digestErr != nil {
			return fmt.Errorf("modules[%d] has invalid sha256-tree-v1 digest", index)
		}
		source, err := resolveCatalogSource(baseDir, entry.SourceDir)
		if err != nil {
			return fmt.Errorf("modules[%d]: %w", index, err)
		}
		if verifyDigest {
			actual, err := canonicalTreeDigest(source)
			if err != nil {
				return fmt.Errorf("modules[%d]: %w", index, err)
			}
			if actual != entry.Digest {
				return fmt.Errorf("modules[%d] source digest does not match signed catalog", index)
			}
		}
	}
	return nil
}

func resolveCatalogSource(baseDir, source string) (string, error) {
	if source == "" || source == "." || filepath.IsAbs(source) || filepath.Clean(source) != source {
		return "", errors.New("source_dir must be a clean relative directory")
	}
	joined := filepath.Join(baseDir, source)
	resolvedBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve catalog directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", fmt.Errorf("resolve source_dir: %w", err)
	}
	relative, err := filepath.Rel(resolvedBase, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("source_dir escapes the catalog directory")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", errors.New("source_dir is not a readable directory")
	}
	return resolved, nil
}

type signedRegistry struct {
	live      Registry
	catalogID string
	modules   []ModuleDetail
	offline   bool
}

func registryFromEnv(logger *slog.Logger) (Registry, error) {
	live := Registry(NewRegistryClient(logger))
	path := strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_CATALOG_FILE"))
	inlinePublicKey := strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY"))
	publicKeyFile := strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY_FILE"))
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_CATALOG_MODE")))
	if mode == "" {
		mode = "merge"
	}
	if mode != "merge" && mode != "offline" {
		return nil, errors.New("NIMBUS_MARKETPLACE_CATALOG_MODE must be merge or offline")
	}
	if inlinePublicKey != "" && publicKeyFile != "" {
		return nil, errors.New("NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY and NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY_FILE are mutually exclusive")
	}
	if path == "" {
		if inlinePublicKey != "" || publicKeyFile != "" {
			return nil, errors.New("marketplace catalog public key requires NIMBUS_MARKETPLACE_CATALOG_FILE")
		}
		if mode == "offline" {
			return nil, errors.New("NIMBUS_MARKETPLACE_CATALOG_MODE=offline requires a signed catalog file and public key")
		}
		return live, nil
	}
	publicRef := inlinePublicKey
	if publicRef == "" {
		publicRef = publicKeyFile
	}
	public, err := ParseCatalogPublicKey(publicRef)
	if err != nil {
		return nil, err
	}
	document, err := LoadSignedCatalog(path, public, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	baseDir := filepath.Dir(path)
	modules := make([]ModuleDetail, 0, len(document.Payload.Modules))
	for _, entry := range document.Payload.Modules {
		detail := entry.Module
		detail.Address = detail.Namespace + "/" + detail.Name + "/" + detail.System
		detail.Provider, _ = cloudProviderForSystem(detail.System)
		detail.Official = false
		detail.Verified = false
		detail.CatalogTrusted = true
		detail.CatalogID = document.Payload.CatalogID
		detail.LocalSource, _ = resolveCatalogSource(baseDir, entry.SourceDir)
		detail.ExpectedDigest = entry.Digest
		if len(detail.Versions) == 0 {
			detail.Versions = []string{detail.Version}
		}
		modules = append(modules, detail)
	}
	sort.SliceStable(modules, func(i, j int) bool {
		left, right := strings.ToLower(modules[i].Address), strings.ToLower(modules[j].Address)
		if left == right {
			return modules[i].Version > modules[j].Version
		}
		return left < right
	})
	logger.Info("loaded signed Terraform module catalog", "catalog_id", document.Payload.CatalogID, "modules", len(modules), "mode", mode)
	return &signedRegistry{live: live, catalogID: document.Payload.CatalogID, modules: modules, offline: mode == "offline"}, nil
}

func (registry *signedRegistry) List(ctx context.Context, provider, query string, limit, offset int) (CatalogResult, error) {
	provider, err := normalizeProvider(provider)
	if err != nil {
		return CatalogResult{}, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	all := make([]ModuleSummary, 0, len(registry.modules))
	seen := map[string]bool{}
	for _, detail := range registry.modules {
		key := strings.ToLower(detail.Address)
		if seen[key] || (provider != "" && detail.Provider != provider) ||
			(query != "" && !strings.Contains(strings.ToLower(detail.Address+" "+detail.Description), query)) {
			continue
		}
		seen[key] = true
		all = append(all, detail.ModuleSummary)
	}
	stale := false
	if !registry.offline {
		live, liveErr := registry.live.List(ctx, provider, query, registryMaxItems, 0)
		if liveErr != nil {
			if len(all) == 0 {
				return CatalogResult{}, liveErr
			}
			stale = true
		} else {
			stale = live.Stale
			for _, module := range live.Modules {
				key := strings.ToLower(module.Address)
				if !seen[key] {
					seen[key] = true
					all = append(all, module)
				}
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return strings.ToLower(all[i].Address) < strings.ToLower(all[j].Address) })
	if limit <= 0 {
		limit = 24
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	total := len(all)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	source := "signed:" + registry.catalogID
	if !registry.offline {
		source = RegistryBaseURL + "+signed:" + registry.catalogID
	}
	return CatalogResult{Modules: all[offset:end], Total: total, Limit: limit, Offset: offset, Stale: stale, Source: source}, nil
}

func (registry *signedRegistry) Detail(ctx context.Context, namespace, name, system, version string) (ModuleDetail, error) {
	matches := []ModuleDetail{}
	for _, detail := range registry.modules {
		if strings.EqualFold(detail.Namespace, namespace) && strings.EqualFold(detail.Name, name) && strings.EqualFold(detail.System, system) {
			matches = append(matches, detail)
		}
	}
	if len(matches) > 0 {
		versions := make([]string, 0, len(matches))
		for _, detail := range matches {
			versions = append(versions, detail.Version)
			if version != "" && detail.Version == version {
				detail.Versions = versionsForDetails(matches)
				if detail.Documentation == nil {
					doc := GenerateTerraformDocs(ctx, detail)
					detail.Documentation = &doc
				}
				return detail, nil
			}
		}
		if version == "" {
			res := matches[0]
			res.Versions = versionsForDetails(matches)
			if res.Documentation == nil {
				doc := GenerateTerraformDocs(ctx, res)
				res.Documentation = &doc
			}
			return res, nil
		}
		return ModuleDetail{}, ErrModuleNotFound
	}
	if registry.offline {
		return ModuleDetail{}, ErrModuleNotFound
	}
	return registry.live.Detail(ctx, namespace, name, system, version)
}

func versionsForDetails(details []ModuleDetail) []string {
	versions := make([]string, 0, len(details))
	for _, detail := range details {
		versions = append(versions, detail.Version)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(versions)))
	return versions
}

func (registry *signedRegistry) ResolveURL(ctx context.Context, rawURL string) (ModuleDetail, error) {
	if registry.offline {
		return ModuleDetail{}, errors.New("public Registry links are unavailable in signed offline catalog mode")
	}
	return registry.live.ResolveURL(ctx, rawURL)
}
