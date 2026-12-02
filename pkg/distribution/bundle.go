// Package distribution creates and verifies deterministic, signed Nimbus
// offline-delivery bundles. Verification is local-only: no registry, key
// server, timestamp service, or transparency log is contacted.
package distribution

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1" // SPDX package verification code is defined in terms of SHA-1.
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	Format                = "nimbus-airgap-v1"
	ManifestName          = "manifest.json"
	ChecksumsName         = "SHA256SUMS"
	SignatureName         = "SHA256SUMS.sig"
	PublicKeyName         = "BUNDLE-PUBLIC-KEY"
	SBOMName              = "sbom.spdx.json"
	ProvenanceName        = "provenance.intoto.json"
	maxMetadataSize int64 = 8 << 20
)

// This key is intentionally separate from the license-signing key. Its
// matching private key belongs in the release HSM/secrets manager, never the
// repository. `nimbus bundle verify` accepts --public-key for rotations and
// privately signed customer bundles.
const vendorPublicKeyB64 = "u9Ia31e3Hd1Xo17gVuuZAGq/znxSdwYrTxj+c1pkpts="

// VendorPublicKey returns the trusted distribution key compiled into Nimbus.
func VendorPublicKey() ed25519.PublicKey {
	raw, err := base64.StdEncoding.DecodeString(vendorPublicKeyB64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		panic("distribution: invalid embedded public key")
	}
	return ed25519.PublicKey(raw)
}

// KeyID is the first 128 bits of a public key's SHA-256 digest.
func KeyID(public ed25519.PublicKey) string {
	digest := sha256.Sum256(public)
	return hex.EncodeToString(digest[:16])
}

// GenerateKeyPair creates a distribution signing keypair.
func GenerateKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// ArtifactInput maps one regular local file to a safe path under artifacts/.
type ArtifactInput struct {
	Source    string
	Path      string
	Kind      string
	MediaType string
}

// Artifact is the signed inventory entry for a delivered file.
type Artifact struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	SHA1      string `json:"sha1"`
}

// Manifest is the canonical offline bundle inventory.
type Manifest struct {
	Format        string       `json:"format"`
	NimbusVersion string       `json:"nimbus_version"`
	CreatedAt     string       `json:"created_at"`
	Platforms     []string     `json:"platforms"`
	Images        []string     `json:"images"`
	Artifacts     []Artifact   `json:"artifacts"`
	Generated     []string     `json:"generated"`
	Verification  Verification `json:"verification"`
}

// Verification documents how the archive is authenticated.
type Verification struct {
	Algorithm     string `json:"algorithm"`
	KeyID         string `json:"key_id"`
	ChecksumsPath string `json:"checksums_path"`
	SignaturePath string `json:"signature_path"`
}

// CreateConfig controls deterministic bundle creation.
type CreateConfig struct {
	Output     string
	Version    string
	CreatedAt  time.Time
	Platforms  []string
	Images     []string
	Artifacts  []ArtifactInput
	PrivateKey ed25519.PrivateKey
}

type preparedArtifact struct {
	Artifact
	source string
}

func cleanArtifactPath(name string) (string, error) {
	name = strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	clean := path.Clean(name)
	if clean == "." || clean == "artifacts" || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || !strings.HasPrefix(clean, "artifacts/") {
		return "", fmt.Errorf("artifact path %q must be a relative path below artifacts/", name)
	}
	return clean, nil
}

func hashFile(name string) (string, string, int64, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", "", 0, err
	}
	defer file.Close()
	secureHash, spdxHash := sha256.New(), sha1.New()
	size, err := io.Copy(io.MultiWriter(secureHash, spdxHash), file)
	if err != nil {
		return "", "", 0, err
	}
	return hex.EncodeToString(secureHash.Sum(nil)), hex.EncodeToString(spdxHash.Sum(nil)), size, nil
}

