package telemetry

import (
	"context"
	"errors"
	"testing"
)

func TestMemoryProviderMetricsAndSpans(t *testing.T) {
	mp := NewMemoryProvider(2)
	meter := mp.Meter("spi")
	reqs := meter.Counter("requests_total")
	active := meter.Gauge("active_tasks")
	rtt := meter.Histogram("rtt_ms")

	reqs.Add(1, KV("platform", "bilishow"), KV("op", "prepare"))
	reqs.Add(2, KV("op", "prepare"), KV("platform", "bilishow"))
	active.Set(14)
	rtt.Record(20, KV("platform", "bilishow"))
	rtt.Record(40, KV("platform", "bilishow"))

	tr := mp.Tracer("worker")
	_, sp1 := tr.Start(context.Background(), "probe-1")
	sp1.End()
	_, sp2 := tr.Start(context.Background(), "probe-2")
	sp2.RecordError(errors.New("stock out"))
	sp2.End()
	_, sp3 := tr.Start(context.Background(), "probe-3")
	sp3.End()

	snap := mp.Snapshot()
	if got := snap.Counters["spi.requests_total{op=prepare,platform=bilishow}"]; got != 3 {
		t.Fatalf("counter = %d, want 3 (map=%v)", got, snap.Counters)
	}
	if snap.Gauges["spi.active_tasks"] != 14 {
		t.Fatalf("gauge = %v, want 14", snap.Gauges["spi.active_tasks"])
	}
	h := snap.Histograms["spi.rtt_ms{platform=bilishow}"]
	if h.Count != 2 || h.Min != 20 || h.Max != 40 || h.Mean != 30 {
		t.Fatalf("unexpected histogram: %+v", h)
	}
	if len(snap.Spans) != 2 || snap.Spans[0].Name != "probe-2" || snap.Spans[1].Name != "probe-3" {
		t.Fatalf("unexpected retained spans: %+v", snap.Spans)
	}
}
