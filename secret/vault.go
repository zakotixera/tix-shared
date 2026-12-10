package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"sync"
)

// Envelope represents an AES-256-GCM authenticated ciphertext tagged with a KeyID
// for seamless multi-tenant/node key rotation.
type Envelope struct {
	KeyID      string `json:"kid"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ct"`
}

// IsZero reports whether the envelope is empty.
func (e Envelope) IsZero() bool {
	return e.KeyID == "" && e.Ciphertext == ""
}

// KeyRing manages named 32-byte AES-256 keys, sealing new secrets with the primary
// key while supporting decryption under older historical keys during rotation.
type KeyRing struct {
	mu      sync.RWMutex
	primary string
	keys    map[string][]byte
}

// NewKeyRing creates a KeyRing with an initial primary 32-byte AES-256 key.
func NewKeyRing(primaryKeyID string, key []byte) (*KeyRing, error) {
	if primaryKeyID == "" {
		return nil, fmt.Errorf("secret: primary key ID is required")
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("secret: AES-256 key must be 32 bytes, got %d", len(key))
	}
	cp := make([]byte, 32)
	copy(cp, key)
	return &KeyRing{
		primary: primaryKeyID,
		keys:    map[string][]byte{primaryKeyID: cp},
	}, nil
}

// AddKey registers an additional historical or next-generation 32-byte key.
// If makePrimary is true, future Seal calls use keyID.
func (kr *KeyRing) AddKey(keyID string, key []byte, makePrimary bool) error {
	if keyID == "" {
		return fmt.Errorf("secret: key ID is required")
	}
	if len(key) != 32 {
		return fmt.Errorf("secret: AES-256 key must be 32 bytes, got %d", len(key))
	}
	cp := make([]byte, 32)
	copy(cp, key)

	kr.mu.Lock()
	defer kr.mu.Unlock()
	kr.keys[keyID] = cp
	if makePrimary {
		kr.primary = keyID
	}
	return nil
}

// SnapshotKeyIDs returns the active primary key ID and a copy of registered key IDs.
func (kr *KeyRing) SnapshotKeyIDs() (primary string, all []string) {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	all = make([]string, 0, len(kr.keys))
	for k := range maps.Keys(kr.keys) {
		all = append(all, k)
	}
	return kr.primary, all
}

// Seal encrypts plaintext with the primary AES-256-GCM key, binding optional aad
// (e.g. "tenant_id:account_id") so ciphertext cannot be replayed across contexts.
func (kr *KeyRing) Seal(plaintext, aad []byte) (Envelope, error) {
	kr.mu.RLock()
	kid := kr.primary
	key := kr.keys[kid]
	kr.mu.RUnlock()

	block, err := aes.NewCipher(key)
	if err != nil {
		return Envelope{}, fmt.Errorf("secret: cipher init: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return Envelope{}, fmt.Errorf("secret: gcm init: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return Envelope{}, fmt.Errorf("secret: nonce generation: %w", err)
	}
	// Include KeyID in effective AAD so key ID substitution is cryptographically rejected.
	effectiveAAD := buildAAD(kid, aad)
	ct := gcm.Seal(nil, nonce, plaintext, effectiveAAD)
	return Envelope{
		KeyID:      kid,
		Nonce:      base64.RawURLEncoding.EncodeToString(nonce),
		Ciphertext: base64.RawURLEncoding.EncodeToString(ct),
	}, nil
}

// Open decrypts and authenticates an Envelope using the matching key in the KeyRing.
func (kr *KeyRing) Open(env Envelope, aad []byte) ([]byte, error) {
	kr.mu.RLock()
	key, ok := kr.keys[env.KeyID]
	kr.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("secret: unknown key ID %q", env.KeyID)
	}

	nonce, err := base64.RawURLEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, fmt.Errorf("secret: invalid nonce encoding: %w", err)
	}
	ct, err := base64.RawURLEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("secret: invalid ciphertext encoding: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secret: cipher init: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secret: gcm init: %w", err)
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("secret: invalid nonce size %d", len(nonce))
	}

	pt, err := gcm.Open(nil, nonce, ct, buildAAD(env.KeyID, aad))
	if err != nil {
		return nil, fmt.Errorf("secret: envelope authentication failed: %w", err)
	}
	return pt, nil
}

func buildAAD(kid string, aad []byte) []byte {
	out := make([]byte, 0, len(kid)+1+len(aad))
	out = append(out, kid...)
	out = append(out, ':')
	out = append(out, aad...)
	return out
}
