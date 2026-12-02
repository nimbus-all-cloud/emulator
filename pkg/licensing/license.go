// Package licensing implements signed Nimbus tier licenses and the runtime
// entitlement boundary.
//
// A license file is a JSON document with a payload (tier, subject, expiry,
// workspace cap) and an ed25519 signature over the canonical payload bytes.
// The vendor PUBLIC key is compiled into this package; the matching private
// key is held by the vendor and is never committed to the repository.
//
// Enforcement is deliberately off by default so existing Community installs
// keep their current behavior. Operators opt into warning or enforcing mode
// with NIMBUS_LICENSE_ENFORCEMENT. Provider emulation and recovery operations
// are never held hostage by a commercial license.
package licensing

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Tier is the licensed product tier.
type Tier string

// Known tiers, in increasing capability order.
const (
	TierCommunity  Tier = "community"
	TierTeam       Tier = "team"
	TierEnterprise Tier = "enterprise"
)

// EnvFile is the environment variable pointing at a license file.
const EnvFile = "NIMBUS_LICENSE_FILE"

// vendorPublicKeyB64 is the Nimbus vendor ed25519 public key (base64,
// 32 bytes). The matching private key is vendor-held, never committed, and
// is supplied to `nimbus license issue` via --key at issuance time.
// Rotate with `nimbus license keygen` (see docs/licensing.md).
const vendorPublicKeyB64 = "KHYbxJyKOm4ktm1OJGCAfGT6R6V0QpVICHGRmO1Kg10="

// NowFunc supplies the current time for expiry checks; tests may override.
var NowFunc = func() time.Time { return time.Now().UTC() }

// VendorPublicKey returns the compiled-in vendor public key.
func VendorPublicKey() ed25519.PublicKey {
	raw, err := base64.StdEncoding.DecodeString(vendorPublicKeyB64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		panic("licensing: invalid embedded vendor public key")
	}
	return ed25519.PublicKey(raw)
}

// Payload is the signed content of a license.
type Payload struct {
	Tier Tier `json:"tier"`
	// Subject names the licensee (org or team).
	Subject string `json:"subject"`
	// ExpiresAt is RFC3339; empty means never expires.
	ExpiresAt string `json:"expires_at,omitempty"`
	// MaxWorkspaces caps named state pods/workspaces; 0 = unlimited.
	MaxWorkspaces int `json:"max_workspaces"`
	// Version identifies the payload contract. Omitted is the legacy v1
	// payload; newly issued licenses use version 2.
	Version int `json:"version,omitempty"`
	// LicenseID is a vendor-assigned, non-secret renewal/audit identifier.
	LicenseID string `json:"license_id,omitempty"`
	// IssuedAt is RFC3339. It is informational and signed.
	IssuedAt string `json:"issued_at,omitempty"`
	// OfflineGraceDays keeps entitled mutations available for this many days
	// after ExpiresAt. It is signed and capped at 30 days.
	OfflineGraceDays int `json:"offline_grace_days,omitempty"`
	// Features optionally replaces the tier's default feature set. It enables
	// vendor-issued add-ons without changing the on-disk envelope.
	Features []Feature `json:"features,omitempty"`
}

// file is the on-disk license document.
type file struct {
	Payload   Payload `json:"payload"`
	Signature string  `json:"signature"` // base64 ed25519 over canonical payload JSON
}

// License is a parsed (and possibly verified) license.
type License struct {
	Payload Payload `json:"payload"`
	// Valid is true when the signature verifies against the vendor key and
	// the license is unexpired.
	Valid bool `json:"valid"`
	// Expired is true when the signature verifies but ExpiresAt has passed.
	Expired bool `json:"expired"`
	// Grace is true when the signature is authentic, expiry has passed, and
	// the signed offline grace window has not ended.
	Grace bool `json:"grace"`
	// GraceEndsAt is populated when ExpiresAt and OfflineGraceDays are set.
	GraceEndsAt string `json:"grace_ends_at,omitempty"`
}

// Tier returns the license tier.
func (l *License) Tier() Tier { return l.Payload.Tier }

// Community returns the implicit license used when no license file is
// installed: community tier, no subject, always valid.
func Community() *License {
	return &License{Payload: Payload{Tier: TierCommunity, Subject: "community"}, Valid: true}
}

// canonicalPayload marshals the payload in a deterministic byte order
// (Go struct field order) — the exact bytes that are signed.
func canonicalPayload(p Payload) ([]byte, error) {
	return json.Marshal(p)
}

// validTier reports whether t is a known tier.
func validTier(t Tier) bool {
	switch t {
	case TierCommunity, TierTeam, TierEnterprise:
		return true
	}
	return false
}

