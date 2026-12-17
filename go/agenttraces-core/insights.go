// Port of insights.ts signatureOf / commandStats / threadTotals.
// compareTurns is intentionally not ported here (see spike report).
package main

import (
	"regexp"
	"sort"
	"strings"
)

var subcommandPrograms = map[string]bool{
	"git": true, "gh": true, "npm": true, "pnpm": true, "yarn": true,
	"bun": true, "npx": true, "bunx": true, "docker": true, "kubectl": true,
	"cargo": true, "go": true, "bb": true, "make": true, "uv": true,
	"pip": true, "pip3": true, "brew": true, "terraform": true, "aws": true,
	"gcloud": true, "mvn": true, "gradle": true, "dotnet": true,
	"bundle": true, "poetry": true, "rails": true,
}
var scriptRunners = map[string]bool{
	"node": true, "python": true, "python3": true, "ruby": true,
	"bash": true, "sh": true, "zsh": true, "deno": true, "tsx": true, "ts-node": true,
}
var wrappers = map[string]bool{
	"timeout": true, "time": true, "nice": true, "env": true, "sudo": true,
	"nohup": true, "stdbuf": true, "exec": true, "command": true,
}
var shells = map[string]bool{"bash": true, "sh": true, "zsh": true}
var runSubcommands = map[string]bool{"run": true, "exec": true, "x": true, "dlx": true}
var twoLevelPrograms = map[string]bool{"bb": true, "gh": true, "gcloud": true, "aws": true, "az": true}
var valuedOptions = map[string]map[string]bool{
	"git":     {"-C": true, "-c": true, "--git-dir": true, "--work-tree": true},
	"pnpm":    {"-C": true, "--dir": true, "--filter": true, "-F": true},
	"npm":     {"--prefix": true, "-w": true, "--workspace": true},
	"yarn":    {"--cwd": true},
	"docker":  {"-H": true, "--context": true},
	"kubectl": {"-n": true, "--namespace": true, "--context": true},
	"make":    {"-C": true, "-f": true},
	"go":      {"-C": true},
}

var redirectionRe = regexp.MustCompile(`^(\d*[<>]|&>)`)
var inlineShellRe = regexp.MustCompile(`^-[a-z]*c$`)
var wrapperArgRe = regexp.MustCompile(`^[\d.]+[smhd]?$`)

func signatureOfWords(words []string, depth int) string {
	rest := make([]string, 0, len(words))
	for _, w := range words {
		if !redirectionRe.MatchString(w) {
			rest = append(rest, w)
		}
	}
	for len(rest) > 0 && wrappers[basename(rest[0])] {
		rest = rest[1:]
		for len(rest) > 0 && (strings.HasPrefix(rest[0], "-") || wrapperArgRe.MatchString(rest[0])) {
			rest = rest[1:]
		}
	}
	program := ""
	if len(rest) > 0 {
		program = basename(rest[0])
	}
	if program == "" {
		return "shell"
	}
	var args []string
	if len(rest) > 1 {
		args = rest[1:]
	}
	if subcommandPrograms[program] {
		valued := valuedOptions[program]
		var bare []string
		for i, w := range args {
			prev := ""
			if i > 0 {
				prev = args[i-1]
			}
			if !strings.HasPrefix(w, "-") && !valued[prev] {
				bare = append(bare, w)
			}
		}
		if len(bare) == 0 {
			return program
		}
		sub := bare[0]
		next := ""
		if len(bare) > 1 {
			next = bare[1]
		}
		twoLevels := runSubcommands[sub] || twoLevelPrograms[program]
		if twoLevels && next != "" {
			return program + " " + sub + " " + next
		}
		return program + " " + sub
	}
	inline := -1
	for i, w := range args {
		if inlineShellRe.MatchString(w) {
			inline = i
			break
		}
	}
	if shells[program] && inline >= 0 && inline+1 < len(args) && args[inline+1] != "" && depth < 2 {
		return signatureOfWords(commandWords(args[inline+1]), depth+1)
	}
	if scriptRunners[program] {
		for i, w := range args {
			if w == "-m" {
				if i+1 < len(args) && args[i+1] != "" {
					return program + " -m " + args[i+1]
				}
				break
			}
		}
		for _, w := range args {
			if w == "-e" || w == "-c" || w == "--eval" {
				return program + " -e"
			}
		}
		for _, w := range args {
			if !strings.HasPrefix(w, "-") {
				if w != "" {
					return program + " " + basename(w)
				}
				break
			}
		}
		return program + " (inline)"
	}
	return program
}

func signatureOf(span Span, byID map[string]Span) *string {
	return signatureOfVisited(span, byID, map[string]bool{})
}

// signatureOfVisited adds a visited set keyed by span ID along the
// launchedBy chain. TS signatureOf has no such guard and stack-
// overflows on a launchedBy cycle (RangeError in node); production
// folds point launchedBy at an earlier launcher, so acyclic chains
// resolve exactly as TS. On a cycle the revisited span returns nil
// to its immediate caller (a self-launch then yields the
// "background task" fallback), a deliberate divergence from TS to
// avoid a crash on crafted input.
func signatureOfVisited(span Span, byID map[string]Span, visited map[string]bool) *string {
	if visited[span.ID] {
		return nil
	}
	visited[span.ID] = true
	if !isToolCall(span) {
		return nil
	}
	switch span.Kind {
	case "command":
		words := commandWords(span.Detail)
		if len(words) > 0 || span.Name == "" || span.Name == "shell" {
			return ptrStr(signatureOfWords(words, 0))
		}
		return ptrStr(span.Name)
	case "background":
		var source *string
		if span.LaunchedBy != nil {
			if launcher, ok := byID[*span.LaunchedBy]; ok {
				source = signatureOfVisited(launcher, byID, visited)
			}
		}
		if source != nil {
			return ptrStr(*source + " (background)")
		}
		return ptrStr("background task")
	case "tool", "web":
		return ptrStr(span.Name)
	default:
		n := span.Name
		if n == "" {
			n = span.Kind
		}
		return ptrStr(n)
	}
}

