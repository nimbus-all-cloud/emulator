package distribution

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeArtifact(t *testing.T, directory, name, contents string) string {
	t.Helper()
	file := filepath.Join(directory, name)
	if err := os.WriteFile(file, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func bundleFixture(t *testing.T, output string, key ed25519.PrivateKey) CreateConfig {
	t.Helper()
	directory := filepath.Dir(output)
	return CreateConfig{
		Output: output, Version: "1.0.0", CreatedAt: time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC),
		Platforms:  []string{"linux/arm64", "linux/amd64", "linux/amd64"},
		Images:     []string{"github.com/nimbus-all-cloud/emulator/emulator:1.0.0@sha256:abc", "github.com/nimbus-all-cloud/emulator/site:1.0.0@sha256:def"},
		PrivateKey: key,
		Artifacts: []ArtifactInput{
			{Source: writeArtifact(t, directory, "emulator.tar", "image archive"), Path: "artifacts/images/nimbus-emulator.tar"},
			{Source: writeArtifact(t, directory, "chart.tgz", "helm chart"), Path: "artifacts/charts/nimbus-1.0.0.tgz"},
		},
	}
}

func TestCreateVerifyRoundTrip(t *testing.T) {
	public, private, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "nimbus-airgap.tar.gz")
	created, err := Create(bundleFixture(t, output, private))
	if err != nil {
		t.Fatal(err)
	}
	verified, err := Verify(VerifyConfig{Bundle: output, PublicKey: public})
	if err != nil {
		t.Fatal(err)
	}
	if verified.Format != Format || verified.NimbusVersion != "1.0.0" || len(verified.Artifacts) != 2 {
		t.Fatalf("manifest = %+v", verified)
	}
	if created.Verification.KeyID != KeyID(public) || verified.Verification.KeyID != KeyID(public) {
		t.Fatalf("key IDs created=%s verified=%s", created.Verification.KeyID, verified.Verification.KeyID)
	}
	if got := strings.Join(verified.Platforms, ","); got != "linux/amd64,linux/arm64" {
		t.Fatalf("platforms = %q", got)
	}
}

func TestBundleIsDeterministic(t *testing.T) {
	_, private, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	first, second := filepath.Join(directory, "first.tar.gz"), filepath.Join(directory, "second.tar.gz")
	config := bundleFixture(t, first, private)
	if _, err := Create(config); err != nil {
		t.Fatal(err)
	}
	config.Output = second
	if _, err := Create(config); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(first)
	b, _ := os.ReadFile(second)
	if !bytes.Equal(a, b) {
		t.Fatal("same inputs and timestamp produced different bundles")
	}
}

