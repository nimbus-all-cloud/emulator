package licensing

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testKey returns a fresh throwaway keypair per test (never the vendor key).
func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func teamPayload() Payload {
	return Payload{
		Tier:          TierTeam,
		Subject:       "Acme Corp",
		ExpiresAt:     NowFunc().Add(365 * 24 * time.Hour).Format(time.RFC3339),
		MaxWorkspaces: 10,
	}
}

func TestEmbeddedVendorKeyWellFormed(t *testing.T) {
	if len(VendorPublicKey()) != ed25519.PublicKeySize {
		t.Fatal("vendor public key must be 32 bytes")
	}
}

func TestIssueVerifyRoundTrip(t *testing.T) {
	pub, priv := testKey(t)
	data, err := Issue(priv, teamPayload())
	if err != nil {
		t.Fatal(err)
	}
	lic, err := ParseWithKey(data, pub)
	if err != nil {
		t.Fatal(err)
	}
	if !lic.Valid || lic.Expired {
		t.Fatalf("want valid unexpired license, got %+v", lic)
	}
	if lic.Payload.Tier != TierTeam || lic.Payload.Subject != "Acme Corp" || lic.Payload.MaxWorkspaces != 10 {
		t.Fatalf("payload mismatch: %+v", lic.Payload)
	}
}

func TestIssueAndVerifyRejectInvalidKeyLengths(t *testing.T) {
	payload := Payload{Tier: TierTeam, Subject: "Acme", MaxWorkspaces: 1}
	if _, err := Issue(ed25519.PrivateKey("short"), payload); err == nil {
		t.Fatal("short private key accepted")
	}
	if err := Verify(ed25519.PublicKey("short"), payload, ""); err == nil {
		t.Fatal("short public key accepted")
	}
}

func TestTamperDetection(t *testing.T) {
	pub, priv := testKey(t)
	data, err := Issue(priv, teamPayload())
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]func([]byte) []byte{
		"payload field changed": func(d []byte) []byte {
			return []byte(strings.Replace(string(d), "Acme Corp", "Evil LLC", 1))
		},
		"tier upgraded": func(d []byte) []byte {
			return []byte(strings.Replace(string(d), `"team"`, `"enterprise"`, 1))
		},
		"signature byte flipped": func(d []byte) []byte {
			var f file
			if err := json.Unmarshal(d, &f); err != nil {
				t.Fatal(err)
			}
			sig, _ := base64.StdEncoding.DecodeString(f.Signature)
			sig[0] ^= 0xff
			f.Signature = base64.StdEncoding.EncodeToString(sig)
			out, _ := json.Marshal(f)
			return out
		},
		"signature from other key": func(d []byte) []byte {
			_, other := testKey(t)
			var f file
			if err := json.Unmarshal(d, &f); err != nil {
				t.Fatal(err)
			}
			canonical, _ := canonicalPayload(f.Payload)
			f.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(other, canonical))
			out, _ := json.Marshal(f)
			return out
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseWithKey(mutate(data), pub); err == nil {
				t.Fatal("tampered license parsed without error")
			}
		})
	}
}

func TestWrongKeyRejected(t *testing.T) {
	_, priv := testKey(t)
	otherPub, _ := testKey(t)
	data, err := Issue(priv, teamPayload())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseWithKey(data, otherPub); err == nil {
		t.Fatal("license verified under the wrong public key")
	}
}

func TestExpiry(t *testing.T) {
	pub, priv := testKey(t)
	p := teamPayload()
	p.ExpiresAt = NowFunc().Add(-time.Hour).Format(time.RFC3339) // already past
	data, err := Issue(priv, p)
	if err != nil {
		t.Fatal(err)
	}
	lic, err := ParseWithKey(data, pub)
	if err != nil {
		t.Fatal("expired-but-authentic license must parse without error")
	}
	if lic.Valid || !lic.Expired {
		t.Fatalf("want Valid=false Expired=true, got %+v", lic)
	}
}

func TestOfflineGrace(t *testing.T) {
	pub, priv := testKey(t)
	p := teamPayload()
	p.ExpiresAt = NowFunc().Add(-48 * time.Hour).Format(time.RFC3339)
	p.OfflineGraceDays = 7
	data, err := Issue(priv, p)
	if err != nil {
		t.Fatal(err)
	}
	lic, err := ParseWithKey(data, pub)
	if err != nil {
		t.Fatal(err)
	}
	if lic.Valid || !lic.Expired || !lic.Grace || lic.GraceEndsAt == "" {
		t.Fatalf("want authentic grace license, got %+v", lic)
	}
}

func TestLegacyV1SignatureStillVerifies(t *testing.T) {
	pub, priv := testKey(t)
	type legacyPayload struct {
		Tier          Tier   `json:"tier"`
		Subject       string `json:"subject"`
		ExpiresAt     string `json:"expires_at,omitempty"`
		MaxWorkspaces int    `json:"max_workspaces"`
	}
	legacy := legacyPayload{Tier: TierTeam, Subject: "Legacy", MaxWorkspaces: 3}
	canonical, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"payload":   legacy,
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(priv, canonical)),
	})
	if err != nil {
		t.Fatal(err)
	}
	lic, err := ParseWithKey(raw, pub)
	if err != nil {
		t.Fatalf("legacy signature failed: %v", err)
	}
	if lic.Payload.Version != 0 || lic.Payload.MaxWorkspaces != 3 || !lic.Valid {
		t.Fatalf("legacy license = %+v", lic)
	}
}