func mediaType(name string) string {
	switch {
	case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"):
		return "application/gzip"
	case strings.HasSuffix(name, ".tar"):
		return "application/x-tar"
	case strings.HasSuffix(name, ".json"):
		return "application/json"
	case strings.HasSuffix(name, ".yaml"), strings.HasSuffix(name, ".yml"):
		return "application/yaml"
	case strings.HasSuffix(name, ".md"), strings.HasSuffix(name, ".txt"):
		return "text/plain"
	default:
		return "application/octet-stream"
	}
}

func artifactKind(name string) string {
	switch {
	case strings.HasPrefix(name, "artifacts/bin/"):
		return "executable"
	case strings.HasPrefix(name, "artifacts/images/"):
		return "oci-image-archive"
	case strings.HasPrefix(name, "artifacts/charts/"):
		return "helm-chart"
	case strings.HasPrefix(name, "artifacts/docs/"):
		return "documentation"
	case strings.HasPrefix(name, "artifacts/licenses/"):
		return "license"
	case strings.HasPrefix(name, "artifacts/install/"):
		return "installer"
	default:
		return "artifact"
	}
}

func prepareArtifacts(inputs []ArtifactInput) ([]preparedArtifact, error) {
	if len(inputs) == 0 {
		return nil, errors.New("at least one artifact is required")
	}
	seen := map[string]bool{}
	prepared := make([]preparedArtifact, 0, len(inputs))
	for _, input := range inputs {
		destination, err := cleanArtifactPath(input.Path)
		if err != nil {
			return nil, err
		}
		if seen[destination] {
			return nil, fmt.Errorf("duplicate artifact path %q", destination)
		}
		seen[destination] = true
		info, err := os.Lstat(input.Source)
		if err != nil {
			return nil, fmt.Errorf("artifact %s: %w", destination, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("artifact %s source must be a regular file", destination)
		}
		digest, legacyDigest, size, err := hashFile(input.Source)
		if err != nil {
			return nil, fmt.Errorf("artifact %s: %w", destination, err)
		}
		kind := strings.TrimSpace(input.Kind)
		if kind == "" {
			kind = artifactKind(destination)
		}
		media := strings.TrimSpace(input.MediaType)
		if media == "" {
			media = mediaType(destination)
		}
		prepared = append(prepared, preparedArtifact{Artifact: Artifact{
			Path: destination, Kind: kind, MediaType: media, Size: size, SHA256: digest, SHA1: legacyDigest,
		}, source: input.Source})
	}
	sort.Slice(prepared, func(i, j int) bool { return prepared[i].Path < prepared[j].Path })
	return prepared, nil
}

func normalizedStrings(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}

func jsonDocument(value any) ([]byte, error) {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

type spdxChecksum struct {
	Algorithm     string `json:"algorithm"`
	ChecksumValue string `json:"checksumValue"`
}

type spdxFile struct {
	FileName         string         `json:"fileName"`
	SPDXID           string         `json:"SPDXID"`
	Checksums        []spdxChecksum `json:"checksums"`
	LicenseConcluded string         `json:"licenseConcluded"`
	CopyrightText    string         `json:"copyrightText"`
}

func spdxDocument(manifest Manifest) ([]byte, error) {
	files := make([]spdxFile, 0, len(manifest.Artifacts))
	relationships := make([]map[string]string, 0, len(manifest.Artifacts)+1)
	sha1Digests := make([]string, 0, len(manifest.Artifacts))
	for index, artifact := range manifest.Artifacts {
		sha1Digests = append(sha1Digests, artifact.SHA1)
		id := "SPDXRef-File-" + strconv.Itoa(index+1)
		files = append(files, spdxFile{
			FileName: artifact.Path, SPDXID: id,
			Checksums:        []spdxChecksum{{Algorithm: "SHA256", ChecksumValue: artifact.SHA256}, {Algorithm: "SHA1", ChecksumValue: artifact.SHA1}},
			LicenseConcluded: "NOASSERTION", CopyrightText: "NOASSERTION",
		})
		relationships = append(relationships, map[string]string{
			"spdxElementId": "SPDXRef-Package-Nimbus-Airgap", "relationshipType": "CONTAINS", "relatedSpdxElement": id,
		})
	}
	sort.Strings(sha1Digests)
	verification := sha1.Sum([]byte(strings.Join(sha1Digests, "")))
	seed, _ := json.Marshal(struct {
		Version string
		Created string
		Files   []Artifact
	}{manifest.NimbusVersion, manifest.CreatedAt, manifest.Artifacts})
	namespaceDigest := sha256.Sum256(seed)
	document := map[string]any{
		"spdxVersion": "SPDX-2.3", "dataLicense": "CC0-1.0", "SPDXID": "SPDXRef-DOCUMENT",
		"name":              "Nimbus " + manifest.NimbusVersion + " air-gap bundle",
		"documentNamespace": "https://nimbus.dev/spdx/airgap/" + hex.EncodeToString(namespaceDigest[:]),
		"creationInfo": map[string]any{
			"created":  manifest.CreatedAt,
			"creators": []string{"Organization: Nimbus", "Tool: nimbus-bundle/" + manifest.NimbusVersion},
		},
		"packages": []map[string]any{{
			"name": "Nimbus air-gap bundle", "SPDXID": "SPDXRef-Package-Nimbus-Airgap",
			"versionInfo": manifest.NimbusVersion, "downloadLocation": "NOASSERTION", "filesAnalyzed": true,
			"licenseConcluded": "NOASSERTION", "licenseDeclared": "NOASSERTION", "copyrightText": "NOASSERTION",
			"packageVerificationCode": map[string]string{"packageVerificationCodeValue": hex.EncodeToString(verification[:])},
		}},
		"files": files,
		"relationships": append([]map[string]string{{
			"spdxElementId": "SPDXRef-DOCUMENT", "relationshipType": "DESCRIBES", "relatedSpdxElement": "SPDXRef-Package-Nimbus-Airgap",
		}}, relationships...),
	}
	return jsonDocument(document)
}

func provenanceDocument(manifest Manifest) ([]byte, error) {
	subjects := make([]map[string]any, 0, len(manifest.Artifacts))
	for _, artifact := range manifest.Artifacts {
		subjects = append(subjects, map[string]any{"name": artifact.Path, "digest": map[string]string{"sha256": artifact.SHA256}})
	}
	statement := map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       subjects,
		"predicateType": "https://slsa.dev/provenance/v1",
		"predicate": map[string]any{
			"buildDefinition": map[string]any{
				"buildType": "https://nimbus.dev/buildtypes/airgap/v1",
				"externalParameters": map[string]any{
					"nimbus_version": manifest.NimbusVersion, "platforms": manifest.Platforms, "images": manifest.Images,
				},
				"internalParameters": map[string]any{}, "resolvedDependencies": subjects,
			},
			"runDetails": map[string]any{
				"builder": map[string]string{"id": "https://nimbus.dev/tools/nimbus-bundle"},
				"metadata": map[string]any{"invocationId": manifest.Verification.KeyID + ":" + manifest.CreatedAt,
					"startedOn": manifest.CreatedAt, "finishedOn": manifest.CreatedAt},
			},
		},
	}
	return jsonDocument(statement)
}

func checksumLine(name string, data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]) + "  " + name + "\n"
}