func TestVerifyRejectsWrongTrustRootAndCorruption(t *testing.T) {
	public, private, _ := GenerateKeyPair()
	otherPublic, _, _ := GenerateKeyPair()
	output := filepath.Join(t.TempDir(), "bundle.tar.gz")
	if _, err := Create(bundleFixture(t, output, private)); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(VerifyConfig{Bundle: output, PublicKey: otherPublic}); err == nil || !strings.Contains(err.Error(), "does not match trusted key") {
		t.Fatalf("wrong trust root error = %v", err)
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 0xff
	corrupt := filepath.Join(filepath.Dir(output), "corrupt.tar.gz")
	if err := os.WriteFile(corrupt, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(VerifyConfig{Bundle: corrupt, PublicKey: public}); err == nil {
		t.Fatal("corrupted bundle verified")
	}
}

func TestCreateRejectsUnsafeAndNonRegularArtifacts(t *testing.T) {
	_, private, _ := GenerateKeyPair()
	directory := t.TempDir()
	source := writeArtifact(t, directory, "file", "x")
	config := CreateConfig{Output: filepath.Join(directory, "bundle.tgz"), Version: "1", CreatedAt: time.Now(), PrivateKey: private,
		Artifacts: []ArtifactInput{{Source: source, Path: "../escape"}}}
	if _, err := Create(config); err == nil {
		t.Fatal("unsafe destination accepted")
	}
	config.Artifacts = []ArtifactInput{{Source: directory, Path: "artifacts/directory"}}
	if _, err := Create(config); err == nil {
		t.Fatal("directory artifact accepted")
	}
}

func TestTarWriterRejectsArtifactChangedAfterInventory(t *testing.T) {
	directory := t.TempDir()
	source := writeArtifact(t, directory, "artifact", "before")
	secure, legacy, size, err := hashFile(source)
	if err != nil {
		t.Fatal(err)
	}
	artifact := preparedArtifact{Artifact: Artifact{
		Path: "artifacts/images/example.tar", Size: size, SHA256: secure, SHA1: legacy,
	}, source: source}
	if err := os.WriteFile(source, []byte("after!"), 0o644); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	if err := writeTarFile(writer, artifact, time.Unix(0, 0).UTC()); err == nil || !strings.Contains(err.Error(), "changed while bundling") {
		t.Fatalf("changed artifact error = %v", err)
	}
}

func TestGeneratedDocumentsAreJSONAndSignedInventoryIsComplete(t *testing.T) {
	public, private, _ := GenerateKeyPair()
	output := filepath.Join(t.TempDir(), "bundle.tgz")
	if _, err := Create(bundleFixture(t, output, private)); err != nil {
		t.Fatal(err)
	}
	manifest, err := Verify(VerifyConfig{Bundle: output, PublicKey: public})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(manifest)
	if err != nil || !json.Valid(raw) {
		t.Fatalf("manifest JSON: %v", err)
	}
	if manifest.Images == nil || manifest.Platforms == nil {
		t.Fatalf("manifest collections must be arrays: %s", raw)
	}
	for _, artifact := range manifest.Artifacts {
		if artifact.SHA256 == "" || artifact.SHA1 == "" || artifact.Size == 0 || !strings.HasPrefix(artifact.Path, "artifacts/") {
			t.Fatalf("incomplete artifact inventory: %+v", artifact)
		}
	}
}

func TestEmptyManifestCollectionsEncodeAsArrays(t *testing.T) {
	public, private, _ := GenerateKeyPair()
	directory := t.TempDir()
	output := filepath.Join(directory, "bundle.tgz")
	config := bundleFixture(t, output, private)
	config.Platforms, config.Images = nil, nil
	if _, err := Create(config); err != nil {
		t.Fatal(err)
	}
	manifest, err := Verify(VerifyConfig{Bundle: output, PublicKey: public})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(manifest)
	if !bytes.Contains(raw, []byte(`"platforms":[]`)) || !bytes.Contains(raw, []byte(`"images":[]`)) {
		t.Fatalf("empty collections encoded as null: %s", raw)
	}
}

func TestGeneratedMetadataValidationRejectsMismatches(t *testing.T) {
	manifest := Manifest{Artifacts: []Artifact{{Path: "artifacts/images/nimbus.tar", SHA256: strings.Repeat("a", 64), SHA1: strings.Repeat("b", 40)}}}
	sbom, err := spdxDocument(manifest)
	if err != nil {
		t.Fatal(err)
	}
	provenance, err := provenanceDocument(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateGeneratedMetadata(sbom, provenance, manifest); err != nil {
		t.Fatalf("generated metadata rejected: %v", err)
	}
	badSBOM := bytes.Replace(sbom, []byte(strings.Repeat("a", 64)), []byte(strings.Repeat("c", 64)), 1)
	if err := validateGeneratedMetadata(badSBOM, provenance, manifest); err == nil {
		t.Fatal("mismatched SPDX digest accepted")
	}
	badProvenance := bytes.Replace(provenance, []byte("https://slsa.dev/provenance/v1"), []byte("https://example.invalid/provenance"), 1)
	if err := validateGeneratedMetadata(sbom, badProvenance, manifest); err == nil {
		t.Fatal("mismatched provenance predicate accepted")
	}
}

func rewriteBundleMode(t *testing.T, source, destination, target string, mode int64) {
	t.Helper()
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	gzIn, err := gzip.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	defer gzIn.Close()

	out, err := os.Create(destination)
	if err != nil {
		t.Fatal(err)
	}
	gzOut := gzip.NewWriter(out)
	tarIn, tarOut := tar.NewReader(gzIn), tar.NewWriter(gzOut)
	for {
		header, err := tarIn.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		copyHeader := *header
		if copyHeader.Name == target {
			copyHeader.Mode = mode
		}
		if err := tarOut.WriteHeader(&copyHeader); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(tarOut, tarIn); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarOut.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzOut.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestInstallScriptModeIsExecutableAndEnforced(t *testing.T) {
	if mode := bundleEntryMode("artifacts/bin/nimbus-linux-amd64"); mode != 0o755 {
		t.Fatalf("standalone binary mode = %#o", mode)
	}
	if kind := artifactKind("artifacts/bin/nimbus-linux-amd64"); kind != "executable" {
		t.Fatalf("standalone binary kind = %q", kind)
	}
	public, private, _ := GenerateKeyPair()
	directory := t.TempDir()
	output := filepath.Join(directory, "bundle.tgz")
	config := bundleFixture(t, output, private)
	config.Artifacts = append(config.Artifacts, ArtifactInput{
		Source: writeArtifact(t, directory, "install.sh", "#!/bin/sh\n"),
		Path:   "artifacts/install/install.sh",
	})
	if _, err := Create(config); err != nil {
		t.Fatal(err)
	}

	file, err := os.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(gz)
	found := false
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Name == "artifacts/install/install.sh" {
			found = true
			if header.Mode != 0o755 {
				t.Fatalf("installer mode = %#o", header.Mode)
			}
		}
	}
	_ = gz.Close()
	_ = file.Close()
	if !found {
		t.Fatal("installer missing from bundle")
	}

	tampered := filepath.Join(directory, "tampered-mode.tgz")
	rewriteBundleMode(t, output, tampered, "artifacts/install/install.sh", 0o777)
	if _, err := Verify(VerifyConfig{Bundle: tampered, PublicKey: public}); err == nil || !strings.Contains(err.Error(), "ownership or mode") {
		t.Fatalf("tampered header error = %v", err)
	}
}
