// Package audit provides a PII/secret-redacting, SHA-256 hash-chained security
// and operation audit trail for multi-tenant SaaS actions, credential accesses,
// node dispatches, and platform order submissions.
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/ctxmeta"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/logx"
	"github.com/zakotixera/tix-shared/secret"
)

// Outcome classifies whether an audited operation succeeded, was denied, or failed.
type Outcome string

const (
	OutcomeAllow Outcome = "allow"
	OutcomeDeny  Outcome = "deny"
	OutcomeError Outcome = "error"
)

// Event is an immutable, hash-chained audit log record.
type Event struct {
	ID           id.ID             `json:"id"`
	Seq          uint64            `json:"seq"`
	TenantID     id.ID             `json:"tenant_id,omitempty"`
	WorkspaceID  id.ID             `json:"workspace_id,omitempty"`
	ActorID      id.ID             `json:"actor_id,omitempty"`
	NodeID       id.ID             `json:"node_id,omitempty"`
	Action       string            `json:"action"`
	ResourceKind string            `json:"resource_kind"`
	ResourceID   string            `json:"resource_id,omitempty"`
	Outcome      Outcome           `json:"outcome"`
	TraceID      string            `json:"trace_id,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
	Timestamp    time.Time         `json:"timestamp"`
	PrevHash     string            `json:"prev_hash"`
	Hash         string            `json:"hash"`
}

// Draft supplies caller-provided event attributes before context enrichment and hash chaining.
type Draft struct {
	TenantID     id.ID
	ActorID      id.ID
	Action       string
	ResourceKind string
	ResourceID   string
	Outcome      Outcome
	Metadata     map[string]string
}

// Sink persists or forwards finalized audit Events.
type Sink interface {
	WriteAudit(ctx context.Context, ev Event) error
}

// Recorder enriches Drafts from ctxmeta, scrubs sensitive metadata keys, chains
// SHA-256 integrity digests, and writes to Sink.
type Recorder struct {
	clk  clock.Clock
	sink Sink

	mu       sync.Mutex
	seq      uint64
	lastHash string
}

const genesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// NewRecorder initializes a hash-chaining audit Recorder.
func NewRecorder(sink Sink, clk clock.Clock) *Recorder {
	if clk == nil {
		clk = clock.Real()
	}
	return &Recorder{
		clk:      clk,
		sink:     sink,
		lastHash: genesisHash,
	}
}

// Record stamps, redacts, hash-chains, and emits an audit Event.
func (r *Recorder) Record(ctx context.Context, d Draft) (Event, error) {
	if strings.TrimSpace(d.Action) == "" || strings.TrimSpace(d.ResourceKind) == "" {
		return Event{}, errx.New(errx.CodeInvalidArgument, "audit: Action and ResourceKind are required")
	}
	cm := ctxmeta.From(ctx)
	tenID := d.TenantID
	if tenID.IsZero() {
		tenID = cm.TenantID
	}
	actorID := d.ActorID
	if actorID.IsZero() {
		actorID = cm.UserID
	}
	outcome := d.Outcome
	if outcome == "" {
		outcome = OutcomeAllow
	}

	var scrubbed map[string]string
	if len(d.Metadata) > 0 {
		scrubbed = make(map[string]string, len(d.Metadata))
		for k, v := range d.Metadata {
			if logx.IsSensitiveKey(k) {
				scrubbed[k] = secret.RedactedPlaceholder
			} else {
				scrubbed[k] = v
			}
		}
	}

	now := r.clk.Now().UTC()
	evID, err := id.NewAt(id.PrefixEvent, now)
	if err != nil {
		return Event{}, err
	}

	r.mu.Lock()
	r.seq++
	ev := Event{
		ID:           evID,
		Seq:          r.seq,
		TenantID:     tenID,
		WorkspaceID:  cm.WorkspaceID,
		ActorID:      actorID,
		NodeID:       cm.NodeID,
		Action:       d.Action,
		ResourceKind: d.ResourceKind,
		ResourceID:   d.ResourceID,
		Outcome:      outcome,
		TraceID:      cm.TraceID,
		Metadata:     scrubbed,
		Timestamp:    now,
		PrevHash:     r.lastHash,
	}
	ev.Hash = computeEventHash(ev)
	r.lastHash = ev.Hash
	r.mu.Unlock()

	if r.sink != nil {
		if err := r.sink.WriteAudit(ctx, ev); err != nil {
			return ev, err
		}
	}
	return ev, nil
}

// VerifyChain validates sequential linkage and cryptographic SHA-256 digests
// across an ordered slice of audit Events, detecting tampering, deletion, or reordering.
func VerifyChain(events []Event) error {
	if len(events) == 0 {
		return nil
	}
	expectedPrev := events[0].PrevHash
	expectedSeq := events[0].Seq
	for i, ev := range events {
		if ev.Seq != expectedSeq {
			return errx.Errorf(errx.CodeConflict, "audit: sequence gap at index %d (got %d, expected %d)", i, ev.Seq, expectedSeq)
		}
		if ev.PrevHash != expectedPrev {
			return errx.Errorf(errx.CodeConflict, "audit: broken hash chain link at seq %d", ev.Seq)
		}
		if got := computeEventHash(ev); got != ev.Hash {
			return errx.Errorf(errx.CodeConflict, "audit: tampered event payload detected at seq %d", ev.Seq)
		}
		expectedPrev = ev.Hash
		expectedSeq++
	}
	return nil
}

func computeEventHash(ev Event) string {
	metaPairs := make([]string, 0, len(ev.Metadata))
	for k, v := range ev.Metadata {
		metaPairs = append(metaPairs, k+"="+v)
	}
	slices.Sort(metaPairs)

	canonical := fmt.Sprintf("%d|%s|%s|%s|%s|%s|%s|%s|%s|%d|%s|%s",
		ev.Seq,
		ev.ID,
		ev.TenantID,
		ev.ActorID,
		ev.NodeID,
		ev.Action,
		ev.ResourceKind,
		ev.ResourceID,
		ev.Outcome,
		ev.Timestamp.UTC().UnixNano(),
		strings.Join(metaPairs, "&"),
		ev.PrevHash,
	)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// MemorySink retains recorded audit Events in memory for testing and edge inspection.
type MemorySink struct {
	mu     sync.Mutex
	events []Event
}

func NewMemorySink() *MemorySink { return &MemorySink{} }

func (m *MemorySink) WriteAudit(_ context.Context, ev Event) error {
	m.mu.Lock()
	m.events = append(m.events, ev)
	m.mu.Unlock()
	return nil
}

func (m *MemorySink) Events() []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.events)
}
