// Port of breakdown.ts: phase sweep (laneBreakdown), isToolCall,
// waitsOnUser, turnStats.
package main

import "sort"

var phases = []string{"waiting", "startup", "compaction", "tools", "subagents", "writing", "thinking", "model"}

func phaseIndex(p string) int {
	for i, x := range phases {
		if x == p {
			return i
		}
	}
	return -1
}

type PhaseTotals struct {
	Waiting    float64 `json:"waiting"`
	Startup    float64 `json:"startup"`
	Compaction float64 `json:"compaction"`
	Tools      float64 `json:"tools"`
	Subagents  float64 `json:"subagents"`
	Writing    float64 `json:"writing"`
	Thinking   float64 `json:"thinking"`
	Model      float64 `json:"model"`
}

func (t *PhaseTotals) add(phase string, v float64) {
	switch phase {
	case "waiting":
		t.Waiting += v
	case "startup":
		t.Startup += v
	case "compaction":
		t.Compaction += v
	case "tools":
		t.Tools += v
	case "subagents":
		t.Subagents += v
	case "writing":
		t.Writing += v
	case "thinking":
		t.Thinking += v
	case "model":
		t.Model += v
	}
}

func (t PhaseTotals) get(phase string) float64 {
	switch phase {
	case "waiting":
		return t.Waiting
	case "startup":
		return t.Startup
	case "compaction":
		return t.Compaction
	case "tools":
		return t.Tools
	case "subagents":
		return t.Subagents
	case "writing":
		return t.Writing
	case "thinking":
		return t.Thinking
	case "model":
		return t.Model
	}
	return 0
}

var spanPhases = map[string]string{
	"waiting": "waiting", "startup": "startup", "compaction": "compaction",
	"subagent": "subagents", "command": "tools", "tool": "tools",
	"read": "tools", "edit": "tools", "search": "tools", "web": "tools",
}

