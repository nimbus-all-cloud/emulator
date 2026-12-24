package marketplace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const maxProviderLockBytes = 1 << 20

type LockedProviderEvidence struct {
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	Checksums []string `json:"checksums"`
}

type ProviderResolutionEvidence struct {
	Source          string                   `json:"source"`
	Reproducibility string                   `json:"reproducibility"`
	MirrorType      string                   `json:"mirror_type,omitempty"`
	LockDigest      string                   `json:"lock_digest,omitempty"`
	LockedProviders []LockedProviderEvidence `json:"locked_providers,omitempty"`
	Enforcement     string                   `json:"enforcement"`
}

type providerConfiguration struct {
	evidence         ProviderResolutionEvidence
	cliConfig        string
	lock             []byte
	filesystemMirror string
	privatePaths     []string
}

func (c providerConfiguration) redactPaths(output string) string {
	for _, path := range c.privatePaths {
		output = strings.ReplaceAll(output, path, "[REDACTED]")
		output = strings.ReplaceAll(output, (&url.URL{Scheme: "file", Path: path}).String(), "[REDACTED]")
	}
	return output
}

func configuredProviderResolution() (providerConfiguration, error) {
	configuration := providerConfiguration{evidence: ProviderResolutionEvidence{
		Source: "public_registry", Reproducibility: "disabled", Enforcement: "unenforced",
	}}
	mirror := strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_PROVIDER_MIRROR"))
	lockPath := strings.TrimSpace(os.Getenv("NIMBUS_MARKETPLACE_PROVIDER_LOCK"))
	if mirror == "" {
		if lockPath != "" {
			return configuration, errors.New("NIMBUS_MARKETPLACE_PROVIDER_LOCK requires NIMBUS_MARKETPLACE_PROVIDER_MIRROR")
		}
		return configuration, nil
	}
	configuration.evidence.Source = "configured_mirror"
	configuration.evidence.Reproducibility = "enabled"
	configuration.evidence.Enforcement = "mirror-only+readonly-lockfile"
	if lockPath == "" {
		return configuration, errors.New("NIMBUS_MARKETPLACE_PROVIDER_LOCK is required when a provider mirror is configured")
	}

	parsed, err := url.Parse(mirror)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return configuration, errors.New("provider mirror must not contain user information, query, fragment, or opaque data")
	}
	switch parsed.Scheme {
	case "https":
		if parsed.Host == "" {
			return configuration, errors.New("provider network mirror must be an absolute HTTPS URL")
		}
		policy := &egressPolicy{rules: map[string]egressRule{}}
		if err := policy.addEndpoint(mirror, false); err != nil {
			return configuration, fmt.Errorf("unsafe provider network mirror: %w", err)
		}
		configuration.evidence.MirrorType = "network"
		configuration.cliConfig = providerCLIConfig("network_mirror", "url", mirror)
	case "file":
		if parsed.Host != "" || !filepath.IsAbs(parsed.Path) {
			return configuration, errors.New("provider filesystem mirror must be an absolute file:// URL without a host")
		}
		path := filepath.Clean(parsed.Path)
		if path != parsed.Path || path == string(filepath.Separator) {
			return configuration, errors.New("provider filesystem mirror path must be clean and identify a mounted directory")
		}
		if err := requireUnsymlinkedPath(path, true); err != nil {
			return configuration, err
		}
		configuration.evidence.MirrorType = "filesystem"
		configuration.filesystemMirror = path
		configuration.privatePaths = append(configuration.privatePaths, path)
		configuration.cliConfig = providerCLIConfig("filesystem_mirror", "path", path)
	default:
		return configuration, errors.New("provider mirror must use an absolute https:// or file:// URL")
	}

	configuration.privatePaths = append(configuration.privatePaths, lockPath)
	lock, digest, err := readProviderLock(lockPath)
	if err != nil {
		return configuration, err
	}
	configuration.lock = lock
	configuration.evidence.LockDigest = digest
	configuration.evidence.LockedProviders = parseLockedProviders(lock)
	return configuration, nil
}

func providerCLIConfig(method, attribute, value string) string {
	return "provider_installation {\n  " + method + " {\n    " + attribute + " = " + strconv.Quote(value) + "\n  }\n}\n"
}

