package main

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The production shim sends folded Turn[] (store.ts snapshot shape), not raw
// events. These tests prove analyze / otlp-turns over that JSON reproduce
// the TS-generated expected-multi / expected-otlp fixtures, which the
// event fold (agenttraces_test.go) also reproduces.

type foldFixtureThread struct {
	ThreadID  string        `json:"threadId"`
	Turns     []Turn        `json:"turns"`
	TurnStats []TurnStats   `json:"turnStats"`
	Totals    ThreadTotals  `json:"totals"`
	Commands  []CommandStat `json:"commands"`
}

func loadFoldFixtureThread(t *testing.T, path string) foldFixtureThread {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Threads []foldFixtureThread `json:"threads"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Threads) != 1 {
		t.Fatalf("want 1 thread in %s, got %d", path, len(doc.Threads))
	}
	return doc.Threads[0]
}

func TestAnalyzeTurnsMatchesFoldFixture(t *testing.T) {
	th := loadFoldFixtureThread(t, "testdata/expected-multi.json")
	now := 1800000050000.0
	in := turnsThreadInput{ThreadID: th.ThreadID, Turns: th.Turns}
	got := marshalJSON(t, analyzeTurns(analyzeInput{Now: now, Threads: []turnsThreadInput{in}}))
	want := marshalJSON(t, analyzeOutput{
		Now: now,
		Threads: []analyzeThreadOutput{{
			ThreadID: th.ThreadID, TurnStats: th.TurnStats,
			Totals: th.Totals, Commands: th.Commands,
		}},
		Commands: th.Commands,
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("analyze parity mismatch\n got %v\nwant %v", got, want)
	}
}

func TestOtlpTurnsMatchesFoldFixture(t *testing.T) {
	th := loadFoldFixtureThread(t, "testdata/expected-multi.json")
	proj, prov := "proj_1", "claude-code"
	out := otlpForTurns(otlpTurnsInput{
		Now: 1800000050000.0, Version: "1.0.0",
		Thread: otlpTurnsThreadInput{ID: th.ThreadID, Title: "Demo", ProjectID: &proj, ProviderID: &prov},
		Turns:  th.Turns,
	})
	got := marshalJSON(t, out)
	want := loadJSON(t, "testdata/expected-otlp.json")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("otlp-turns parity mismatch")
	}
}
