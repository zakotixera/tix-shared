package protocol

import (
	"encoding/json"
	"time"

	"github.com/zakotixera/tix-shared/ctxmeta"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/version"
)

// FrameKind discriminates real-time duplex control/event stream frames.
type FrameKind string

const (
	FrameHello     FrameKind = "hello"
	FrameCommand   FrameKind = "command"
	FrameEvent     FrameKind = "event"
	FrameAck       FrameKind = "ack"
	FrameError     FrameKind = "error"
	FrameHeartbeat FrameKind = "heartbeat"
)

// Standard real-time stream topics shared by control-plane, worker nodes, and MyGo clients.
const (
	TopicNodeDispatch    = "cluster.dispatch"
	TopicNodeHeartbeat   = "cluster.heartbeat"
	TopicTaskState       = "task.state"
	TopicTaskLog         = "task.log"
	TopicStockUpdate     = "catalog.stock"
	TopicOrderLocked     = "order.locked"
	TopicChallengePrompt = "challenge.prompt"
	TopicChallengeSolved = "challenge.solved"
)

// Frame is the multiplexed message unit over WebSocket, SSE, QUIC/TCP node streams,
// or MyGo frontend event bridges.
type Frame struct {
	Kind      FrameKind       `json:"kind"`
	Topic     string          `json:"topic,omitempty"`
	Seq       uint64          `json:"seq"`
	AckSeq    uint64          `json:"ack_seq,omitempty"`
	TenantID  id.ID           `json:"tenant_id,omitempty"`
	NodeID    id.ID           `json:"node_id,omitempty"`
	TraceID   string          `json:"trace_id,omitempty"`
	Timestamp time.Time       `json:"ts"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Error     *errx.Error     `json:"error,omitempty"`
}

// NewFrame marshals payload into a stamped Frame.
func NewFrame(kind FrameKind, topic string, seq uint64, payload any) (Frame, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return Frame{}, errx.Wrap(err, errx.CodeInvalidArgument, "protocol: marshal frame payload")
		}
		raw = b
	}
	return Frame{
		Kind:      kind,
		Topic:     topic,
		Seq:       seq,
		Timestamp: time.Now().UTC(),
		Payload:   raw,
	}, nil
}

// DecodePayload unmarshals f.Payload into target type T.
func DecodePayload[T any](f Frame) (T, error) {
	var out T
	if len(f.Payload) == 0 {
		return out, errx.New(errx.CodeInvalidArgument, "protocol: empty frame payload")
	}
	if err := json.Unmarshal(f.Payload, &out); err != nil {
		return out, errx.Wrap(err, errx.CodeInvalidArgument, "protocol: decode frame payload")
	}
	return out, nil
}

// HelloPayload is exchanged at stream handshake to verify protocol compatibility.
type HelloPayload struct {
	PeerID          id.ID              `json:"peer_id"`
	ClientKind      ctxmeta.ClientKind `json:"client_kind"`
	ProtocolVersion string             `json:"protocol_version"`
	BuildInfo       version.Info       `json:"build_info"`
	ResumeFromSeq   uint64             `json:"resume_from_seq,omitempty"`
	Platforms       []string           `json:"platforms,omitempty"`
}

// VerifyCompatibility checks whether peer HelloPayload satisfies this binary's NodeProtocolVersion.
func (h HelloPayload) VerifyCompatibility() error {
	peerVer, err := version.ParseSemVer(h.ProtocolVersion)
	if err != nil {
		return errx.Wrap(err, errx.CodeInvalidArgument, "protocol: invalid peer protocol_version")
	}
	if !peerVer.CompatibleWith(version.NodeProtocolVersion) {
		return errx.Errorf(errx.CodeUnsupported, "protocol: peer version %s incompatible with required %s",
			peerVer, version.NodeProtocolVersion)
	}
	return nil
}
