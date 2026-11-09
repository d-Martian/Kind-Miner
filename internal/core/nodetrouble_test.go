package core

import (
	"strings"
	"testing"
	"time"

	"github.com/d-Martian/Kind-Miner/internal/engine"
)

func TestStartupNote(t *testing.T) {
	at := time.Date(2026, 11, 9, 21, 38, 20, 0, time.UTC)
	const addr = "192.168.8.192:18089"
	tests := []struct {
		name      string
		trouble   engine.NodeTrouble
		wantEmpty bool
		wantWords []string
	}{
		{
			name:      "nothing said about the node yet says nothing",
			wantEmpty: true,
		},
		{
			name:      "a slow node is named, with its ping and what is normal",
			trouble:   engine.NodeTrouble{PingMS: 862.644, At: at},
			wantWords: []string{addr, "863 ms", "under 100 ms", "keeps trying"},
		},
		{
			name:      "slow and failing says both",
			trouble:   engine.NodeTrouble{PingMS: 862.644, Failing: true, At: at},
			wantWords: []string{addr, "863 ms", "keep failing"},
		},
		{
			name:      "failing requests with no ping warning name the node",
			trouble:   engine.NodeTrouble{Failing: true, At: at},
			wantWords: []string{addr, "keep failing"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := startupNote(addr, tt.trouble)
			if tt.wantEmpty {
				if got != "" {
					t.Errorf("note = %q, want none", got)
				}
				return
			}
			for _, w := range tt.wantWords {
				if !strings.Contains(got, w) {
					t.Errorf("note = %q, want it to mention %q", got, w)
				}
			}
			if strings.Contains(got, "862.644") {
				t.Errorf("note = %q shows more precision than a ping deserves", got)
			}
		})
	}
}
