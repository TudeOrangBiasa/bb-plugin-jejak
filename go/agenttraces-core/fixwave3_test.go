package main

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

// Fix-round tests for the slice-1 review findings (swarm-checkup/
// review-slice-traces.md findings 1-5). Expected JSON fixtures were
// generated from the TS modules (toOtlp / turnStats / commandStats)
// over crafted folded turns via a /tmp strip-types harness, the same
// method as the spike fixtures in agenttraces_test.go.

const fixT0 = 1800000000000.0

func makeSpan(id, kind, name, detail string, start, end float64) Span {
	return Span{
		ID: id, Kind: kind, Name: name, Detail: detail,
		Start: start, End: ptrFloat(end), Status: "completed",
		Seq: 1, EndSeq: ptrFloat(2),
	}
}

func makeTurn(start, end float64, spans []Span, activity []Activity) Turn {
	if spans == nil {
		spans = []Span{}
	}
	if activity == nil {
		activity = []Activity{}
	}
	return Turn{
		ID: "t1", Index: 1, Prompt: "hi", Start: start, End: ptrFloat(end),
		Status: "completed", Spans: spans, Activity: activity,
		RequestSeq: ptrFloat(1), FirstSeq: 1, LastSeq: 2,
	}
}

func fixThreadInfo() threadInfo {
	proj, prov := "proj_1", "claude-code"
	return threadInfo{ID: "thr_test", Title: "Demo", ProjectID: &proj, ProviderID: &prov}
}

// Finding 1: folded tool span with detail "" must not emit
// bb.span.detail, deep-equal to the TS-generated payload.
func TestOtlpEmptyDetailMatchesTS(t *testing.T) {
	tool := makeSpan("tool1", "tool", "mytool", "", fixT0+1000, fixT0+2000)
	turn := makeTurn(fixT0, fixT0+10000, []Span{tool}, nil)
	out := otlpForTurns(otlpTurnsInput{
		Now: fixT0, Version: "1.0.0",
		Thread: otlpTurnsThreadInput{ID: "thr_test", Title: "Demo", ProjectID: fixThreadInfo().ProjectID, ProviderID: fixThreadInfo().ProviderID},
		Turns:  []Turn{turn},
	})
	got := marshalJSON(t, out)
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "bb.span.detail") {
		t.Fatalf("empty detail emitted bb.span.detail:\n%s", raw)
	}
	want := loadJSON(t, "testdata/expected-otlp-empty-detail.json")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty-detail otlp mismatch\n got %v\nwant %v", got, want)
	}
}

// Finding 5 (rounding): exitCode -1.5 rounds JS Math.round style to -1.
func TestOtlpNegativeExitCodeRoundsLikeJS(t *testing.T) {
	cmd := makeSpan("c9", "command", "pnpm", "pnpm test", fixT0+1000, fixT0+2000)
	cmd.ExitCode = ptrFloat(-1.5)
	turn := makeTurn(fixT0, fixT0+10000, []Span{cmd}, nil)
	out := otlpForTurns(otlpTurnsInput{
		Now: fixT0, Version: "1.0.0",
		Thread: otlpTurnsThreadInput{ID: "thr_test", Title: "Demo"},
		Turns:  []Turn{turn},
	})
	found := ""
	for _, sp := range out.ResourceSpans[0].ScopeSpans[0].Spans {
		for _, a := range sp.Attributes {
			if a.Key == "process.exit.code" && a.Value.IntValue != nil {
				found = *a.Value.IntValue
			}
		}
	}
	if found != "-1" {
		t.Fatalf("exitCode -1.5 attribute = %q, want -1 (JS Math.round)", found)
	}
	for in, want := range map[float64]float64{-1.5: -1, -2.5: -2, 2.5: 3, 0.5: 1, -0.5: 0} {
		if got := jsRound(in); got != want {
			t.Errorf("jsRound(%v) = %v, want %v", in, got, want)
		}
	}
}

