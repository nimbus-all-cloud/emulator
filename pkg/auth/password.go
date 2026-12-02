package auth

import (
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Passwords created by Nimbus 1.0 use a self-describing Argon2id envelope:
//
//	$argon2id$v=19$m=65536,t=3,p=2$<salt base64>$<digest base64>
//
// The previous 0.x "salt-hex:digest-hex" iterated-SHA-512 format remains
// verifiable and is replaced atomically after the next successful login.
const (
	argonVersion = argon2.Version
	argonMemory  = 64 * 1024 // KiB (64 MiB)
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16

	legacyPasswordIterations = 100_000
)

type argonParams struct {
	memory  uint32
	time    uint32
	threads uint8
}

var currentArgonParams = argonParams{memory: argonMemory, time: argonTime, threads: argonThreads}

// HashPassword derives a randomized Argon2id password representation. A
// crypto/rand failure is fatal because issuing a predictable password hash is
// less safe than refusing to continue.
func HashPassword(password string) string {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		panic("auth: crypto/rand unavailable: " + err.Error())
	}
	digest := argon2.IDKey([]byte(password), salt, currentArgonParams.time,
		currentArgonParams.memory, currentArgonParams.threads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argonVersion, currentArgonParams.memory, currentArgonParams.time,
		currentArgonParams.threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(digest))
}

// VerifyPassword reports whether password matches either the current
// Argon2id envelope or Nimbus's legacy 0.x representation.
func VerifyPassword(password, stored string) bool {
	valid, _ := verifyPassword(password, stored)
	return valid
}

// verifyPassword also reports whether a valid representation should be
// upgraded. Parameter bounds prevent a malicious database value from forcing
// unbounded CPU or memory consumption during verification.
func verifyPassword(password, stored string) (valid, needsUpgrade bool) {
	if strings.HasPrefix(stored, "$argon2id$") {
		params, salt, want, ok := parseArgonEnvelope(stored)
		if !ok {
			return false, false
		}
		got := argon2.IDKey([]byte(password), salt, params.time, params.memory,
			params.threads, uint32(len(want)))
		valid = subtle.ConstantTimeCompare(got, want) == 1
		needsUpgrade = valid && (params != currentArgonParams || len(want) != argonKeyLen || len(salt) != argonSaltLen)
		return valid, needsUpgrade
	}

	parts := strings.SplitN(stored, ":", 2)
	if len(parts) != 2 {
		return false, false
	}
	want, err := hex.DecodeString(parts[1])
	if err != nil || len(want) != sha512.Size {
		return false, false
	}
	got := deriveLegacyPassword(password, parts[0])
	valid = subtle.ConstantTimeCompare(got, want) == 1
	return valid, valid
}

func parseArgonEnvelope(stored string) (argonParams, []byte, []byte, bool) {
	parts := strings.Split(stored, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return argonParams{}, nil, nil, false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argonVersion {
		return argonParams{}, nil, nil, false
	}
	var memory, rounds uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &rounds, &threads); err != nil {
		return argonParams{}, nil, nil, false
	}
	// Accept reasonable historical values while bounding attacker-controlled
	// database input. New hashes always use currentArgonParams above.
	if memory < 8*1024 || memory > 256*1024 || rounds < 1 || rounds > 10 || threads < 1 || threads > 8 {
		return argonParams{}, nil, nil, false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return argonParams{}, nil, nil, false
	}
	digest, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(digest) < 16 || len(digest) > 64 {
		return argonParams{}, nil, nil, false
	}
	return argonParams{memory: memory, time: rounds, threads: threads}, salt, digest, true
}

// deriveLegacyPassword exactly preserves the 0.x KDF for a soft migration.
func deriveLegacyPassword(password, salt string) []byte {
	h := sha512.New()
	h.Write([]byte(salt))
	h.Write([]byte(password))
	sum := h.Sum(nil)
	for i := 1; i < legacyPasswordIterations; i++ {
		h.Reset()
		h.Write(sum)
		h.Write([]byte(salt))
		h.Write([]byte(password))
		sum = h.Sum(nil)
	}
	return sum
}