func TestNeverExpires(t *testing.T) {
	pub, priv := testKey(t)
	p := teamPayload()
	p.ExpiresAt = ""
	data, err := Issue(priv, p)
	if err != nil {
		t.Fatal(err)
	}
	lic, err := ParseWithKey(data, pub)
	if err != nil {
		t.Fatal(err)
	}
	if !lic.Valid || lic.Expired {
		t.Fatalf("perpetual license should be valid: %+v", lic)
	}
}

func TestTierParsing(t *testing.T) {
	_, priv := testKey(t)
	for _, tier := range []Tier{TierCommunity, TierTeam, TierEnterprise} {
		p := teamPayload()
		p.Tier = tier
		if _, err := Issue(priv, p); err != nil {
			t.Fatalf("tier %s should issue: %v", tier, err)
		}
	}
	p := teamPayload()
	p.Tier = "platinum"
	if _, err := Issue(priv, p); err == nil {
		t.Fatal("unknown tier should fail Issue")
	}
	// …and fail Parse even with a correctly-matched signature.
	p.Tier = "platinum"
	canonical, _ := canonicalPayload(p)
	f := file{Payload: p, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, canonical))}
	raw, _ := json.Marshal(f)
	if _, err := Parse(raw); err == nil {
		t.Fatal("unknown tier should fail Parse")
	}
}

func TestIssueValidation(t *testing.T) {
	_, priv := testKey(t)
	p := teamPayload()
	p.Subject = ""
	if _, err := Issue(priv, p); err == nil {
		t.Fatal("empty subject should fail")
	}
	p = teamPayload()
	p.ExpiresAt = "not-a-date"
	if _, err := Issue(priv, p); err == nil {
		t.Fatal("bad expires_at should fail")
	}
	p = teamPayload()
	p.MaxWorkspaces = -1
	if _, err := Issue(priv, p); err == nil {
		t.Fatal("negative max_workspaces should fail")
	}
	p = teamPayload()
	p.OfflineGraceDays = 31
	if _, err := Issue(priv, p); err == nil {
		t.Fatal("oversized offline grace should fail")
	}
	p = teamPayload()
	p.Features = []Feature{FeaturePods, FeaturePods}
	if _, err := Issue(priv, p); err == nil {
		t.Fatal("duplicate features should fail")
	}
	p = teamPayload()
	p.Features = []Feature{"enterprise.not_real"}
	if _, err := Issue(priv, p); err == nil {
		t.Fatal("unknown feature should fail")
	}
}

func TestCommunityDefault(t *testing.T) {
	lic := Community()
	if lic.Payload.Tier != TierCommunity || !lic.Valid {
		t.Fatalf("community default: %+v", lic)
	}
}

func TestLoadFromEnv(t *testing.T) {
	// Unset → community, no error.
	t.Setenv(EnvFile, "")
	lic, err := LoadFromEnv()
	if err != nil || lic.Payload.Tier != TierCommunity {
		t.Fatalf("unset env: lic=%+v err=%v", lic, err)
	}

	// Missing file → community + error (informational degradation).
	t.Setenv(EnvFile, filepath.Join(t.TempDir(), "nope.json"))
	lic, err = LoadFromEnv()
	if err == nil || lic.Payload.Tier != TierCommunity {
		t.Fatalf("missing file: lic=%+v err=%v", lic, err)
	}

	// A real license signed by a key we substitute via ParseWithKey is
	// covered above; here check the file-loading path returns the load error
	// for an unsigned document.
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"payload":{"tier":"team"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvFile, bad)
	lic, err = LoadFromEnv()
	if err == nil || lic.Payload.Tier != TierCommunity {
		t.Fatalf("unsigned file: lic=%+v err=%v", lic, err)
	}
}

func TestLoadValidFileFromEnv(t *testing.T) {
	// Issue with a throwaway key, then verify through the file path using
	// ParseWithKey-equivalent semantics: Load uses the vendor key, so a
	// non-vendor signature must fail. Instead verify Load succeeds for a
	// file issued by the vendor-key path via a stubbed parse is not possible
	// (key is compiled in) — so assert the community fallback contract only.
	pub, priv := testKey(t)
	data, err := Issue(priv, teamPayload())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lic.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Vendor key cannot verify this throwaway signature → fallback + error.
	t.Setenv(EnvFile, path)
	lic, err := LoadFromEnv()
	if err == nil || lic.Payload.Tier != TierCommunity {
		t.Fatalf("non-vendor signature must degrade to community: %+v %v", lic, err)
	}
	// …but the same file verifies under its own key.
	if _, err := ParseWithKey(data, pub); err != nil {
		t.Fatal(err)
	}
}
