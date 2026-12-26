package quality

import (
	"math"
	"testing"
)

func TestARPDeltaClampedToStoredColumnLimit(t *testing.T) {
	state := newTargetState(Target{Type: TargetStation, ID: 1, Direction: DirectionIngest})
	state.applyMessage(messageInfo{Number: 1005, HasARP: true, ARPX: 2_000_000_000_000, ARPY: 0, ARPZ: 0}, 10)
	state.applyMessage(messageInfo{Number: 1005, HasARP: true, ARPX: -2_000_000_000_000, ARPY: 0, ARPZ: 0}, 10)
	if !state.hasARPDelta {
		t.Fatal("expected hasARPDelta")
	}
	if state.arpDeltaM != maxStoredARPDeltaM {
		t.Fatalf("arpDeltaM = %v, want clamp %v", state.arpDeltaM, maxStoredARPDeltaM)
	}
	if math.IsNaN(state.arpDeltaM) || math.IsInf(state.arpDeltaM, 0) {
		t.Fatal("arpDeltaM must be finite")
	}

	// Giá trị nhỏ hợp lệ phải giữ nguyên (không clamp bừa).
	normal := newTargetState(Target{Type: TargetStation, ID: 2, Direction: DirectionIngest})
	normal.applyMessage(messageInfo{Number: 1005, HasARP: true, ARPX: 1_000_000, ARPY: 0, ARPZ: 0}, 10)
	normal.applyMessage(messageInfo{Number: 1005, HasARP: true, ARPX: 1_000_300, ARPY: 0, ARPZ: 0}, 10)
	if normal.arpDeltaM != 0.3 {
		t.Fatalf("normal arpDeltaM = %v, want 0.3", normal.arpDeltaM)
	}
}