// validate checks payload semantics (tier known, expiry parses).
func validate(p Payload) error {
	if !validTier(p.Tier) {
		return fmt.Errorf("unknown tier %q (want community|team|enterprise)", p.Tier)
	}
	if p.Subject == "" {
		return errors.New("subject is required")
	}
	if len(p.Subject) > 256 {
		return errors.New("subject must be at most 256 bytes")
	}
	if len(p.LicenseID) > 128 || strings.ContainsAny(p.LicenseID, "\r\n\t") {
		return errors.New("license_id must be at most 128 bytes and single-line")
	}
	var expiresAt, issuedAt time.Time
	if p.ExpiresAt != "" {
		var err error
		expiresAt, err = time.Parse(time.RFC3339, p.ExpiresAt)
		if err != nil {
			return fmt.Errorf("expires_at: %v", err)
		}
	}
	if p.IssuedAt != "" {
		var err error
		issuedAt, err = time.Parse(time.RFC3339, p.IssuedAt)
		if err != nil {
			return fmt.Errorf("issued_at: %v", err)
		}
	}
	if !expiresAt.IsZero() && !issuedAt.IsZero() && !issuedAt.Before(expiresAt) {
		return errors.New("issued_at must be before expires_at")
	}
	if p.MaxWorkspaces < 0 {
		return errors.New("max_workspaces must be >= 0 (0 = unlimited)")
	}
	if p.Version < 0 || p.Version > 2 {
		return fmt.Errorf("unsupported payload version %d", p.Version)
	}
	if p.OfflineGraceDays < 0 || p.OfflineGraceDays > 30 {
		return errors.New("offline_grace_days must be between 0 and 30")
	}
	if p.OfflineGraceDays > 0 && p.ExpiresAt == "" {
		return errors.New("offline_grace_days requires expires_at")
	}
	seen := map[Feature]bool{}
	for _, feature := range p.Features {
		if !ValidFeature(feature) {
			return fmt.Errorf("unknown feature %q", feature)
		}
		if seen[feature] {
			return fmt.Errorf("duplicate feature %q", feature)
		}
		seen[feature] = true
	}
	return nil
}

// GenerateKeyPair returns a fresh ed25519 keypair (used by
// `nimbus license keygen` for vendor key rotation).
func GenerateKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// Issue signs payload with priv (vendor private key, or a 32-byte seed via
// IssueWithSeed) and returns the license file JSON.
func Issue(priv ed25519.PrivateKey, payload Payload) ([]byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("private key must be a 64-byte ed25519 private key")
	}
	if err := validate(payload); err != nil {
		return nil, err
	}
	canonical, err := canonicalPayload(payload)
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(priv, canonical)
	f := file{Payload: payload, Signature: base64.StdEncoding.EncodeToString(sig)}
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// Verify checks that sigB64 is a valid ed25519 signature by pub over the
// canonical encoding of payload.
func Verify(pub ed25519.PublicKey, payload Payload, sigB64 string) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("public key must be a 32-byte ed25519 public key")
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return fmt.Errorf("signature is not base64: %v", err)
	}
	canonical, err := canonicalPayload(payload)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, canonical, sig) {
		return errors.New("signature does not verify (wrong key or tampered payload)")
	}
	return nil
}

// Parse reads and verifies a license file against the compiled-in vendor
// key. Structural problems (bad JSON, unknown tier, bad signature) are
// errors; an expired but authentic license parses with Valid=false,
// Expired=true so callers can degrade gracefully.
func Parse(data []byte) (*License, error) {
	return ParseWithKey(data, VendorPublicKey())
}

// ParseWithKey is Parse against an explicit public key (tests, rotation).
func ParseWithKey(data []byte, pub ed25519.PublicKey) (*License, error) {
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse license: %v", err)
	}
	if err := validate(f.Payload); err != nil {
		return nil, fmt.Errorf("license payload: %v", err)
	}
	if err := Verify(pub, f.Payload, f.Signature); err != nil {
		return nil, err
	}
	lic := &License{Payload: f.Payload}
	lic.evaluate(NowFunc())
	return lic, nil
}

// evaluate refreshes the wall-clock validity snapshot. Signature validity is
// established by ParseWithKey before this method is called.
func (l *License) evaluate(now time.Time) {
	l.Valid, l.Expired, l.Grace, l.GraceEndsAt = true, false, false, ""
	if l.Payload.ExpiresAt == "" {
		return
	}
	expires, _ := time.Parse(time.RFC3339, l.Payload.ExpiresAt)
	if now.Before(expires) {
		return
	}
	l.Valid, l.Expired = false, true
	if l.Payload.OfflineGraceDays <= 0 {
		return
	}
	graceEnd := expires.Add(time.Duration(l.Payload.OfflineGraceDays) * 24 * time.Hour)
	l.GraceEndsAt = graceEnd.Format(time.RFC3339)
	l.Grace = now.Before(graceEnd)
}

// SnapshotAt returns a copy whose expiry/grace fields reflect now. This makes
// long-running servers cross expiry boundaries without a restart.
func (l *License) SnapshotAt(now time.Time) *License {
	copy := *l
	copy.Payload.Features = append([]Feature(nil), l.Payload.Features...)
	copy.evaluate(now.UTC())
	return &copy
}

// Load reads and verifies the license file at path.
func Load(path string) (*License, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lic, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return lic, nil
}

// LoadFromEnv loads the license named by NIMBUS_LICENSE_FILE. It returns
// (Community(), nil) when the variable is unset, and (Community(), err) when
// the file is missing or does not verify. The Enforcer records the latter as
// an invalid configured license rather than silently treating it as absent.
func LoadFromEnv() (*License, error) {
	path := os.Getenv(EnvFile)
	if path == "" {
		return Community(), nil
	}
	lic, err := Load(path)
	if err != nil {
		return Community(), err
	}
	return lic, nil
}
