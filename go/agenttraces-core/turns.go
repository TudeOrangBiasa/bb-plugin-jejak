// Folded-turn entry points used by the plugin shim (lib/gocore.ts).
//
// store.ts retains only TraceBuilder state (folded turns via snapshot()),
// not raw events, so the production wiring cannot recompute fold per call
// from retained data. What the store does hand to server.ts on every read
// is Turn[] (the exact JSON shape below). These subcommands therefore take
// folded turns on stdin and reuse the same pure Go functions the event
// fold uses: turnStats / threadTotals / commandStats (breakdown.go /
// insights.go) and toOtlp (otlp.go). Input and output are one JSON object;
// errors go to stderr with exit 2 via main.
package main

import (
	"encoding/json"
	"fmt"
)

type turnsThreadInput struct {
	ThreadID string `json:"threadId"`
	Turns    []Turn `json:"turns"`
}

type analyzeInput struct {
	Now      float64            `json:"now"`
	Commands *int               `json:"commands,omitempty"`
	Threads  []turnsThreadInput `json:"threads"`
}

type analyzeThreadOutput struct {
	ThreadID  string        `json:"threadId"`
	TurnStats []TurnStats   `json:"turnStats"`
	Totals    ThreadTotals  `json:"totals"`
	Commands  []CommandStat `json:"commands"`
}

type analyzeOutput struct {
	Now     float64               `json:"now"`
	Threads []analyzeThreadOutput `json:"threads"`
	// Commands merged across every input thread, as TS commandStats does
	// for project-wide stats. Per-thread entries carry their own commands.
	Commands []CommandStat `json:"commands"`
}

func analyzeTurns(in analyzeInput) analyzeOutput {
	limit := 50
	if in.Commands != nil {
		limit = *in.Commands
	}
	out := analyzeOutput{Now: in.Now, Threads: []analyzeThreadOutput{}}
	all := make([]threadTurns, 0, len(in.Threads))
	for _, th := range in.Threads {
		all = append(all, threadTurns{threadID: th.ThreadID, turns: th.Turns})
		turns := th.Turns
		if turns == nil {
			turns = []Turn{}
		}
		stats := make([]TurnStats, len(turns))
		for i, t := range turns {
			stats[i] = turnStats(t, in.Now)
		}
		out.Threads = append(out.Threads, analyzeThreadOutput{
			ThreadID:  th.ThreadID,
			TurnStats: stats,
			Totals:    threadTotals(turns, in.Now),
			Commands:  commandStats([]threadTurns{{threadID: th.ThreadID, turns: turns}}, in.Now, limit),
		})
	}
	out.Commands = commandStats(all, in.Now, limit)
	return out
}

type otlpTurnsThreadInput struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	ProjectID  *string `json:"projectId"`
	ProviderID *string `json:"providerId"`
}

type otlpTurnsInput struct {
	Now     float64              `json:"now"`
	Version string               `json:"version"`
	Thread  otlpTurnsThreadInput `json:"thread"`
	Turns   []Turn               `json:"turns"`
}

func otlpForTurns(in otlpTurnsInput) OtlpTraces {
	version := in.Version
	if version == "" {
		version = threadVersion
	}
	info := threadInfo{
		ID:         in.Thread.ID,
		Title:      in.Thread.Title,
		ProjectID:  in.Thread.ProjectID,
		ProviderID: in.Thread.ProviderID,
	}
	turns := in.Turns
	if turns == nil {
		turns = []Turn{}
	}
	return toOtlp(info, turns, in.Now, version)
}

func decodeOneJSON(raw []byte, v any) error {
	if len(trimSpace(raw)) == 0 {
		return fmt.Errorf("empty input")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("parsing JSON input: %w", err)
	}
	return nil
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t' || b[0] == '\n' || b[0] == '\r') {
		b = b[1:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\t' || b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}
