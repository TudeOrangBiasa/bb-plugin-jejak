// Spike CLI core: event input parsing (JSON array or JSONL), per-thread
// grouping, fold output assembly, and the otlp subcommand backing op.
//
// Input event object: the TS TraceEvent shape (trace.ts: seq, createdAt,
// type, scope{kind,turnId?}, data) plus one spike-added field, threadId,
// which selects which per-thread TraceBuilder the event folds into. In the
// real plugin that selection is store.ts createTraceStore: one builder per
// threadId, fed from bb.sdk.threads.events.list({threadId, ...}).
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type inputEvent struct {
	ThreadID  string  `json:"threadId"`
	Seq       float64 `json:"seq"`
	CreatedAt float64 `json:"createdAt"`
	Type      string  `json:"type"`
	Scope     struct {
		Kind   string  `json:"kind"`
		TurnID *string `json:"turnId"`
	} `json:"scope"`
	Data any `json:"data"`
}

func (e inputEvent) toTraceEvent() TraceEvent {
	te := TraceEvent{Seq: e.Seq, CreatedAt: e.CreatedAt, Type: e.Type, Data: e.Data}
	te.Scope.Kind = e.Scope.Kind
	te.Scope.TurnID = e.Scope.TurnID
	return te
}

func parseEvents(raw []byte) ([]inputEvent, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []inputEvent{}, nil
	}
	if trimmed[0] == '[' {
		var arr []inputEvent
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return nil, fmt.Errorf("parsing JSON array input: %w", err)
		}
		if arr == nil {
			arr = []inputEvent{}
		}
		return arr, nil
	}
	events := []inputEvent{}
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e inputEvent
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("parsing event on line %d: %w", i+1, err)
		}
		events = append(events, e)
	}
	return events, nil
}

type SlowestEntry struct {
	ThreadID   string   `json:"threadId"`
	TurnID     string   `json:"turnId"`
	TurnIndex  int      `json:"turnIndex"`
	SpanID     string   `json:"spanId"`
	Kind       string   `json:"kind"`
	Name       string   `json:"name"`
	Detail     string   `json:"detail"`
	DurationMs float64  `json:"durationMs"`
	Status     string   `json:"status"`
	Background bool     `json:"background"`
	ParentID   *string  `json:"parentId"`
	ParentName *string  `json:"parentName"`
	Start      float64  `json:"start"`
	End        *float64 `json:"end"`
}

type foldedThread struct {
	ThreadID  string         `json:"threadId"`
	Turns     []Turn         `json:"turns"`
	TurnStats []TurnStats    `json:"turnStats"`
	Totals    ThreadTotals   `json:"totals"`
	Commands  []CommandStat  `json:"commands"`
	Slowest   []SlowestEntry `json:"slowest"`
	// internal: last event time (stats clock when --now is omitted)
	lastAt float64
}

type foldOutput struct {
	Now     *float64       `json:"now"`
	Events  int            `json:"events"`
	Threads []foldedThread `json:"threads"`
}

type foldOpts struct {
	now      *float64
	commands int
	slowest  int
}

func groupByThread(events []inputEvent) ([]string, map[string][]inputEvent) {
	order := []string{}
	by := map[string][]inputEvent{}
	for _, e := range events {
		if _, ok := by[e.ThreadID]; !ok {
			order = append(order, e.ThreadID)
		}
		by[e.ThreadID] = append(by[e.ThreadID], e)
	}
	return order, by
}

func foldThread(threadID string, events []inputEvent, opts foldOpts) foldedThread {
	builder := NewTraceBuilder()
	tes := make([]TraceEvent, len(events))
	lastAt := 0.0
	for i, e := range events {
		tes[i] = e.toTraceEvent()
		lastAt = maxFloat(lastAt, e.CreatedAt)
	}
	builder.Apply(tes)
	now := lastAt
	if opts.now != nil {
		now = *opts.now
	}
	turns := builder.Snapshot(opts.now)
	stats := make([]TurnStats, len(turns))
	for i, t := range turns {
		stats[i] = turnStats(t, now)
	}
	totals := threadTotals(turns, now)
	commands := commandStats([]threadTurns{{threadID: threadID, turns: turns}}, now, opts.commands)

	// Slowest: report.ts turnReport selection (isToolCall, not waitsOnUser,
	// duration desc, stable) collected per thread instead of per turn.
	slowestAll := []SlowestEntry{}
	for _, turn := range turns {
		byID := map[string]Span{}
		for _, s := range turn.Spans {
			byID[s.ID] = s
		}
		for _, span := range turn.Spans {
			if !isToolCall(span) || waitsOnUser(span, turn.Spans, now) {
				continue
			}
			end := now
			if span.End != nil {
				end = *span.End
			}
			var parentName *string
			if span.ParentID != nil {
				if p, ok := byID[*span.ParentID]; ok {
					parentName = ptrStr(p.Name)
				}
			}
			slowestAll = append(slowestAll, SlowestEntry{
				ThreadID: threadID, TurnID: turn.ID, TurnIndex: turn.Index,
				SpanID: span.ID, Kind: span.Kind, Name: span.Name, Detail: span.Detail,
				DurationMs: end - span.Start, Status: span.Status,
				Background: span.Background, ParentID: span.ParentID,
				ParentName: parentName, Start: span.Start, End: span.End,
			})
		}
	}
	sort.SliceStable(slowestAll, func(a, b int) bool {
		return slowestAll[a].DurationMs > slowestAll[b].DurationMs
	})
	slowest := slowestAll
	if opts.slowest >= 0 && opts.slowest < len(slowest) {
		slowest = slowest[:opts.slowest]
	}
	if slowest == nil {
		slowest = []SlowestEntry{}
	}
	return foldedThread{
		ThreadID: threadID, Turns: turns, TurnStats: stats, Totals: totals,
		Commands: commands, Slowest: slowest, lastAt: lastAt,
	}
}

func foldEvents(events []inputEvent, opts foldOpts) foldOutput {
	order, by := groupByThread(events)
	threads := make([]foldedThread, 0, len(order))
	for _, tid := range order {
		threads = append(threads, foldThread(tid, by[tid], opts))
	}
	return foldOutput{Now: opts.now, Events: len(events), Threads: threads}
}

func otlpForEvents(events []inputEvent, opts foldOpts, thread threadInfo, threadIDFlag *string) (OtlpTraces, error) {
	order, by := groupByThread(events)
	var tid string
	if threadIDFlag != nil {
		tid = *threadIDFlag
	} else if len(order) == 1 {
		tid = order[0]
	} else if len(order) == 0 {
		tid = ""
	} else {
		return OtlpTraces{}, fmt.Errorf("input contains %d threads; pass --thread-id to select one", len(order))
	}
	thread.ID = tid
	ft := foldThread(tid, by[tid], opts)
	now := ft.lastAt
	if opts.now != nil {
		now = *opts.now
	}
	return toOtlp(thread, ft.Turns, now, threadVersion), nil
}

var threadVersion = "1.0.0"
