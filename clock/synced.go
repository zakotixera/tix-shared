package clock

import (
	"context"
	"sync"
	"time"
)

// Sample captures a single clock probe exchange against an upstream platform or NTP peer.
type Sample struct {
	LocalSend  time.Time     `json:"local_send"`
	ServerTime time.Time     `json:"server_time"`
	LocalRecv  time.Time     `json:"local_recv"`
	RTT        time.Duration `json:"rtt"`
	Offset     time.Duration `json:"offset"`
}

// SyncedClock wraps a base local Clock and maintains a sliding window of remote
// server clock observations, selecting the minimum-RTT sample to minimize
// asymmetric network queuing bias.
type SyncedClock struct {
	base       Clock
	maxSamples int
	maxAge     time.Duration

	mu      sync.RWMutex
	samples []Sample
	best    Sample
	hasBest bool
}

// NewSynced creates a SyncedClock backed by base (defaults to Real() if nil).
func NewSynced(base Clock, windowSize int, maxSampleAge time.Duration) *SyncedClock {
	if base == nil {
		base = Real()
	}
	if windowSize <= 0 {
		windowSize = 8
	}
	if maxSampleAge <= 0 {
		maxSampleAge = 5 * time.Minute
	}
	return &SyncedClock{
		base:       base,
		maxSamples: windowSize,
		maxAge:     maxSampleAge,
		samples:    make([]Sample, 0, windowSize),
	}
}

// RecordSample records an upstream probe (localSend -> serverObserved -> localRecv)
// and updates the active offset estimate using minimum-RTT filtering.
func (s *SyncedClock) RecordSample(localSend, serverObserved, localRecv time.Time) Sample {
	rtt := localRecv.Sub(localSend)
	if rtt < 0 {
		rtt = 0
	}
	midpoint := localSend.Add(rtt / 2)
	offset := serverObserved.Sub(midpoint)
	sample := Sample{
		LocalSend:  localSend,
		ServerTime: serverObserved,
		LocalRecv:  localRecv,
		RTT:        rtt,
		Offset:     offset,
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cutoff := localRecv.Add(-s.maxAge)
	kept := s.samples[:0]
	for _, prev := range s.samples {
		if !prev.LocalRecv.Before(cutoff) {
			kept = append(kept, prev)
		}
	}
	if len(kept) >= s.maxSamples {
		kept = kept[len(kept)-s.maxSamples+1:]
	}
	kept = append(kept, sample)
	s.samples = kept

	best := kept[0]
	for i := 1; i < len(kept); i++ {
		if kept[i].RTT <= best.RTT {
			best = kept[i]
		}
	}
	s.best = best
	s.hasBest = true
	return sample
}

// Offset returns the estimated (serverTime - localTime) delta.
func (s *SyncedClock) Offset() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.hasBest {
		return 0
	}
	return s.best.Offset
}

// BestRTT returns the minimum RTT among active samples, or 0 if unsynced.
func (s *SyncedClock) BestRTT() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.hasBest {
		return 0
	}
	return s.best.RTT
}

// Synced reports whether at least one valid sample is active.
func (s *SyncedClock) Synced() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hasBest
}

// Now returns the estimated current remote server time.
func (s *SyncedClock) Now() time.Time {
	return s.base.Now().Add(s.Offset())
}

// Since returns the elapsed server-adjusted duration since t.
func (s *SyncedClock) Since(t time.Time) time.Duration {
	return s.Now().Sub(t)
}

// Until returns the remaining server-adjusted duration until t.
func (s *SyncedClock) Until(t time.Time) time.Duration {
	return t.Sub(s.Now())
}

// Sleep waits for d on the underlying base clock.
func (s *SyncedClock) Sleep(ctx context.Context, d time.Duration) error {
	return s.base.Sleep(ctx, d)
}

// LocalFireTime converts a target upstream release timestamp into the exact local
// wall-clock timestamp at which a request should depart so it arrives right at
// targetServerTime minus extraLead (compensating for server offset and one-way RTT/2).
func (s *SyncedClock) LocalFireTime(targetServerTime time.Time, extraLead time.Duration) time.Time {
	s.mu.RLock()
	offset := time.Duration(0)
	oneWay := time.Duration(0)
	if s.hasBest {
		offset = s.best.Offset
		oneWay = s.best.RTT / 2
	}
	s.mu.RUnlock()

	return targetServerTime.Add(-offset).Add(-oneWay).Add(-extraLead)
}
