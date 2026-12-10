package id

import (
	"fmt"
	"sync"
	"time"
)

const (
	// Custom epoch: 2026-01-01T00:00:00Z in Unix milliseconds.
	snowflakeEpochMs int64 = 1767225600000

	nodeBits     = 10
	sequenceBits = 12

	maxNodeID   = (1 << nodeBits) - 1     // 1023
	maxSequence = (1 << sequenceBits) - 1 // 4095

	nodeShift = sequenceBits
	timeShift = nodeBits + sequenceBits
)

// Snowflake generates unique, monotonically increasing 64-bit integers per cluster node
// (41-bit timestamp ms + 10-bit node ID + 12-bit per-ms sequence = 4,096,000 IDs/sec/node).
type Snowflake struct {
	mu     sync.Mutex
	nodeID int64
	lastMs int64
	seq    int64
	nowMs  func() int64
}

// NewSnowflake creates a Snowflake generator for nodeID in [0, 1023].
func NewSnowflake(nodeID uint16) (*Snowflake, error) {
	if nodeID > maxNodeID {
		return nil, fmt.Errorf("id: snowflake nodeID %d exceeds maximum %d", nodeID, maxNodeID)
	}
	return &Snowflake{
		nodeID: int64(nodeID),
		nowMs:  func() int64 { return time.Now().UnixMilli() },
	}, nil
}

// Next returns the next strictly increasing 64-bit Snowflake ID.
// If the system wall clock jumps backward slightly, Next pins to the logical
// high-water millisecond and advances sequence rather than emitting duplicate IDs.
func (s *Snowflake) Next() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowMs()
	if now < s.lastMs {
		now = s.lastMs
	}

	if now == s.lastMs {
		s.seq = (s.seq + 1) & maxSequence
		if s.seq == 0 {
			for now <= s.lastMs {
				now = s.nowMs()
				if now <= s.lastMs {
					// Advance logical ms if wall clock hasn't ticked yet under burst load.
					now = s.lastMs + 1
				}
			}
		}
	} else {
		s.seq = 0
	}

	s.lastMs = now
	elapsed := now - snowflakeEpochMs
	if elapsed < 0 {
		elapsed = 0
	}
	return (elapsed << timeShift) | (s.nodeID << nodeShift) | s.seq
}
