package quality

import (
	"testing"
	"time"
)

func TestSweepTargetsResolvesOpenAlerts(t *testing.T) {
	store := &fakeStore{}
	analyzer := NewAnalyzer(Options{QueueSize: 8, TargetTTL: time.Minute}, store)
	target := Target{Type: TargetStation, ID: 42, Direction: DirectionIngest}
	state := addState(analyzer, target)
	now := time.Now().UTC()
	state.lastFeedAt = now.Add(-2 * time.Minute)
	state.alerts["quality.no_data"] = &alertState{open: true}
	analyzer.openAlerts = 1

	analyzer.sweepTargets(now)

	if len(analyzer.targets) != 0 {
		t.Fatalf("targets = %d, want 0 sau sweep", len(analyzer.targets))
	}
	if analyzer.openAlerts != 0 {
		t.Fatalf("openAlerts = %d, want 0", analyzer.openAlerts)
	}
	if store.resolvedCount("quality.no_data") != 1 {
		t.Fatalf("resolved = %d, want 1 khi target hết TTL", store.resolvedCount("quality.no_data"))
	}
}

func TestResolveWindowsDelaysResolve(t *testing.T) {
	store := &fakeStore{}
	analyzer := NewAnalyzer(Options{QueueSize: 8, AlertWindows: 3, ResolveWindows: 6}, store)
	target := Target{Type: TargetStation, ID: 7, Direction: DirectionIngest}
	state := addState(analyzer, target)
	now := time.Now().UTC()
	state.frames = 10
	state.lastDataAt = now.Add(-31 * time.Second)
	state.lastFeedAt = state.lastDataAt

	for i := 0; i < 3; i++ {
		analyzer.evaluate(now.Add(time.Duration(i) * time.Second))
	}
	if store.alertCount("quality.no_data") != 1 {
		t.Fatalf("alert chưa mở sau 3 cửa sổ")
	}

	state.lastDataAt = now
	for i := 0; i < 5; i++ {
		analyzer.evaluate(now.Add(time.Duration(10+i) * time.Second))
	}
	if store.resolvedCount("quality.no_data") != 0 {
		t.Fatalf("alert bị đóng sớm trước ResolveWindows=6")
	}
	analyzer.evaluate(now.Add(16 * time.Second))
	if store.resolvedCount("quality.no_data") != 1 {
		t.Fatalf("alert chưa đóng sau 6 cửa sổ OK")
	}
}
