// Port of otlp.ts toOtlp (pure function of folded turns + thread info).
// parseHeaders is not ported: it serves the HTTP export settings path,
// which stays in TS (no network in this spike).
package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

type AnyValue struct {
	StringValue *string `json:"stringValue,omitempty"`
	IntValue    *string `json:"intValue,omitempty"`
	BoolValue   *bool   `json:"boolValue,omitempty"`
}

type Attribute struct {
	Key   string   `json:"key"`
	Value AnyValue `json:"value"`
}

type OtlpStatus struct {
	Code    int     `json:"code"`
	Message *string `json:"message,omitempty"`
}

type OtlpSpan struct {
	TraceID           string      `json:"traceId"`
	SpanID            string      `json:"spanId"`
	ParentSpanID      string      `json:"parentSpanId,omitempty"`
	Name              string      `json:"name"`
	Kind              int         `json:"kind"`
	StartTimeUnixNano string      `json:"startTimeUnixNano"`
	EndTimeUnixNano   string      `json:"endTimeUnixNano"`
	Attributes        []Attribute `json:"attributes"`
	Status            OtlpStatus  `json:"status"`
}

type resourceSpan struct {
	Resource struct {
		Attributes []Attribute `json:"attributes"`
	} `json:"resource"`
	ScopeSpans []scopeSpan `json:"scopeSpans"`
}

