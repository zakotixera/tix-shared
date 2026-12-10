package authx

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/secret"
)

// KeyEnv classifies whether an API key belongs to live SaaS production, test, or worker nodes.
type KeyEnv string

const (
	EnvLive KeyEnv = "live"
	EnvTest KeyEnv = "test"
	EnvNode KeyEnv = "node"
)

// APIKeyRecord stores non-reversible metadata and SHA-256 secret digest in persistence.
type APIKeyRecord struct {
	KeyID      string    `json:"key_id"`
	Env        KeyEnv    `json:"env"`
	TenantID   id.ID     `json:"tenant_id"`
	OwnerID    id.ID     `json:"owner_id,omitempty"`
	SecretHash string    `json:"secret_hash"`
	Scopes     []string  `json:"scopes,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
	Revoked    bool      `json:"revoked,omitempty"`
}

// GenerateAPIKey mints a new prefixed API key (`tix_<env>_<keyID>.<randomSecret>`)
// returning the one-time raw secret.String for the caller and the hash-only APIKeyRecord for DB storage.
func GenerateAPIKey(env KeyEnv, tenantID, ownerID id.ID, scopes []string) (rawKey secret.String, rec APIKeyRecord, err error) {
	switch env {
	case EnvLive, EnvTest, EnvNode:
	default:
		return secret.String{}, APIKeyRecord{}, errx.Errorf(errx.CodeInvalidArgument, "authx: invalid KeyEnv %q", env)
	}
	if tenantID.IsZero() {
		return secret.String{}, APIKeyRecord{}, errx.New(errx.CodeInvalidArgument, "authx: tenantID is required")
	}
	kid, err := id.New("ak")
	if err != nil {
		return secret.String{}, APIKeyRecord{}, err
	}
	secBytes := make([]byte, 32)
	if _, err := rand.Read(secBytes); err != nil {
		return secret.String{}, APIKeyRecord{}, errx.Wrap(err, errx.CodeInternal, "authx: CSPRNG failure")
	}
	secPart := base64.RawURLEncoding.EncodeToString(secBytes)
	full := fmt.Sprintf("tix_%s_%s.%s", env, kid, secPart)

	return secret.NewString(full), APIKeyRecord{
		KeyID:      kid.String(),
		Env:        env,
		TenantID:   tenantID,
		OwnerID:    ownerID,
		SecretHash: hashKeyMaterial(kid.String(), secPart),
		Scopes:     scopes,
		CreatedAt:  time.Now().UTC(),
	}, nil
}

// ParseAPIKey splits a presented bearer API key into `(env, keyID, secretPart)` for DB lookup by keyID.
func ParseAPIKey(presented string) (env KeyEnv, keyID, secretPart string, err error) {
	dotIdx := strings.IndexByte(presented, '.')
	if dotIdx <= 0 || dotIdx == len(presented)-1 {
		return "", "", "", errx.New(errx.CodeUnauthenticated, "authx: malformed API key")
	}
	header := presented[:dotIdx]
	secretPart = presented[dotIdx+1:]
	if !strings.HasPrefix(header, "tix_") {
		return "", "", "", errx.New(errx.CodeUnauthenticated, "authx: unrecognized API key prefix")
	}
	rest := strings.TrimPrefix(header, "tix_")
	sepIdx := strings.IndexByte(rest, '_')
	if sepIdx <= 0 || sepIdx == len(rest)-1 {
		return "", "", "", errx.New(errx.CodeUnauthenticated, "authx: malformed API key header")
	}
	env = KeyEnv(rest[:sepIdx])
	keyID = rest[sepIdx+1:]
	return env, keyID, secretPart, nil
}

// Verify checks a presented secretPart against rec's stored hash, revocation flag, and expiry.
func (rec APIKeyRecord) Verify(presentedSecretPart string, now time.Time) error {
	if rec.Revoked {
		return errx.New(errx.CodeUnauthenticated, "authx: API key has been revoked")
	}
	if !rec.ExpiresAt.IsZero() && !now.Before(rec.ExpiresAt) {
		return errx.New(errx.CodeSessionExpired, "authx: API key has expired")
	}
	computed := hashKeyMaterial(rec.KeyID, presentedSecretPart)
	if subtle.ConstantTimeCompare([]byte(computed), []byte(rec.SecretHash)) != 1 {
		return errx.New(errx.CodeUnauthenticated, "authx: invalid API key secret")
	}
	return nil
}

func hashKeyMaterial(keyID, secretPart string) string {
	sum := sha256.Sum256([]byte(keyID + ":" + secretPart))
	return hex.EncodeToString(sum[:])
}
