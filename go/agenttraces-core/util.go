// Helpers mirroring util.ts record/text/oneLine over decoded JSON values.
package main

import (
	"encoding/json"
	"strings"
	"unicode"
)

type Json = map[string]any

func record(v any) Json {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return Json{}
}

func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func numVal(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func boolVal(v any) bool {
	b, _ := v.(bool)
	return b
}

// oneLine: util.ts. Collapses whitespace runs to one space, trims, and
// clips to max runes ending in an ellipsis when cut. (TS counts UTF-16
// code units; rune counting differs only for astral-plane characters.)
func oneLine(value string, max int) string {
	var b strings.Builder
	inSpace := false
	wrote := false
	for _, r := range value {
		if unicode.IsSpace(r) {
			inSpace = true
			continue
		}
		if inSpace && wrote {
			b.WriteByte(' ')
		}
		inSpace = false
		wrote = true
		b.WriteRune(r)
	}
	line := b.String()
	runes := []rune(line)
	if len(runes) > max {
		return string(runes[:max-1]) + "…"
	}
	return line
}

func ptrFloat(f float64) *float64 { return &f }
func ptrStr(s string) *string     { return &s }

func strPtrEq(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