type scopeSpan struct {
	Scope struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"scope"`
	Spans []OtlpSpan `json:"spans"`
}

type OtlpTraces struct {
	ResourceSpans []resourceSpan `json:"resourceSpans"`
}

type threadInfo struct {
	ID         string
	Title      string
	ProjectID  *string
	ProviderID *string
}

func hash32(input string, seed uint32) uint32 {
	hash := uint32(0x811c9dc5) ^ seed
	for _, unit := range utf16.Encode([]rune(input)) {
		hash ^= uint32(unit)
		hash *= 0x01000193
	}
	hash ^= hash >> 15
	hash *= 0x2c1b3c6d
	hash ^= hash >> 12
	return hash
}

func hexID(input string, bytes int) string {
	var b strings.Builder
	for word := 0; word < bytes/4; word++ {
		fmt.Fprintf(&b, "%08x", hash32(input, uint32(word)*0x9e3779b9))
	}
	id := b.String()
	allZero := true
	for _, c := range id {
		if c != '0' {
			allZero = false
			break
		}
	}
	if allZero {
		id = id[:len(id)-1] + "1"
	}
	return id
}

// jsRound mirrors JS Math.round: half toward +infinity, unlike Go
// math.Round (half away from zero). math.Floor(x+0.5) is exact here:
// for |x| >= 2^52, x+0.5 == x in float64 and the floor is x itself,
// matching JS. Only finite values reach this via JSON inputs.
func jsRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	return math.Floor(x + 0.5)
}

// jsNumberString mirrors JS String(number) for the reachable range
// (epoch-millisecond timestamps and small integers, plus the JS
// exponential thresholds): shortest round-trip decimal, fixed notation
// for 1e-6 <= |x| < 1e21, exponential with a JS-style exponent
// (explicit sign, no leading zeros) outside it. Go's FormatFloat -1
// shortest digits match the digits JS prints; values beyond float64
// integer precision are never formatting-distinct here.
func jsNumberString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0" // JS String(-0) === "0"
	}
	abs := math.Abs(f)
	if abs >= 1e21 || abs < 1e-6 {
		s := strconv.FormatFloat(f, 'e', -1, 64) // e.g. 1.23e+21, 1e-07
		i := strings.IndexByte(s, 'e')
		exp, _ := strconv.Atoi(s[i+1:])
		sign := "+"
		if exp < 0 {
			sign = "-"
			exp = -exp
		}
		return fmt.Sprintf("%se%s%d", s[:i], sign, exp)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func nanos(ms float64) string {
	return jsNumberString(jsRound(ms)) + "000000"
}

type attrPair struct {
	key  string
	kind int // 0 absent/null, 1 string, 2 number, 3 bool
	s    string
	n    float64
	b    bool
}

func aStr(key, v string) attrPair {
	if v == "" {
		return attrPair{key: key}
	}
	return attrPair{key: key, kind: 1, s: v}
}
func aOptStr(key string, v *string) attrPair {
	if v == nil {
		return attrPair{key: key}
	}
	return aStr(key, *v)
}
func aNum(key string, v *float64) attrPair {
	if v == nil {
		return attrPair{key: key}
	}
	return attrPair{key: key, kind: 2, n: *v}
}
func aBoolTrue(key string, v bool) attrPair {
	if !v {
		return attrPair{key: key}
	}
	return attrPair{key: key, kind: 3, b: true}
}

func buildAttributes(pairs []attrPair) []Attribute {
	out := []Attribute{}
	for _, p := range pairs {
		switch p.kind {
		case 1:
			if p.s == "" {
				continue // TS otlp.ts attributes(): empty string skipped
			}
			v := p.s
			r := []rune(v)
			if len(r) > 1000 {
				v = string(r[:1000])
			}
			out = append(out, Attribute{Key: p.key, Value: AnyValue{StringValue: &v}})
		case 2:
			v := jsNumberString(jsRound(p.n))
			out = append(out, Attribute{Key: p.key, Value: AnyValue{IntValue: &v}})
		case 3:
			v := p.b
			out = append(out, Attribute{Key: p.key, Value: AnyValue{BoolValue: &v}})
		}
	}
	return out
}

func otlpSpanName(span Span) string {
	switch span.Kind {
	case "subagent", "thread":
		return "invoke_agent " + span.Name
	case "waiting":
		return "wait " + span.Name
	case "startup", "compaction", "error":
		return span.Name
	default:
		return "execute_tool " + span.Name
	}
}

func spanAttributes(span Span, now float64) []Attribute {
	isTool := isToolCall(span)
	isAgent := span.Kind == "subagent" || span.Kind == "thread"
	op := ""
	if isTool {
		op = "execute_tool"
	} else if isAgent {
		op = "invoke_agent"
	}
	detail := aStr("bb.span.detail", span.Detail)
	if span.Kind == "command" {
		detail = attrPair{key: "bb.span.detail"}
	}
	running := span.End == nil && now > span.Start
	childID := attrPair{key: "bb.child_thread.id"}
	if span.Kind == "thread" {
		childID = aStr("bb.child_thread.id", strings.TrimPrefix(span.ID, "thread:"))
	}
	cmdline := attrPair{key: "process.command_line"}
	if span.Kind == "command" {
		cmdline = aStr("process.command_line", span.Detail)
	}
	return buildAttributes([]attrPair{
		aStr("gen_ai.operation.name", op),
		func() attrPair {
			if isTool {
				return aStr("gen_ai.tool.name", span.Name)
			}
			return attrPair{key: "gen_ai.tool.name"}
		}(),
		func() attrPair {
			if isAgent {
				return aStr("gen_ai.agent.name", span.Name)
			}
			return attrPair{key: "gen_ai.agent.name"}
		}(),
		cmdline,
		aNum("process.exit.code", span.ExitCode),
		aStr("bb.span.kind", span.Kind),
		detail,
		aBoolTrue("bb.span.background", span.Background),
		aBoolTrue("bb.span.running", running),
		aNum("bb.subagent.tokens", span.Tokens),
		childID,
	})
}

func toOtlp(thread threadInfo, turns []Turn, now float64, version string) OtlpTraces {
	spans := []OtlpSpan{}
	for _, turn := range turns {
		traceID := hexID(thread.ID+"/"+turn.ID, 16)
		spanID := func(key string) string { return hexID(thread.ID+"/"+turn.ID+"/"+key, 8) }
		rootID := spanID("turn")
		turnEnd := maxFloat(now, turn.Start)
		if turn.End != nil {
			turnEnd = *turn.End
		}
		turnStatus := OtlpStatus{Code: 0}
		if turn.Status == "failed" {
			m := "turn failed"
			turnStatus = OtlpStatus{Code: 2, Message: &m}
		}
		spans = append(spans, OtlpSpan{
			TraceID: traceID, SpanID: rootID, Name: fmt.Sprintf("turn #%d", turn.Index),
			Kind: 1, StartTimeUnixNano: nanos(turn.Start), EndTimeUnixNano: nanos(turnEnd),
			Attributes: buildAttributes([]attrPair{
				aStr("gen_ai.operation.name", "invoke_agent"),
				aStr("bb.turn.id", turn.ID),
				{key: "bb.turn.index", kind: 2, n: float64(turn.Index)},
				aStr("bb.turn.prompt", turn.Prompt),
				aOptStr("bb.turn.sender", turn.Sender),
				aStr("bb.turn.status", turn.Status),
			}),
			Status: turnStatus,
		})
		segments, _ := laneBreakdown(turn, nil, now)
		for _, seg := range segments {
			if seg.Phase != "thinking" && seg.Phase != "writing" && seg.Phase != "model" {
				continue
			}
			spans = append(spans, OtlpSpan{
				TraceID: traceID, SpanID: spanID(fmt.Sprintf("phase:%s", formatMs(seg.Start))),
				ParentSpanID: rootID, Name: "chat " + seg.Phase, Kind: 1,
				StartTimeUnixNano: nanos(seg.Start), EndTimeUnixNano: nanos(seg.End),
				Attributes: buildAttributes([]attrPair{
					aStr("gen_ai.operation.name", "chat"),
					aStr("bb.phase", seg.Phase),
					{key: "bb.inferred", kind: 3, b: true},
				}),
				Status: OtlpStatus{Code: 0},
			})
		}
		for _, span := range turn.Spans {
			parent := rootID
			if span.ParentID != nil && *span.ParentID != "" {
				parent = spanID(*span.ParentID)
			}
			endMs := maxFloat(now, span.Start)
			if span.End != nil {
				endMs = *span.End
			}
			status := OtlpStatus{Code: 0}
			if span.Status == "failed" {
				m := "failed"
				if span.Error != nil {
					m = *span.Error
				}
				status = OtlpStatus{Code: 2, Message: &m}
			}
			spans = append(spans, OtlpSpan{
				TraceID: traceID, SpanID: spanID(span.ID), ParentSpanID: parent,
				Name: otlpSpanName(span), Kind: 1,
				StartTimeUnixNano: nanos(span.Start), EndTimeUnixNano: nanos(endMs),
				Attributes: spanAttributes(span, now), Status: status,
			})
		}
	}
	out := OtlpTraces{ResourceSpans: []resourceSpan{{}}}
	out.ResourceSpans[0].Resource.Attributes = buildAttributes([]attrPair{
		aStr("service.name", "bb"),
		aStr("bb.thread.id", thread.ID),
		aStr("bb.thread.title", thread.Title),
		aOptStr("bb.project.id", thread.ProjectID),
		aOptStr("bb.provider.id", thread.ProviderID),
	})
	out.ResourceSpans[0].ScopeSpans = []scopeSpan{{Spans: spans}}
	out.ResourceSpans[0].ScopeSpans[0].Scope.Name = "bb-plugin-agent-traces"
	out.ResourceSpans[0].ScopeSpans[0].Scope.Version = version
	return out
}

func formatMs(f float64) string {
	// TS otlp.ts interpolates segment.start into the phase span id,
	// which is JS String(number); Go %v would use %g exponent form.
	return jsNumberString(f)
}