func artifactChecksumLine(artifact Artifact) string {
	return artifact.SHA256 + "  " + artifact.Path + "\n"
}

func bundleEntryMode(name string) int64 {
	if strings.HasPrefix(name, "artifacts/bin/") ||
		(strings.HasPrefix(name, "artifacts/install/") && strings.HasSuffix(name, ".sh")) {
		return 0o755
	}
	return 0o644
}

func writeTarBytes(tw *tar.Writer, name string, data []byte, created time.Time) error {
	header := &tar.Header{Name: name, Mode: bundleEntryMode(name), Size: int64(len(data)), ModTime: created, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func writeTarFile(tw *tar.Writer, artifact preparedArtifact, created time.Time) error {
	header := &tar.Header{Name: artifact.Path, Mode: bundleEntryMode(artifact.Path), Size: artifact.Size, ModTime: created, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	file, err := os.Open(artifact.source)
	if err != nil {
		return err
	}
	defer file.Close()
	secureHash, spdxHash := sha256.New(), sha1.New()
	written, err := io.Copy(io.MultiWriter(tw, secureHash, spdxHash), file)
	secureDigest, legacyDigest := hex.EncodeToString(secureHash.Sum(nil)), hex.EncodeToString(spdxHash.Sum(nil))
	if err == nil && (written != artifact.Size || secureDigest != artifact.SHA256 || legacyDigest != artifact.SHA1) {
		err = fmt.Errorf("artifact %s changed while bundling", artifact.Path)
	}
	return err
}

// Create writes a deterministic tar-gzip archive. The output is replaced
// atomically only after all inputs have been read and signed.
func Create(config CreateConfig) (*Manifest, error) {
	if strings.TrimSpace(config.Output) == "" || strings.TrimSpace(config.Version) == "" {
		return nil, errors.New("output and Nimbus version are required")
	}
	if len(config.PrivateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("an ed25519 private signing key is required")
	}
	created := config.CreatedAt.UTC().Truncate(time.Second)
	if created.IsZero() || created.Year() < 1970 {
		return nil, errors.New("created_at must be on or after 1970-01-01")
	}
	prepared, err := prepareArtifacts(config.Artifacts)
	if err != nil {
		return nil, err
	}
	public := config.PrivateKey.Public().(ed25519.PublicKey)
	manifest := Manifest{
		Format: Format, NimbusVersion: strings.TrimSpace(config.Version), CreatedAt: created.Format(time.RFC3339),
		Platforms: normalizedStrings(config.Platforms), Images: normalizedStrings(config.Images),
		Generated:    []string{ManifestName, SBOMName, ProvenanceName},
		Verification: Verification{Algorithm: "ed25519-sha256sums-v1", KeyID: KeyID(public), ChecksumsPath: ChecksumsName, SignaturePath: SignatureName},
	}
	for _, artifact := range prepared {
		manifest.Artifacts = append(manifest.Artifacts, artifact.Artifact)
	}
	manifestRaw, err := jsonDocument(manifest)
	if err != nil {
		return nil, err
	}
	sbomRaw, err := spdxDocument(manifest)
	if err != nil {
		return nil, err
	}
	provenanceRaw, err := provenanceDocument(manifest)
	if err != nil {
		return nil, err
	}
	var checksums strings.Builder
	checksums.WriteString(checksumLine(ManifestName, manifestRaw))
	checksums.WriteString(checksumLine(SBOMName, sbomRaw))
	checksums.WriteString(checksumLine(ProvenanceName, provenanceRaw))
	for _, artifact := range prepared {
		checksums.WriteString(artifactChecksumLine(artifact.Artifact))
	}
	checksumRaw := []byte(checksums.String())
	signatureRaw := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(config.PrivateKey, checksumRaw)) + "\n")
	publicRaw := []byte("ed25519:" + base64.StdEncoding.EncodeToString(public) + "\nkey_id:" + KeyID(public) + "\n")

	output, err := filepath.Abs(config.Output)
	if err != nil {
		return nil, err
	}
	temporary, err := os.CreateTemp(filepath.Dir(output), ".nimbus-airgap-*.tmp")
	if err != nil {
		return nil, err
	}
	temporaryName := temporary.Name()
	complete := false
	defer func() {
		if !complete {
			temporary.Close()
			_ = os.Remove(temporaryName)
		}
	}()
	gz := gzip.NewWriter(temporary)
	gz.Header.ModTime, gz.Header.OS, gz.Header.Name = created, 255, ""
	tw := tar.NewWriter(gz)
	entries := []struct {
		name string
		data []byte
	}{
		{ManifestName, manifestRaw}, {SBOMName, sbomRaw}, {ProvenanceName, provenanceRaw},
		{ChecksumsName, checksumRaw}, {SignatureName, signatureRaw}, {PublicKeyName, publicRaw},
	}
	for _, entry := range entries {
		if err := writeTarBytes(tw, entry.name, entry.data, created); err != nil {
			return nil, err
		}
	}
	for _, artifact := range prepared {
		if err := writeTarFile(tw, artifact, created); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if err := temporary.Sync(); err != nil {
		return nil, err
	}
	if err := temporary.Close(); err != nil {
		return nil, err
	}
	if err := os.Chmod(temporaryName, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(temporaryName, output); err != nil {
		return nil, err
	}
	complete = true
	return &manifest, nil
}

// VerifyConfig supplies an archive and, optionally, an explicit trusted key.
type VerifyConfig struct {
	Bundle    string
	PublicKey ed25519.PublicKey
}

type readEntry struct {
	digest       string
	legacyDigest string
	size         int64
	data         []byte
	modTime      time.Time
}

func metadataEntry(name string) bool {
	switch name {
	case ManifestName, ChecksumsName, SignatureName, PublicKeyName, SBOMName, ProvenanceName:
		return true
	default:
		return false
	}
}

func parseChecksums(raw []byte) (map[string]string, error) {
	out := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 || len(parts[0]) != sha256.Size*2 {
			return nil, fmt.Errorf("invalid checksum line %q", line)
		}
		if _, err := hex.DecodeString(parts[0]); err != nil {
			return nil, fmt.Errorf("invalid checksum digest for %s", parts[1])
		}
		name := parts[1]
		if !metadataEntry(name) {
			if _, err := cleanArtifactPath(name); err != nil {
				return nil, err
			}
		}
		if metadataEntry(name) && name != ManifestName && name != SBOMName && name != ProvenanceName {
			return nil, fmt.Errorf("checksum list may not cover reserved entry %s", name)
		}
		if _, exists := out[name]; exists {
			return nil, fmt.Errorf("duplicate checksum entry %s", name)
		}
		out[name] = parts[0]
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func parseBundledPublicKey(raw []byte) (ed25519.PublicKey, string, error) {
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "ed25519:") || !strings.HasPrefix(lines[1], "key_id:") {
		return nil, "", errors.New("invalid bundled public-key record")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(lines[0], "ed25519:"))
	if err != nil || len(decoded) != ed25519.PublicKeySize {
		return nil, "", errors.New("invalid bundled ed25519 public key")
	}
	return ed25519.PublicKey(decoded), strings.TrimPrefix(lines[1], "key_id:"), nil
}

func validateGeneratedMetadata(sbomRaw, provenanceRaw []byte, manifest Manifest) error {
	type checksum struct {
		Algorithm string `json:"algorithm"`
		Value     string `json:"checksumValue"`
	}
	var sbom struct {
		SPDXVersion string `json:"spdxVersion"`
		DataLicense string `json:"dataLicense"`
		Files       []struct {
			Name      string     `json:"fileName"`
			Checksums []checksum `json:"checksums"`
		} `json:"files"`
	}
	if err := json.Unmarshal(sbomRaw, &sbom); err != nil {
		return fmt.Errorf("parse SPDX inventory: %w", err)
	}
	if sbom.SPDXVersion != "SPDX-2.3" || sbom.DataLicense != "CC0-1.0" || len(sbom.Files) != len(manifest.Artifacts) {
		return errors.New("SPDX inventory contract does not match the manifest")
	}
	expected := map[string]string{}
	for _, artifact := range manifest.Artifacts {
		expected[artifact.Path] = artifact.SHA256
	}
	for _, file := range sbom.Files {
		wanted, ok := expected[file.Name]
		if !ok {
			return fmt.Errorf("SPDX inventory contains unknown artifact %s", file.Name)
		}
		matched := false
		for _, digest := range file.Checksums {
			if digest.Algorithm == "SHA256" && digest.Value == wanted {
				matched = true
			}
		}
		if !matched {
			return fmt.Errorf("SPDX inventory SHA-256 mismatch for %s", file.Name)
		}
		delete(expected, file.Name)
	}
	if len(expected) != 0 {
		return errors.New("SPDX inventory omits manifest artifacts")
	}

	var provenance struct {
		Type          string `json:"_type"`
		PredicateType string `json:"predicateType"`
		Subject       []struct {
			Name   string            `json:"name"`
			Digest map[string]string `json:"digest"`
		} `json:"subject"`
	}
	if err := json.Unmarshal(provenanceRaw, &provenance); err != nil {
		return fmt.Errorf("parse provenance: %w", err)
	}
	if provenance.Type != "https://in-toto.io/Statement/v1" || provenance.PredicateType != "https://slsa.dev/provenance/v1" || len(provenance.Subject) != len(manifest.Artifacts) {
		return errors.New("in-toto/SLSA provenance contract does not match the manifest")
	}
	expected = map[string]string{}
	for _, artifact := range manifest.Artifacts {
		expected[artifact.Path] = artifact.SHA256
	}
	for _, subject := range provenance.Subject {
		if expected[subject.Name] == "" || subject.Digest["sha256"] != expected[subject.Name] {
			return fmt.Errorf("provenance subject mismatch for %s", subject.Name)
		}
		delete(expected, subject.Name)
	}
	if len(expected) != 0 {
		return errors.New("provenance omits manifest artifacts")
	}
	return nil
}

// Verify authenticates the checksum manifest, streams every artifact digest,
// rejects path traversal/duplicate/unlisted entries, and returns the manifest.
func Verify(config VerifyConfig) (*Manifest, error) {
	trusted := config.PublicKey
	if len(trusted) == 0 {
		trusted = VendorPublicKey()
	}
	if len(trusted) != ed25519.PublicKeySize {
		return nil, errors.New("trusted ed25519 public key must be 32 bytes")
	}
	file, err := os.Open(config.Bundle)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return nil, fmt.Errorf("open bundle gzip: %w", err)
	}
	defer gz.Close()
	gzipModTime := gz.ModTime.UTC()
	entries := map[string]readEntry{}
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read bundle tar: %w", err)
		}
		name := header.Name
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			return nil, fmt.Errorf("bundle entry %s is not a regular file", name)
		}
		if header.Mode != bundleEntryMode(name) || header.Uid != 0 || header.Gid != 0 || header.Uname != "" || header.Gname != "" {
			return nil, fmt.Errorf("bundle entry %s has non-normalized ownership or mode", name)
		}
		if metadataEntry(name) {
			if header.Size > maxMetadataSize {
				return nil, fmt.Errorf("metadata entry %s exceeds %d bytes", name, maxMetadataSize)
			}
		} else if _, err := cleanArtifactPath(name); err != nil {
			return nil, err
		}
		if _, exists := entries[name]; exists {
			return nil, fmt.Errorf("duplicate bundle entry %s", name)
		}
		hash, legacyHash := sha256.New(), sha1.New()
		multiHash := io.MultiWriter(hash, legacyHash)
		var data []byte
		if metadataEntry(name) {
			data, err = io.ReadAll(io.TeeReader(reader, multiHash))
		} else {
			_, err = io.Copy(multiHash, reader)
		}
		if err != nil {
			return nil, err
		}
		entries[name] = readEntry{digest: hex.EncodeToString(hash.Sum(nil)), legacyDigest: hex.EncodeToString(legacyHash.Sum(nil)), size: header.Size, data: data, modTime: header.ModTime.UTC()}
	}
	for _, required := range []string{ManifestName, ChecksumsName, SignatureName, PublicKeyName, SBOMName, ProvenanceName} {
		if _, ok := entries[required]; !ok {
			return nil, fmt.Errorf("bundle is missing %s", required)
		}
	}
	bundledKey, bundledKeyID, err := parseBundledPublicKey(entries[PublicKeyName].data)
	if err != nil {
		return nil, err
	}
	if !trusted.Equal(bundledKey) || bundledKeyID != KeyID(trusted) {
		return nil, fmt.Errorf("bundle signing key %s does not match trusted key %s", bundledKeyID, KeyID(trusted))
	}
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(entries[SignatureName].data)))
	if err != nil || !ed25519.Verify(trusted, entries[ChecksumsName].data, signature) {
		return nil, errors.New("bundle checksum signature does not verify")
	}
	expected, err := parseChecksums(entries[ChecksumsName].data)
	if err != nil {
		return nil, err
	}
	for name, digest := range expected {
		entry, ok := entries[name]
		if !ok {
			return nil, fmt.Errorf("checksummed entry %s is missing", name)
		}
		if entry.digest != digest {
			return nil, fmt.Errorf("checksum mismatch for %s", name)
		}
	}
	for name := range entries {
		if name == ChecksumsName || name == SignatureName || name == PublicKeyName {
			continue
		}
		if _, ok := expected[name]; !ok {
			return nil, fmt.Errorf("unlisted bundle entry %s", name)
		}
	}
	var manifest Manifest
	if err := json.Unmarshal(entries[ManifestName].data, &manifest); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if manifest.Format != Format || manifest.NimbusVersion == "" {
		return nil, fmt.Errorf("unsupported bundle format %q", manifest.Format)
	}
	createdAt, err := time.Parse(time.RFC3339, manifest.CreatedAt)
	if err != nil || !gzipModTime.Equal(createdAt) {
		return nil, errors.New("bundle timestamps do not match the signed manifest")
	}
	for name, entry := range entries {
		if !entry.modTime.Equal(createdAt) {
			return nil, fmt.Errorf("bundle entry %s timestamp does not match the signed manifest", name)
		}
	}
	if manifest.Platforms == nil || manifest.Images == nil {
		return nil, errors.New("manifest platforms and images must be arrays")
	}
	if strings.Join(manifest.Generated, "\x00") != strings.Join([]string{ManifestName, SBOMName, ProvenanceName}, "\x00") {
		return nil, errors.New("manifest generated-document inventory does not match the bundle contract")
	}
	if manifest.Verification.Algorithm != "ed25519-sha256sums-v1" || manifest.Verification.KeyID != KeyID(trusted) || manifest.Verification.ChecksumsPath != ChecksumsName || manifest.Verification.SignaturePath != SignatureName {
		return nil, errors.New("manifest verification metadata does not match bundle signature")
	}
	manifestPaths := map[string]bool{}
	for _, artifact := range manifest.Artifacts {
		if manifestPaths[artifact.Path] {
			return nil, fmt.Errorf("duplicate manifest artifact %s", artifact.Path)
		}
		manifestPaths[artifact.Path] = true
		entry, ok := entries[artifact.Path]
		if !ok || entry.digest != artifact.SHA256 || entry.legacyDigest != artifact.SHA1 || entry.size != artifact.Size {
			return nil, fmt.Errorf("manifest metadata mismatch for %s", artifact.Path)
		}
	}
	for name := range expected {
		if strings.HasPrefix(name, "artifacts/") && !manifestPaths[name] {
			return nil, fmt.Errorf("artifact %s is checksummed but absent from manifest", name)
		}
	}
	if err := validateGeneratedMetadata(entries[SBOMName].data, entries[ProvenanceName].data, manifest); err != nil {
		return nil, err
	}
	return &manifest, nil
}
