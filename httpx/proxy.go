package httpx

import (
	"hash/fnv"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
)

// ProxyPool manages outbound HTTP/SOCKS5 proxy endpoints with sticky account
// affinity and automatic cooldown quarantine on upstream IP blocks.
type ProxyPool struct {
	clk     clock.Clock
	entries []*proxyEntry
	rr      atomic.Uint64

	mu        sync.RWMutex
	blockedTo map[string]time.Time
}

type proxyEntry struct {
	raw    string
	parsed *url.URL
}

// NewProxyPool parses rawURLs into a ProxyPool. An empty slice represents direct egress.
func NewProxyPool(rawURLs []string, clk clock.Clock) (*ProxyPool, error) {
	if clk == nil {
		clk = clock.Real()
	}
	entries := make([]*proxyEntry, 0, len(rawURLs))
	for _, raw := range rawURLs {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, errx.Errorf(errx.CodeInvalidArgument, "httpx: invalid proxy URL %q", raw)
		}
		entries = append(entries, &proxyEntry{raw: raw, parsed: u})
	}
	return &ProxyPool{
		clk:       clk,
		entries:   entries,
		blockedTo: make(map[string]time.Time),
	}, nil
}

// Select chooses a healthy proxy URL. When affinityKey is non-empty (e.g. account ID),
// Select consistently hashes affinityKey to keep account egress IP stable unless quarantined.
// Returns (nil, nil) if the pool was configured with zero proxies (direct connection).
func (p *ProxyPool) Select(affinityKey string) (*url.URL, error) {
	n := len(p.entries)
	if n == 0 {
		return nil, nil
	}

	var start int
	if affinityKey != "" {
		h := fnv.New32a()
		_, _ = h.Write([]byte(affinityKey))
		start = int(h.Sum32() % uint32(n))
	} else {
		start = int((p.rr.Add(1) - 1) % uint64(n))
	}

	now := p.clk.Now()
	p.mu.RLock()
	defer p.mu.RUnlock()

	for i := 0; i < n; i++ {
		cand := p.entries[(start+i)%n]
		if until, blocked := p.blockedTo[cand.raw]; blocked && now.Before(until) {
			continue
		}
		cp := *cand.parsed
		return &cp, nil
	}
	return nil, errx.New(errx.CodeProxyBlocked, "httpx: all configured proxies are in cooldown")
}

// ReportBlocked places proxyURL into quarantine for cooldown duration.
func (p *ProxyPool) ReportBlocked(proxyURL *url.URL, cooldown time.Duration) {
	if p == nil || proxyURL == nil || cooldown <= 0 {
		return
	}
	target := proxyURL.String()
	until := p.clk.Now().Add(cooldown)

	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.entries {
		if e.raw == target || e.parsed.Host == proxyURL.Host {
			p.blockedTo[e.raw] = until
		}
	}
}
