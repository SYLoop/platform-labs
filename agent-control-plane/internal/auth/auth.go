// Package auth implements credentials (API keys, enrollment tokens,
// agent tokens) and the RBAC permission model.
//
// Every credential embeds the tenant it belongs to, so lookups happen
// inside a tenant-scoped transaction (row-level security applies even to
// authentication). Only a SHA-256 hash of the high-entropy secret part
// is stored.
//
//	API key          acpk.<tenant uuid>.<key uuid>.<secret>
//	enrollment token acpe.<tenant uuid>.<token uuid>.<secret>
//	agent token      acpa.<tenant uuid>.<agent uuid>.<secret>
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// Credential kinds (token prefixes).
const (
	KindAPIKey     = "acpk"
	KindEnrollment = "acpe"
	KindAgent      = "acpa"
)

var ErrMalformed = errors.New("auth: malformed credential")

// Token is a parsed credential.
type Token struct {
	Kind   string
	Tenant uuid.UUID
	ID     uuid.UUID
	Secret string
}

// NewSecret returns a 256-bit random hex secret.
func NewSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Hash returns the stored form of a secret.
func Hash(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

// Verify compares a presented secret with a stored hash in constant time.
func Verify(secret string, stored []byte) bool {
	return subtle.ConstantTimeCompare(Hash(secret), stored) == 1
}

// Format renders a credential string.
func Format(kind string, tenant, id uuid.UUID, secret string) string {
	return kind + "." + tenant.String() + "." + id.String() + "." + secret
}

// Parse splits a credential string and checks its kind.
func Parse(s, wantKind string) (Token, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 4 || parts[0] != wantKind || len(parts[3]) != 64 {
		return Token{}, ErrMalformed
	}
	t, err := uuid.Parse(parts[1])
	if err != nil {
		return Token{}, ErrMalformed
	}
	id, err := uuid.Parse(parts[2])
	if err != nil {
		return Token{}, ErrMalformed
	}
	return Token{Kind: parts[0], Tenant: t, ID: id, Secret: parts[3]}, nil
}

// BearerToken extracts the token from an Authorization header value.
func BearerToken(h string) string {
	const p = "Bearer "
	if len(h) > len(p) && strings.EqualFold(h[:len(p)], p) {
		return h[len(p):]
	}
	return ""
}