type Segment struct {
	Phase string  `json:"phase"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

type interval struct {
	rank       int
	start, end float64
}

func laneBreakdown(turn Turn, lane *string, now float64) ([]Segment, PhaseTotals) {
	var totals PhaseTotals
	segments := []Segment{}
	var ownerStart float64
	var ownerEnd *float64
	if lane == nil {
		ownerStart, ownerEnd = turn.Start, turn.End
	} else {
		found := false
		for _, s := range turn.Spans {
			if s.ID == *lane {
				ownerStart, ownerEnd, found = s.Start, s.End, true
				break
			}
		}
		if !found {
			return segments, totals
		}
	}
	from := ownerStart
	to := from
	if ownerEnd != nil {
		to = *ownerEnd
	} else {
		to = maxFloat(now, ownerStart)
	}
	if to <= from {
		return segments, totals
	}
	var intervals []interval
	add := func(phase string, start float64, end *float64) {
		cs := maxFloat(start, from)
		ce := to
		if end != nil {
			ce = *end
		}
		ce = minFloat(ce, to)
		if ce > cs {
			intervals = append(intervals, interval{rank: phaseIndex(phase), start: cs, end: ce})
		}
	}
	for _, span := range turn.Spans {
		phase, ok := spanPhases[span.Kind]
		if ok && strPtrEq(span.ParentID, lane) && !span.Background {
			add(phase, span.Start, span.End)
		}
	}
	for _, act := range turn.Activity {
		if strPtrEq(act.Lane, lane) {
			add(act.Kind, act.Start, act.End)
		}
	}
	type edge struct {
		at    float64
		rank  int
		delta int
	}
	edges := make([]edge, 0, len(intervals)*2)
	for _, iv := range intervals {
		edges = append(edges, edge{iv.start, iv.rank, 1}, edge{iv.end, iv.rank, -1})
	}
	sort.SliceStable(edges, func(a, b int) bool { return edges[a].at < edges[b].at })
	counts := make([]int, len(phases))
	modelRank := phaseIndex("model")
	cursor := from
	index := 0
	emit := func(until float64) {
		if until <= cursor {
			return
		}
		rank := -1
		for i, c := range counts {
			if c > 0 {
				rank = i
				break
			}
		}
		phase := phases[modelRank]
		if rank >= 0 {
			phase = phases[rank]
		}
		if n := len(segments); n > 0 && segments[n-1].Phase == phase && segments[n-1].End == cursor {
			segments[n-1].End = until
		} else {
			segments = append(segments, Segment{Phase: phase, Start: cursor, End: until})
		}
		totals.add(phase, until-cursor)
		cursor = until
	}
	for index < len(edges) {
		at := edges[index].at
		emit(at)
		for index < len(edges) && edges[index].at == at {
			// Unknown activity kinds get rank -1 (PHASES.indexOf).
			// TS writes counts[-1], a stray property findIndex over
			// 0..len-1 never sees, so the interval has no effect;
			// mirror that instead of indexing counts[-1].
			if edges[index].rank >= 0 {
				counts[edges[index].rank] += edges[index].delta
			}
			index++
		}
	}
	emit(to)
	return segments, totals
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

var notToolCalls = map[string]bool{
	"subagent": true, "thread": true, "waiting": true,
	"startup": true, "compaction": true, "error": true,
}

func isToolCall(span Span) bool { return !notToolCalls[span.Kind] }

func waitsOnUser(span Span, spans []Span, now float64) bool {
	if span.Kind == "waiting" {
		return true
	}
	end := now
	if span.End != nil {
		end = *span.End
	}
	duration := end - span.Start
	if duration <= 0 {
		return false
	}
	var waited float64
	for _, wait := range spans {
		if wait.Kind != "waiting" {
			continue
		}
		waitEnd := now
		if wait.End != nil {
			waitEnd = *wait.End
		}
		v := minFloat(end, waitEnd) - maxFloat(span.Start, wait.Start)
		if v > 0 {
			waited += v
		}
	}
	return waited >= duration/2
}

type TurnStats struct {
	DurationMs     float64     `json:"durationMs"`
	Phases         PhaseTotals `json:"phases"`
	ModelMs        float64     `json:"modelMs"`
	ToolCalls      int         `json:"toolCalls"`
	Subagents      int         `json:"subagents"`
	ChildThreads   int         `json:"childThreads"`
	Errors         int         `json:"errors"`
	SubagentTokens *float64    `json:"subagentTokens"`
}

func turnStats(turn Turn, now float64) TurnStats {
	end := turn.Start
	if turn.End != nil {
		end = *turn.End
	} else {
		end = maxFloat(now, turn.Start)
	}
	errors := 0
	if turn.Status == "failed" {
		errors = 1
	}
	var toolCalls, subagents, childThreads int
	var subagentTokens *float64
	for _, span := range turn.Spans {
		if span.Kind == "thread" {
			if span.ParentID == nil {
				childThreads++
			}
			continue
		}
		if span.ParentID != nil && len(*span.ParentID) >= 7 && (*span.ParentID)[:7] == "thread:" {
			continue
		}
		if span.Kind == "subagent" {
			subagents++
			if span.Tokens != nil {
				if subagentTokens == nil {
					subagentTokens = ptrFloat(*span.Tokens)
				} else {
					*subagentTokens += *span.Tokens
				}
			}
		}
		if isToolCall(span) {
			toolCalls++
		}
		if span.Status == "failed" {
			errors++
		}
	}
	_, totals := laneBreakdown(turn, nil, now)
	return TurnStats{
		DurationMs: end - turn.Start, Phases: totals,
		ModelMs:   totals.Thinking + totals.Writing + totals.Model,
		ToolCalls: toolCalls, Subagents: subagents, ChildThreads: childThreads,
		Errors: errors, SubagentTokens: subagentTokens,
	}
}