type SlowestRef struct {
	ThreadID   string  `json:"threadId"`
	TurnID     string  `json:"turnId"`
	TurnIndex  int     `json:"turnIndex"`
	SpanID     string  `json:"spanId"`
	DurationMs float64 `json:"durationMs"`
}

type CommandStat struct {
	Signature string     `json:"signature"`
	Count     int        `json:"count"`
	TotalMs   float64    `json:"totalMs"`
	MaxMs     float64    `json:"maxMs"`
	Failures  int        `json:"failures"`
	Slowest   SlowestRef `json:"slowest"`
	AvgMs     float64    `json:"avgMs"`
	Threads   int        `json:"threads"`
}

type threadTurns struct {
	threadID string
	turns    []Turn
}

func commandStats(threads []threadTurns, now float64, limit int) []CommandStat {
	type acc struct {
		stat      CommandStat
		threadIDs map[string]bool
	}
	rowsMap := map[string]*acc{}
	var order []string
	for _, th := range threads {
		for _, turn := range th.turns {
			byID := map[string]Span{}
			for _, s := range turn.Spans {
				byID[s.ID] = s
			}
			for _, span := range turn.Spans {
				if span.ParentID != nil && strings.HasPrefix(*span.ParentID, "thread:") {
					continue
				}
				sig := signatureOf(span, byID)
				if sig == nil || *sig == "" {
					continue // TS insights.ts accumulate(): falsy signature skipped
				}
				end := now
				if span.End != nil {
					end = *span.End
				}
				durationMs := maxFloat(0, end-span.Start)
				row, ok := rowsMap[*sig]
				if !ok {
					row = &acc{
						stat: CommandStat{
							Signature: *sig, MaxMs: -1,
							Slowest: SlowestRef{ThreadID: th.threadID, TurnID: turn.ID, TurnIndex: turn.Index, SpanID: span.ID, DurationMs: durationMs},
						},
						threadIDs: map[string]bool{},
					}
					rowsMap[*sig] = row
					order = append(order, *sig)
				}
				row.stat.Count++
				row.stat.TotalMs += durationMs
				if span.Status == "failed" {
					row.stat.Failures++
				}
				row.threadIDs[th.threadID] = true
				if durationMs > row.stat.MaxMs {
					row.stat.MaxMs = durationMs
					row.stat.Slowest = SlowestRef{ThreadID: th.threadID, TurnID: turn.ID, TurnIndex: turn.Index, SpanID: span.ID, DurationMs: durationMs}
				}
			}
		}
	}
	rows := make([]CommandStat, 0, len(order))
	for _, sig := range order {
		row := rowsMap[sig]
		st := row.stat
		st.MaxMs = maxFloat(0, st.MaxMs)
		if st.Count > 0 {
			st.AvgMs = st.TotalMs / float64(st.Count)
		}
		st.Threads = len(row.threadIDs)
		rows = append(rows, st)
	}
	sort.SliceStable(rows, func(a, b int) bool {
		if rows[a].TotalMs != rows[b].TotalMs {
			return rows[a].TotalMs > rows[b].TotalMs
		}
		return rows[a].Count > rows[b].Count
	})
	// TS finalize() uses slice(0, limit): a negative limit drops
	// that many rows from the end (slice(0, -5) on 7 rows keeps 2),
	// it does not clamp to 0. Mirror that, floored at empty.
	effective := limit
	if effective < 0 {
		effective = len(rows) + limit
		if effective < 0 {
			effective = 0
		}
	}
	if effective < len(rows) {
		rows = rows[:effective]
	}
	if rows == nil {
		rows = []CommandStat{}
	}
	return rows
}

type ThreadTotals struct {
	Turns         int         `json:"turns"`
	ActiveMs      float64     `json:"activeMs"`
	Phases        PhaseTotals `json:"phases"`
	ToolCalls     int         `json:"toolCalls"`
	Subagents     int         `json:"subagents"`
	Errors        int         `json:"errors"`
	LongestTurnMs float64     `json:"longestTurnMs"`
	RunningSince  *float64    `json:"runningSince"`
	LastTurnAt    *float64    `json:"lastTurnAt"`
}

func threadTotals(turns []Turn, now float64) ThreadTotals {
	totals := ThreadTotals{Turns: len(turns)}
	if len(turns) > 0 {
		totals.LastTurnAt = ptrFloat(turns[len(turns)-1].Start)
	}
	for _, turn := range turns {
		stats := turnStats(turn, now)
		totals.ActiveMs += stats.DurationMs
		totals.LongestTurnMs = maxFloat(totals.LongestTurnMs, stats.DurationMs)
		for _, p := range phases {
			totals.Phases.add(p, stats.Phases.get(p))
		}
		totals.ToolCalls += stats.ToolCalls
		totals.Subagents += stats.Subagents
		totals.Errors += stats.Errors
		if turn.End == nil {
			totals.RunningSince = ptrFloat(turn.Start)
		}
	}
	return totals
}