func requireUnsymlinkedPath(path string, wantDirectory bool) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return errors.New("operator provider path is missing, unreadable, or contains symlinks")
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || (wantDirectory && !info.IsDir()) || (!wantDirectory && !info.Mode().IsRegular()) {
		return errors.New("operator provider path must be an existing non-symlink " + map[bool]string{true: "directory", false: "regular file"}[wantDirectory])
	}
	return nil
}

func readProviderLock(path string) ([]byte, string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, "", errors.New("NIMBUS_MARKETPLACE_PROVIDER_LOCK must be a clean absolute operator path")
	}
	if err := requireUnsymlinkedPath(path, false); err != nil {
		return nil, "", errors.New("NIMBUS_MARKETPLACE_PROVIDER_LOCK must be a readable non-symlink regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, "", errors.New("NIMBUS_MARKETPLACE_PROVIDER_LOCK is not readable")
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return nil, "", errors.New("NIMBUS_MARKETPLACE_PROVIDER_LOCK is not a readable regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxProviderLockBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxProviderLockBytes {
		return nil, "", errors.New("NIMBUS_MARKETPLACE_PROVIDER_LOCK must contain between 1 byte and 1 MiB of readable data")
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) {
		return nil, "", errors.New("NIMBUS_MARKETPLACE_PROVIDER_LOCK changed while being read")
	}
	digest := sha256.Sum256(data)
	return data, "sha256:" + hex.EncodeToString(digest[:]), nil
}

var (
	lockProviderBlockPattern = regexp.MustCompile(`(?ms)^provider[ \t]+"([^"\r\n]+)"[ \t]*\{[ \t]*\r?\n(.*?)^\}`)
	lockVersionPattern       = regexp.MustCompile(`(?m)^[ \t]*version[ \t]*=[ \t]*"([^"\r\n]+)"[ \t]*\r?$`)
	lockHashesPattern        = regexp.MustCompile(`(?ms)^[ \t]*hashes[ \t]*=[ \t]*\[(.*?)^[ \t]*\]`)
	quotedLockValuePattern   = regexp.MustCompile(`"([^"\r\n]+)"`)
)

func parseLockedProviders(data []byte) []LockedProviderEvidence {
	providers := []LockedProviderEvidence{}
	for _, block := range lockProviderBlockPattern.FindAllSubmatch(data, -1) {
		name := string(block[1])
		version := lockVersionPattern.FindSubmatch(block[2])
		if version == nil || !safeLockEvidence(name) || !safeLockEvidence(string(version[1])) {
			continue
		}
		provider := LockedProviderEvidence{Name: name, Version: string(version[1]), Checksums: []string{}}
		if hashes := lockHashesPattern.FindSubmatch(block[2]); hashes != nil {
			for _, checksum := range quotedLockValuePattern.FindAllSubmatch(hashes[1], -1) {
				value := string(checksum[1])
				if safeLockEvidence(value) && (strings.HasPrefix(value, "h1:") || strings.HasPrefix(value, "zh:")) {
					provider.Checksums = append(provider.Checksums, value)
				}
			}
		}
		sort.Strings(provider.Checksums)
		providers = append(providers, provider)
	}
	sort.Slice(providers, func(i, j int) bool { return providers[i].Name < providers[j].Name })
	return providers
}

func safeLockEvidence(value string) bool {
	if value == "" || len(value) > 512 {
		return false
	}
	for _, char := range value {
		if char < 32 || char == 127 {
			return false
		}
	}
	return true
}

func (c providerConfiguration) apply(workdir string) ([]string, error) {
	if c.evidence.Reproducibility != "enabled" {
		return nil, nil
	}
	configPath := filepath.Join(workdir, "provider-mirror.tfrc")
	if err := os.WriteFile(configPath, []byte(c.cliConfig), 0o600); err != nil {
		return nil, errors.New("write provider mirror CLI configuration")
	}
	if err := os.WriteFile(filepath.Join(workdir, ".terraform.lock.hcl"), c.lock, 0o600); err != nil {
		return nil, errors.New("copy operator provider lock into disposable workspace")
	}
	environment := []string{"TF_CLI_CONFIG_FILE=" + configPath}
	if c.filesystemMirror != "" {
		environment = append(environment, "NIMBUS_MARKETPLACE_PROVIDER_MIRROR="+(&url.URL{Scheme: "file", Path: c.filesystemMirror}).String())
	}
	return environment, nil
}