// Finding 5 (number formatting): fractional segment start uses JS
// String(number); deep-equal to the TS-generated payload.
func TestOtlpFractionalSegmentMatchesTS(t *testing.T) {
	turn := makeTurn(fixT0+0.5, fixT0+10000.5, nil, nil)
	out := otlpForTurns(otlpTurnsInput{
		Now: fixT0, Version: "1.0.0",
		Thread: otlpTurnsThreadInput{ID: "thr_test", Title: "Demo", ProjectID: fixThreadInfo().ProjectID, ProviderID: fixThreadInfo().ProviderID},
		Turns:  []Turn{turn},
	})
	got := marshalJSON(t, out)
	want := loadJSON(t, "testdata/expected-otlp-fractional.json")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fractional otlp mismatch\n got %v\nwant %v", got, want)
	}
}

// Finding 5: jsNumberString against values computed from TS String().
func TestJSNumberStringMatchesJS(t *testing.T) {
	cases := map[float64]string{
		1800000000000.5:     "1800000000000.5",
		1800000000000.25:    "1800000000000.25",
		1.5:                 "1.5",
		-1.5:                "-1.5",
		0.000001:            "0.000001",
		0.0000001:           "1e-7",
		1000.5:              "1000.5",
		1e21:                "1e+21",
		1.23e21:             "1.23e+21",
		123456789.123456789: "123456789.12345679",
		1800000000000:       "1800000000000",
	}
	for in, want := range cases {
		if got := jsNumberString(in); got != want {
			t.Errorf("jsNumberString(%v) = %q, want %q (JS String)", in, got, want)
		}
	}
	if got := jsNumberString(math.Copysign(0, -1)); got != "0" {
		t.Errorf("jsNumberString(-0) = %q, want 0 (JS String(-0))", got)
	}
	// Runtime float64 addition (a compile-time constant would fold
	// to a different value than JS's 0.1+0.2 at runtime).
	a, b := 0.1, 0.2
	if got := jsNumberString(a + b); got != "0.30000000000000004" {
		t.Errorf("jsNumberString(0.1+0.2 runtime) = %q, want 0.30000000000000004", got)
	}
}

// Finding 2: bounded stdin reads, shrunk limit proves the clean error.
func TestReadBoundedStdinLimit(t *testing.T) {
	old := maxStdinBytes
	maxStdinBytes = 8
	defer func() { maxStdinBytes = old }()

	if raw, err := readBoundedStdin(strings.NewReader("12345678")); err != nil || string(raw) != "12345678" {
		t.Fatalf("at-limit input: raw=%q err=%v, want ok", raw, err)
	}
	raw, err := readBoundedStdin(strings.NewReader("123456789"))
	if err == nil {
		t.Fatalf("over-limit input accepted: %q", raw)
	}
	if !strings.Contains(err.Error(), "exceeds 8 byte limit") {
		t.Fatalf("over-limit error = %v, want clean exceeds message", err)
	}
	if len(raw) != 0 {
		t.Fatalf("over-limit raw = %q, want empty (no stdout payload)", raw)
	}
}

// Finding 3: empty tool name produces no "" command row.
func TestCommandStatsSkipsEmptySignature(t *testing.T) {
	empty := makeSpan("e1", "tool", "", "d", fixT0, fixT0+1000)
	real := makeSpan("r1", "tool", "real", "d", fixT0, fixT0+2000)
	turn := makeTurn(fixT0, fixT0+10000, []Span{empty, real}, nil)
	rows := commandStats([]threadTurns{{threadID: "thr_test", turns: []Turn{turn}}}, fixT0, 50)
	if len(rows) != 1 || rows[0].Signature != "real" {
		t.Fatalf("rows = %+v, want only the real signature", rows)
	}
}

// Finding 4 (unknown activity kind): matches TS turnStats, where the
// unknown interval is ignored and the gap stays model time.
func TestUnknownActivityKindMatchesTS(t *testing.T) {
	cmd := makeSpan("c1", "command", "pnpm", "pnpm test", fixT0+1000, fixT0+3000)
	act := Activity{ID: "a1", Kind: "teleporting", Start: fixT0 + 5000, End: ptrFloat(fixT0 + 7000)}
	turn := makeTurn(fixT0, fixT0+10000, []Span{cmd}, []Activity{act})

	got := marshalJSON(t, turnStats(turn, fixT0))
	want := loadJSON(t, "testdata/expected-unknown-activity.json")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown activity turnStats mismatch\n got %v\nwant %v", got, want)
	}
	segments, _ := laneBreakdown(turn, nil, fixT0)
	var phases []string
	for _, s := range segments {
		phases = append(phases, s.Phase)
	}
	if !reflect.DeepEqual(phases, []string{"model", "tools", "model"}) {
		t.Fatalf("segments = %v, want TS [model tools model]", phases)
	}
}

