package monitor

import (
	"math"
	"testing"
	"time"
)

// "Everything else" is the scheduler's whole input — target = ceiling −
// other — so the split must be right where the miner's duty cycle puts it:
// fully suspended, running hard, and the moment after a restart.
func TestSplitUsage(t *testing.T) {
	const window = 500 * time.Millisecond
	tests := []struct {
		name         string
		total        float64
		minerSeconds float64
		window       time.Duration
		cores        int
		wantOther    float64
		wantMiner    float64
	}{
		// The case a lifetime average got wrong: suspended, the miner used
		// nothing in the window, so all of the load is someone else's.
		{"a suspended miner leaves all the load to everything else", 0.23, 0, window, 12, 0.23, 0},
		// 12 cores × 0.5s = 6 CPU-seconds; 1.5 of them is a quarter.
		{"a miner on a quarter of the machine", 0.50, 1.5, window, 12, 0.25, 0.25},
		{"a miner that is the only thing running", 0.25, 1.5, window, 12, 0, 0.25},
		{"tick rounding past the total never makes everything else negative", 0.24, 1.5, window, 12, 0, 0.24},
		{"a window that was not measured gives the miner nothing", 0.40, 1.0, 0, 12, 0.40, 0},
		{"an unknown core count gives the miner nothing", 0.40, 1.0, window, 0, 0.40, 0},
		{"a counter that went backwards gives the miner nothing", 0.40, -0.2, window, 12, 0.40, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			other, miner := splitUsage(tt.total, tt.minerSeconds, tt.window, tt.cores)
			if math.Abs(other-tt.wantOther) > 1e-9 || math.Abs(miner-tt.wantMiner) > 1e-9 {
				t.Errorf("splitUsage = (other %.3f, miner %.3f), want (%.3f, %.3f)", other, miner, tt.wantOther, tt.wantMiner)
			}
			if math.Abs(other+miner-tt.total) > 1e-9 {
				t.Errorf("other + miner = %.3f, want the total %.3f", other+miner, tt.total)
			}
		})
	}
}
