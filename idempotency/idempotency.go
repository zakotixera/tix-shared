// Package idempotency prevents duplicate order submissions and non-idempotent
// SaaS mutations across burst concurrency, retry loops, and multi-node lease
// failovers by combining deterministic key derivation, request payload
// fingerprinting, and atomic claim/replay state coordination.
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/codec"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

// State tracks the lifecycle of an idempotency reservation.
type State string

const (
	StateInFlight  State = "in_flight"
	StateCompleted State = "completed"
)

// Record represents a stored idempotency reservation or cached execution outcome.
type Record struct {
	Key         string    `json:"key"`
	Fingerprint string    `json:"fingerprint"`
	State       State     `json:"state"`
	Payload     []byte    `json:"payload,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// ClaimOutcome tells the caller whether it won exclusive execution rights or
// received a previously completed response to replay.
type ClaimOutcome struct {
	Claimed  bool
	Existing Record
}

// Store abstracts distributed (Redis/Postgres) or local in-memory idempotency storage.
type Store interface {
	Claim(ctx context.Context, key, fingerprint string, ttl time.Duration) (ClaimOutcome, error)
	Complete(ctx context.Context, key string, payload []byte, ttl time.Duration) error
	Release(ctx context.Context, key string) error
}

// DeriveOrderKey produces a deterministic idempotency key for a `(tenant, task, account, sku, quantity)`
// checkout intent so concurrent retries or failover worker nodes share the exact same guard key.
func DeriveOrderKey(tenantID, taskID, accountID id.ID, skuExternalID string, quantity int) string {
	raw := fmt.Sprintf("order:%s:%s:%s:%s:%d", tenantID, taskID, accountID, skuExternalID, quantity)
	sum := sha256.Sum256([]byte(raw))
	return "idem_" + hex.EncodeToString(sum[:16])
}

// Fingerprint computes a canonical key-sorted SHA-256 hex digest over params.
func Fingerprint(params any) (string, error) {
	b, err := codec.MarshalCanonicalJSON(params)
	if err != nil {
		return "", errx.Wrap(err, errx.CodeInvalidArgument, "idempotency: marshal fingerprint params")
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// Execute coordinates a single idempotent operation against store:
//   - If first caller: claims key, runs fn, caches JSON-marshaled result on success, or releases key on error.
//   - If already completed with matching fingerprint: unmarshals and returns cached result with replayed=true.
//   - If fingerprint mismatches: returns errx.CodeConflict.
//   - If currently in flight elsewhere: returns errx.CodeConflict (RetryBackoff) so duplicate concurrent orders never fire.
func Execute[T any](
	ctx context.Context,
	store Store,
	key string,
	fingerprint string,
	ttl time.Duration,
	fn func(ctx context.Context) (T, error),
) (val T, replayed bool, err error) {
	var zero T
	if store == nil || key == "" {
		res, runErr := fn(ctx)
		return res, false, runErr
	}
	outcome, err := store.Claim(ctx, key, fingerprint, ttl)
	if err != nil {
		return zero, false, err
	}
	if !outcome.Claimed {
		if outcome.Existing.State == StateInFlight {
			return zero, false, errx.New(errx.CodeConflict, "idempotency: identical operation is already in flight").
				WithRetry(errx.RetryBackoff)
		}
		var cached T
		if err := json.Unmarshal(outcome.Existing.Payload, &cached); err != nil {
			return zero, false, errx.Wrap(err, errx.CodeInternal, "idempotency: decode cached replay payload")
		}
		return cached, true, nil
	}

	res, runErr := fn(ctx)
	if runErr != nil {
		_ = store.Release(ctx, key)
		return zero, false, runErr
	}
	encoded, mErr := json.Marshal(res)
	if mErr != nil {
		_ = store.Release(ctx, key)
		return zero, false, errx.Wrap(mErr, errx.CodeInternal, "idempotency: encode result payload")
	}
	if cErr := store.Complete(ctx, key, encoded, ttl); cErr != nil {
		return res, false, cErr
	}
	return res, false, nil
}

// MemoryStore is a thread-safe TTL-enforcing in-memory Store for single-node
// runtimes, MyGo local edge execution, and unit tests.
type MemoryStore struct {
	clk     clock.Clock
	mu      sync.Mutex
	records map[string]Record
}

// NewMemoryStore constructs an in-memory idempotency Store.
func NewMemoryStore(clk clock.Clock) *MemoryStore {
	if clk == nil {
		clk = clock.Real()
	}
	return &MemoryStore{
		clk:     clk,
		records: make(map[string]Record),
	}
}

func (m *MemoryStore) Claim(_ context.Context, key, fingerprint string, ttl time.Duration) (ClaimOutcome, error) {
	if key == "" {
		return ClaimOutcome{}, errx.New(errx.CodeInvalidArgument, "idempotency: key is required")
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	now := m.clk.Now()

	m.mu.Lock()
	defer m.mu.Unlock()

	if rec, ok := m.records[key]; ok && now.Before(rec.ExpiresAt) {
		if rec.Fingerprint != "" && fingerprint != "" && rec.Fingerprint != fingerprint {
			return ClaimOutcome{}, errx.New(errx.CodeConflict,
				"idempotency: key reused with different request parameters")
		}
		return ClaimOutcome{Claimed: false, Existing: rec}, nil
	}

	rec := Record{
		Key:         key,
		Fingerprint: fingerprint,
		State:       StateInFlight,
		CreatedAt:   now,
		ExpiresAt:   now.Add(ttl),
	}
	m.records[key] = rec
	return ClaimOutcome{Claimed: true, Existing: rec}, nil
}

func (m *MemoryStore) Complete(_ context.Context, key string, payload []byte, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	now := m.clk.Now()

	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.records[key]
	if !ok {
		rec = Record{Key: key, CreatedAt: now}
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)
	rec.State = StateCompleted
	rec.Payload = cp
	rec.ExpiresAt = now.Add(ttl)
	m.records[key] = rec
	return nil
}

func (m *MemoryStore) Release(_ context.Context, key string) error {
	m.mu.Lock()
	delete(m.records, key)
	m.mu.Unlock()
	return nil
}