// Finding 4 (negative limit): TS slice(0, -5) on 7 sorted rows keeps
// the first 2; analyze with commands:-5 must not panic and must match.
func TestNegativeLimitMatchesTSSlice(t *testing.T) {
	var spans []Span
	for i, d := range []float64{7000, 6000, 5000, 4000, 3000, 2000, 1000} {
		spans = append(spans, makeSpan(
			string(rune('c'+i)), "command", "cmd"+string(rune('0'+i)),
			"cmd"+string(rune('0'+i))+" run", fixT0, fixT0+d))
	}
	turn := makeTurn(fixT0, fixT0+20000, spans, nil)
	neg := -5
	out := analyzeTurns(analyzeInput{
		Now: fixT0, Commands: &neg,
		Threads: []turnsThreadInput{{ThreadID: "thr_test", Turns: []Turn{turn}}},
	})
	var sigs []string
	for _, r := range out.Commands {
		sigs = append(sigs, r.Signature)
	}
	if !reflect.DeepEqual(sigs, []string{"cmd0", "cmd1"}) {
		t.Fatalf("commands:-5 signatures = %v, want TS slice(0,-5) [cmd0 cmd1]", sigs)
	}
	veryNeg := -9
	out2 := analyzeTurns(analyzeInput{
		Now: fixT0, Commands: &veryNeg,
		Threads: []turnsThreadInput{{ThreadID: "thr_test", Turns: []Turn{turn}}},
	})
	if len(out2.Commands) != 0 {
		t.Fatalf("commands:-9 signatures = %v, want empty (TS slice floors at 0)", out2.Commands)
	}
}

// Finding 4 (launchedBy cycle): TS signatureOf stack-overflows
// (RangeError) on a self-cycle; Go terminates via the visited set
// with "background task". Acyclic chains resolve exactly as TS.
func TestBackgroundCycleTerminates(t *testing.T) {
	bg := makeSpan("bg1", "background", "Background", "x", fixT0, fixT0+1000)
	bg.LaunchedBy = ptrStr("bg1")
	bg.Background = true
	if got := signatureOf(bg, map[string]Span{"bg1": bg}); got == nil || *got != "background task" {
		t.Fatalf("self-cycle signature = %v, want background task (visited termination)", got)
	}

	a := makeSpan("a1", "background", "Background", "x", fixT0, fixT0+1000)
	a.LaunchedBy = ptrStr("b1")
	b := makeSpan("b1", "background", "Background", "y", fixT0, fixT0+1000)
	b.LaunchedBy = ptrStr("a1")
	byID := map[string]Span{"a1": a, "b1": b}
	// Revisit returns nil to its immediate caller: b falls back to
	// "background task" and a appends its suffix. The point of the
	// fixture is termination; TS never returns on a cycle.
	if got := signatureOf(a, byID); got == nil || *got != "background task (background)" {
		t.Fatalf("two-cycle signature = %v, want background task (background)", got)
	}

	// Acyclic chain: exact TS result.
	launcher := makeSpan("c1", "command", "pnpm", "pnpm test", fixT0, fixT0+1000)
	mid := makeSpan("m1", "background", "Background", "y", fixT0, fixT0+1000)
	mid.LaunchedBy = ptrStr("c1")
	top := makeSpan("t1bg", "background", "Background", "x", fixT0, fixT0+1000)
	top.LaunchedBy = ptrStr("m1")
	byID2 := map[string]Span{"c1": launcher, "m1": mid, "t1bg": top}
	if got := signatureOf(top, byID2); got == nil || *got != "pnpm test (background) (background)" {
		t.Fatalf("acyclic chain signature = %v, want pnpm test (background) (background)", got)
	}
}
