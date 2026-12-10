// Package authx provides asymmetric Ed25519 key-rotated access tokens (so
// distributed gateways and worker nodes verify claims with public keys only)
// and prefixed, constant-time-hashed API keys for SaaS tenants, CLIs, and nodes.
package authx

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

const tokenHeaderPrefix = "tix.v1"

// Claims represents authenticated SaaS user, MyGo client, or worker-node token claims.
type Claims struct {
	TokenID     string   `json:"jti,omitempty"`
	Issuer      string   `json:"iss,omitempty"`
	Subject     id.ID    `json:"sub"`
	Audience    string   `json:"aud,omitempty"`
	TenantID    id.ID    `json:"ten,omitempty"`
	WorkspaceID id.ID    `json:"wks,omitempty"`
	Role        string   `json:"role,omitempty"`
	Scopes      []string `json:"scp,omitempty"`
	IssuedAt    int64    `json:"iat"`
	NotBefore   int64    `json:"nbf,omitempty"`
	ExpiresAt   int64    `json:"exp"`
}

// HasScope reports whether Claims includes scope (or wildcard "*").
func (c Claims) HasScope(scope string) bool {
	return slices.Contains(c.Scopes, "*") || slices.Contains(c.Scopes, scope)
}

// GenerateEd25519KeyPair generates a fresh Ed25519 public/private key pair.
func GenerateEd25519KeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// Signer mints compact Ed25519-signed `tix.v1.<kid>.<payload>.<sig>` tokens.
type Signer struct {
	keyID  string
	issuer string
	priv   ed25519.PrivateKey
	clk    clock.Clock
}

// NewSigner creates an Ed25519 token Signer for keyID.
func NewSigner(keyID, issuer string, priv ed25519.PrivateKey, clk clock.Clock) (*Signer, error) {
	if strings.TrimSpace(keyID) == "" || strings.Contains(keyID, ".") {
		return nil, errx.New(errx.CodeInvalidArgument, "authx: keyID must be non-empty without '.'")
	}
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errx.New(errx.CodeInvalidArgument, "authx: invalid Ed25519 private key size")
	}
	if clk == nil {
		clk = clock.Real()
	}
	cp := make(ed25519.PrivateKey, len(priv))
	copy(cp, priv)
	return &Signer{
		keyID:  keyID,
		issuer: issuer,
		priv:   cp,
		clk:    clk,
	}, nil
}

// Sign serializes claims and returns a compact signed token string.
func (s *Signer) Sign(claims Claims, ttl time.Duration) (string, error) {
	if claims.Subject.IsZero() {
		return "", errx.New(errx.CodeInvalidArgument, "authx: Claims.Subject is required")
	}
	if ttl <= 0 {
		return "", errx.New(errx.CodeInvalidArgument, "authx: token ttl must be > 0")
	}
	now := s.clk.Now().UTC()
	if claims.Issuer == "" {
		claims.Issuer = s.issuer
	}
	if claims.IssuedAt == 0 {
		claims.IssuedAt = now.Unix()
	}
	if claims.ExpiresAt == 0 {
		claims.ExpiresAt = now.Add(ttl).Unix()
	}

	rawClaims, err := json.Marshal(claims)
	if err != nil {
		return "", errx.Wrap(err, errx.CodeInternal, "authx: marshal claims")
	}
	encodedClaims := base64.RawURLEncoding.EncodeToString(rawClaims)
	signingInput := tokenHeaderPrefix + "." + s.keyID + "." + encodedClaims
	sig := ed25519.Sign(s.priv, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// Verifier validates Ed25519-signed tokens using a thread-safe public key set.
type Verifier struct {
	clk            clock.Clock
	expectedIssuer string
	leeway         time.Duration

	mu   sync.RWMutex
	pubs map[string]ed25519.PublicKey
}

// NewVerifier creates a public-key token Verifier.
func NewVerifier(expectedIssuer string, leeway time.Duration, clk clock.Clock) *Verifier {
	if clk == nil {
		clk = clock.Real()
	}
	if leeway < 0 {
		leeway = 0
	}
	return &Verifier{
		clk:            clk,
		expectedIssuer: expectedIssuer,
		leeway:         leeway,
		pubs:           make(map[string]ed25519.PublicKey),
	}
}

// AddPublicKey registers or updates a trusted Ed25519 public key by keyID.
func (v *Verifier) AddPublicKey(keyID string, pub ed25519.PublicKey) error {
	if strings.TrimSpace(keyID) == "" || len(pub) != ed25519.PublicKeySize {
		return errx.New(errx.CodeInvalidArgument, "authx: invalid keyID or Ed25519 public key")
	}
	cp := make(ed25519.PublicKey, len(pub))
	copy(cp, pub)
	v.mu.Lock()
	v.pubs[keyID] = cp
	v.mu.Unlock()
	return nil
}

// Verify checks token format, Ed25519 signature authenticity, issuer, and temporal bounds.
func (v *Verifier) Verify(token, expectedAudience string) (Claims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 5 || parts[0]+"."+parts[1] != tokenHeaderPrefix {
		return Claims{}, errx.New(errx.CodeUnauthenticated, "authx: malformed token format")
	}
	kid := parts[2]
	encodedPayload := parts[3]
	encodedSig := parts[4]

	v.mu.RLock()
	pub, ok := v.pubs[kid]
	v.mu.RUnlock()
	if !ok {
		return Claims{}, errx.Errorf(errx.CodeUnauthenticated, "authx: unknown signing key ID %q", kid)
	}

	sig, err := base64.RawURLEncoding.DecodeString(encodedSig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Claims{}, errx.New(errx.CodeUnauthenticated, "authx: invalid token signature encoding")
	}

	signingInput := tokenHeaderPrefix + "." + kid + "." + encodedPayload
	if !ed25519.Verify(pub, []byte(signingInput), sig) {
		return Claims{}, errx.New(errx.CodeUnauthenticated, "authx: signature verification failed")
	}

	rawPayload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return Claims{}, errx.New(errx.CodeUnauthenticated, "authx: invalid claims encoding")
	}
	var claims Claims
	if err := json.Unmarshal(rawPayload, &claims); err != nil {
		return Claims{}, errx.New(errx.CodeUnauthenticated, "authx: invalid claims JSON")
	}

	if v.expectedIssuer != "" && claims.Issuer != v.expectedIssuer {
		return Claims{}, errx.New(errx.CodeUnauthenticated, "authx: token issuer mismatch")
	}
	if expectedAudience != "" && claims.Audience != expectedAudience {
		return Claims{}, errx.New(errx.CodeUnauthenticated, "authx: token audience mismatch")
	}

	nowUnix := v.clk.Now().UTC().Unix()
	skewSec := int64(v.leeway.Seconds())
	if claims.ExpiresAt <= nowUnix-skewSec {
		return Claims{}, errx.New(errx.CodeSessionExpired, "authx: access token expired")
	}
	if claims.NotBefore > 0 && nowUnix+skewSec < claims.NotBefore {
		return Claims{}, errx.New(errx.CodeUnauthenticated, "authx: token is not yet valid")
	}
	return claims, nil
}
