// Port of trace.ts TraceBuilder: folds one thread's bb events into turns.
// Types mirror the TS interfaces field for field (same JSON names).
package main

import (
	"strconv"
	"strings"
)

type Span struct {
	ID         string   `json:"id"`
	ParentID   *string  `json:"parentId"`
	Kind       string   `json:"kind"`
	Name       string   `json:"name"`
	Detail     string   `json:"detail"`
	Start      float64  `json:"start"`
	End        *float64 `json:"end"`
	Status     string   `json:"status"`
	Background bool     `json:"background"`
	Tokens     *float64 `json:"tokens"`
	ExitCode   *float64 `json:"exitCode"`
	Error      *string  `json:"error"`
	LaunchedBy *string  `json:"launchedBy"`
	Seq        float64  `json:"seq"`
	EndSeq     *float64 `json:"endSeq"`
	ChatSeq    *float64 `json:"chatSeq"`
}

type Activity struct {
	ID    string   `json:"id"`
	Lane  *string  `json:"lane"`
	Kind  string   `json:"kind"`
	Start float64  `json:"start"`
	End   *float64 `json:"end"`
}

type Turn struct {
	ID         string     `json:"id"`
	Index      int        `json:"index"`
	Prompt     string     `json:"prompt"`
	Sender     *string    `json:"sender"`
	Start      float64    `json:"start"`
	End        *float64   `json:"end"`
	Status     string     `json:"status"`
	Spans      []Span     `json:"spans"`
	Activity   []Activity `json:"activity"`
	RequestSeq *float64   `json:"requestSeq"`
	FirstSeq   float64    `json:"firstSeq"`
	LastSeq    float64    `json:"lastSeq"`
}

// TraceEvent: trace.ts interface plus the spike's threadId grouping field
// (kept outside: the builder itself never sees threadId, exactly as TS
// TraceBuilder is constructed per thread by store.ts).
type TraceEvent struct {
	Seq       float64 `json:"seq"`
	CreatedAt float64 `json:"createdAt"`
	Type      string  `json:"type"`
	Scope     struct {
		Kind   string  `json:"kind"`
		TurnID *string `json:"turnId"`
	} `json:"scope"`
	Data any `json:"data"`
}

func (e TraceEvent) turnID() (string, bool) {
	if e.Scope.TurnID == nil || *e.Scope.TurnID == "" {
		return "", false
	}
	return *e.Scope.TurnID, true
}

const (
	maxText      = 160
	maxError     = 300
	maxCommand   = 1000
	minStartupMs = 300
	staleMs      = 6 * 60 * 60 * 1000
)

func clipCommand(value string) string {
	c := strings.TrimSpace(value)
	r := []rune(c)
	if len(r) > maxCommand {
		return string(r[:maxCommand-1]) + "…"
	}
	return c
}

func clip(value string, max int) string { return oneLine(value, max) }

func itemStatus(value any) string {
	s, _ := value.(string)
	if s == "pending" {
		return "running"
	}
	if s == "failed" || s == "interrupted" {
		return s
	}
	return "completed"
}

func unwrapCommand(command any) string {
	var raw string
	if arr, ok := command.([]any); ok {
		parts := make([]string, len(arr))
		for i, p := range arr {
			parts[i] = text(p)
		}
		raw = strings.Join(parts, " ")
	} else {
		raw = text(command)
	}
	t := strings.TrimSpace(raw)
	for _, prefix := range []string{"/bin/bash -lc ", "/bin/zsh -lc ", "/bin/sh -lc "} {
		if strings.HasPrefix(t, prefix) && len(t) > len(prefix) {
			q := t[len(prefix)]
			if (q == '"' || q == '\'') && len(t) >= len(prefix)+2 && t[len(t)-1] == q {
				return t[len(prefix)+1 : len(t)-1]
			}
		}
	}
	return raw
}

type description struct {
	kind       string
	name       string
	detail     string
	background bool
}

var subagentTools = map[string]bool{"Agent": true, "Task": true}

func describe(item Json) description {
	title := text(record(item["presentation"])["title"])
	switch text(item["type"]) {
	case "commandExecution":
		cmd := unwrapCommand(item["command"])
		return description{kind: "command", name: programOf(cmd), detail: clipCommand(cmd)}
	case "fileRead":
		d := basename(text(item["path"]))
		if d == "" {
			d = title
		}
		return description{kind: "read", name: "Read", detail: d}
	case "fileChange":
		var paths []string
		if arr, ok := item["changes"].([]any); ok {
			for _, ch := range arr {
				if p := basename(text(record(ch)["path"])); p != "" {
					paths = append(paths, p)
				}
			}
		}
		d := clip(strings.Join(paths, ", "), maxText)
		if d == "" {
			d = title
		}
		return description{kind: "edit", name: "Edit", detail: d}
	case "search":
		d := text(item["query"])
		if d == "" {
			d = title
		}
		return description{kind: "search", name: "Search", detail: clip(d, maxText)}
	case "webSearch":
		d := text(item["query"])
		if d == "" {
			d = title
		}
		return description{kind: "web", name: "Web search", detail: clip(d, maxText)}
	case "webFetch":
		d := text(item["url"])
		if d == "" {
			d = title
		}
		return description{kind: "web", name: "Web fetch", detail: clip(d, maxText)}
	case "contextCompaction":
		return description{kind: "compaction", name: "Compaction", detail: "Compacting the context"}
	case "delegation":
		bg := boolVal(item["background"])
		d := "subagent"
		if bg {
			d = "background subagent"
		}
		n := clip(text(item["label"]), maxText)
		if n == "" {
			n = "Subagent"
		}
		return description{kind: "subagent", name: n, detail: d, background: bg}
	case "backgroundTask":
		d := text(item["description"])
		if d == "" {
			d = title
		}
		return description{kind: "background", name: "Background", detail: clip(d, maxText), background: true}
	case "toolCall":
		tool := text(item["tool"])
		if tool == "" {
			tool = "tool"
		}
		if subagentTools[tool] {
			args := record(item["arguments"])
			bg := boolVal(args["run_in_background"])
			d := "subagent"
			if bg {
				d = "background subagent"
			}
			n := clip(text(args["description"]), maxText)
			if n == "" {
				n = clip(title, maxText)
			}
			if n == "" {
				n = "Subagent"
			}
			return description{kind: "subagent", name: n, detail: d, background: bg}
		}
		d := title
		if d == "" {
			d = text(item["server"])
		}
		return description{kind: "tool", name: tool, detail: clip(d, maxText)}
	default:
		label := record(record(item["presentation"])["label"])
		n := text(label["completed"])
		if n == "" {
			n = text(item["type"])
		}
		if n == "" {
			n = "tool"
		}
		return description{kind: "tool", name: n, detail: clip(title, maxText)}
	}
}

func describeInteraction(payload Json) (name, detail string) {
	kind := text(payload["kind"])
	label := record(record(payload["presentation"])["label"])
	if kind == "user_question" {
		var first Json
		if arr, ok := payload["questions"].([]any); ok && len(arr) > 0 {
			first = record(arr[0])
		}
		d := ""
		if first != nil {
			d = text(first["prompt"])
			if d == "" {
				d = text(first["shortLabel"])
			}
		}
		if d == "" {
			d = "The agent asked you a question"
		}
		return "Question", clip(d, maxText)
	}
	fallback := "Waiting for you"
	if strings.Contains(kind, "permission") || strings.Contains(kind, "approval") {
		fallback = "Approval"
	}
	n := text(payload["title"])
	if n == "" {
		n = fallback
	}
	d := text(label["pending"])
	if d == "" {
		d = strings.ReplaceAll(kind, "_", " ")
	}
	return clip(n, maxText), clip(d, maxText)
}

func errorOf(item Json) *string {
	var msg string
	if s, ok := item["error"].(string); ok {
		msg = s
	} else {
		msg = text(record(item["error"])["message"])
	}
	if msg == "" {
		return nil
	}
	return ptrStr(clip(msg, maxError))
}

type bbRequest struct {
	prompt string
	sender *string
	seq    float64
	at     float64
}

type msgRef struct {
	seq float64
	at  float64
}

type turnState struct {
	id          string
	index       int
	prompt      string
	sender      *string
	start       float64
	end         *float64
	status      string
	requestSeq  *float64
	firstSeq    float64
	lastSeq     float64
	spanIDs     []string
	activityIDs []string
	messages    []msgRef
	lastAt      float64
}

type TraceBuilder struct {
	LastSeq       float64
	lastEventAt   float64
	turns         map[string]*turnState
	turnOrder     []string
	rootTurn      map[string]string
	turnParent    map[string]string
	spans         map[string]*Span
	spanTurn      map[string]string
	activities    map[string]*Activity
	requests      map[string]bbRequest
	pendingTokens map[string]float64
	runningAgents map[string]bool
	via           map[string]string
	activeTurn    *string
}

func NewTraceBuilder() *TraceBuilder {
	return &TraceBuilder{
		turns:         map[string]*turnState{},
		rootTurn:      map[string]string{},
		turnParent:    map[string]string{},
		spans:         map[string]*Span{},
		spanTurn:      map[string]string{},
		activities:    map[string]*Activity{},
		requests:      map[string]bbRequest{},
		pendingTokens: map[string]float64{},
		runningAgents: map[string]bool{},
		via:           map[string]string{},
	}
}

func (b *TraceBuilder) Apply(events []TraceEvent) {
	for _, e := range events {
		if e.Seq <= b.LastSeq {
			continue
		}
		b.LastSeq = e.Seq
		b.lastEventAt = maxFloat(b.lastEventAt, e.CreatedAt)
		b.fold(e)
	}
}

// Snapshot mirrors trace.ts snapshot. now nil = TS snapshot() with no arg.
func (b *TraceBuilder) Snapshot(now *float64) []Turn {
	stale := false
	if now != nil && *now-b.lastEventAt > staleMs {
		stale = true
	}
	out := []Turn{}
	for _, id := range b.turnOrder {
		ts := b.turns[id]
		var end *float64
		if ts.end != nil {
			end = ptrFloat(*ts.end)
		} else if stale {
			end = ptrFloat(ts.lastAt)
		}
		closeEnd := func(start float64, itemEnd *float64, background bool) (*float64, bool) {
			if itemEnd != nil || end == nil || (background && !stale) {
				return itemEnd, false
			}
			return ptrFloat(maxFloat(start, *end)), true
		}
		turn := Turn{
			ID: ts.id, Index: ts.index, Prompt: ts.prompt, Sender: ts.sender,
			Start: ts.start, End: end, Status: ts.status,
			Spans: []Span{}, Activity: []Activity{},
			RequestSeq: ts.requestSeq, FirstSeq: ts.firstSeq, LastSeq: ts.lastSeq,
		}
		if ts.end == nil && stale {
			turn.Status = "interrupted"
		}
		for _, sid := range ts.spanIDs {
			stored, ok := b.spans[sid]
			if !ok {
				continue
			}
			span := *stored
			newEnd, closed := closeEnd(span.Start, stored.End, stored.Background)
			span.End = newEnd
			if closed {
				span.Status = "interrupted"
				if span.Error == nil {
					span.Error = ptrStr("Never reported finishing")
				}
			}
			span.ParentID = b.subagentLane(b.via[sid])
			after := span.Start
			if span.End != nil {
				after = *span.End
			}
			var chatSeq *float64
			for _, m := range ts.messages {
				if m.at >= after {
					chatSeq = ptrFloat(m.seq)
					break
				}
			}
			if chatSeq == nil {
				chatSeq = ts.requestSeq
			}
			span.ChatSeq = chatSeq
			turn.Spans = append(turn.Spans, span)
		}
		for _, aid := range ts.activityIDs {
			stored, ok := b.activities[aid]
			if !ok {
				continue
			}
			act := *stored
			act.Lane = b.subagentLane(b.via[aid])
			newEnd, _ := closeEnd(act.Start, act.End, false)
			act.End = newEnd
			turn.Activity = append(turn.Activity, act)
		}
		out = append(out, turn)
	}
	return out
}

func (b *TraceBuilder) fold(event TraceEvent) {
	data := record(event.Data)
	turnID, hasTurn := event.turnID()
	switch event.Type {
	case "client/turn/requested":
		var raw string
		if arr, ok := data["input"].([]any); ok {
			for _, part := range arr {
				if t := text(record(part)["text"]); t != "" {
					raw = t
					break
				}
			}
		}
		var matchLen int
		var grp string
		isThreadMsg := false
		isSystem := false
		if m := threadMsgRe.FindStringSubmatchIndex(raw); m != nil {
			isThreadMsg = true
			matchLen = m[1]
			grp = raw[m[2]:m[3]]
		} else if m := systemMsgRe.FindStringSubmatchIndex(raw); m != nil {
			isSystem = true
			matchLen = m[1]
		}
		if reqID := text(data["requestId"]); reqID != "" {
			rest := raw
			if matchLen > 0 {
				rest = raw[matchLen:]
			}
			var sender *string
			if s := text(data["senderThreadId"]); s != "" {
				sender = ptrStr(s)
			} else if isThreadMsg {
				sender = ptrStr(grp)
			} else if isSystem {
				sender = ptrStr("bb")
			}
			b.requests[reqID] = bbRequest{prompt: clip(rest, maxText), sender: sender, seq: event.Seq, at: event.CreatedAt}
		}
	case "turn/started":
		if hasTurn {
			b.startTurn(turnID, text(data["parentToolCallId"]), event)
		}
	case "turn/input/accepted":
		if !hasTurn {
			return
		}
		turn, ok := b.turns[turnID]
		if !ok {
			return
		}
		req, ok := b.requests[text(data["clientRequestId"])]
		if ok && turn.requestSeq == nil {
			b.acceptRequest(turn, req, event)
		}
	case "turn/completed":
		if !hasTurn {
			return
		}
		turn, ok := b.turns[turnID]
		if !ok {
			return
		}
		b.touch(turn, event.Seq, event.CreatedAt)
		turn.end = ptrFloat(event.CreatedAt)
		turn.status = itemStatus(data["status"])
		if b.activeTurn != nil && *b.activeTurn == turn.id {
			b.activeTurn = nil
		}
	case "item/started", "item/completed", "item/backgroundTask/progress", "item/backgroundTask/completed":
		b.foldItem(turnID, hasTurn, record(data["item"]), event)
	case "system/interaction/lifecycle":
		b.foldInteraction(turnID, hasTurn, record(data["interaction"]), event)
	case "provider/error":
		detail := joinNonEmpty(text(data["message"]), text(data["detail"]), ": ")
		b.addMarker(turnID, hasTurn, event, "Provider error", detail, "failed")
	case "system/error":
		detail := text(data["message"])
		if detail == "" {
			detail = text(data["code"])
		}
		b.addMarker(turnID, hasTurn, event, "bb error", detail, "failed")
	case "system/thread/interrupted":
		detail := text(data["reason"])
		if detail == "manual-stop" {
			detail = "Stopped by hand"
		}
		b.addMarker(turnID, hasTurn, event, "Stopped", detail, "interrupted")
	}
}

func joinNonEmpty(a, b, sep string) string {
	if a != "" && b != "" {
		return a + sep + b
	}
	return a + b
}

func (b *TraceBuilder) touch(turn *turnState, seq, at float64) {
	if turn.end == nil {
		turn.lastSeq = maxFloat(turn.lastSeq, seq)
	}
	turn.lastAt = maxFloat(turn.lastAt, at)
}

func (b *TraceBuilder) turnFor(turnID string, hasTurn bool) *turnState {
	var root string
	var ok bool
	if hasTurn {
		root, ok = b.rootTurn[turnID]
	} else if b.activeTurn != nil {
		root, ok = *b.activeTurn, true
	}
	if !ok {
		return nil
	}
	return b.turns[root]
}

func (b *TraceBuilder) startTurn(turnID, parentToolCallID string, event TraceEvent) {
	if parentToolCallID != "" {
		parentTurn, ok := b.spanTurn[parentToolCallID]
		if !ok && b.activeTurn != nil {
			parentTurn, ok = *b.activeTurn, true
		}
		if ok {
			b.rootTurn[turnID] = parentTurn
			b.turnParent[turnID] = parentToolCallID
			return
		}
	}
	if _, exists := b.turns[turnID]; exists {
		return
	}
	b.rootTurn[turnID] = turnID
	b.activeTurn = ptrStr(turnID)
	b.turns[turnID] = &turnState{
		id: turnID, index: len(b.turns) + 1, start: event.CreatedAt,
		status: "running", firstSeq: event.Seq, lastSeq: event.Seq,
		lastAt: event.CreatedAt,
	}
	b.turnOrder = append(b.turnOrder, turnID)
}

func (b *TraceBuilder) acceptRequest(turn *turnState, req bbRequest, event TraceEvent) {
	turn.prompt = req.prompt
	turn.sender = req.sender
	turn.requestSeq = ptrFloat(req.seq)
	b.touch(turn, req.seq, req.at)
	from := req.at
	for _, id := range b.turnOrder {
		other := b.turns[id]
		if other.index == turn.index-1 && other.end != nil {
			from = maxFloat(req.at, *other.end)
		}
	}
	if turn.start-from < minStartupMs {
		return
	}
	id := "startup:" + turn.id
	span := b.blankSpan(id, req.seq)
	span.Kind = "startup"
	span.Name = "Starting"
	span.Detail = "Getting the agent ready for the prompt"
	span.Start = from
	span.End = ptrFloat(turn.start)
	span.Status = "completed"
	span.EndSeq = ptrFloat(event.Seq)
	b.spans[id] = span
	b.spanTurn[id] = turn.id
	turn.spanIDs = append([]string{id}, turn.spanIDs...)
	turn.start = from
}

func (b *TraceBuilder) blankSpan(id string, seq float64) *Span {
	return &Span{ID: id, Kind: "tool", Status: "running", Seq: seq}
}

func (b *TraceBuilder) addSpan(turn *turnState, span *Span) {
	b.spans[span.ID] = span
	b.spanTurn[span.ID] = turn.id
	turn.spanIDs = append(turn.spanIDs, span.ID)
}

func (b *TraceBuilder) addMarker(turnID string, hasTurn bool, event TraceEvent, name, detail, status string) {
	turn := b.turnFor(turnID, hasTurn)
	if turn == nil {
		return
	}
	b.touch(turn, event.Seq, event.CreatedAt)
	span := b.blankSpan("marker:"+itoa(event.Seq), event.Seq)
	span.Kind = "error"
	span.Name = name
	span.Status = status
	clipped := clip(detail, maxError)
	span.Detail = clipped
	if clipped != "" {
		span.Error = ptrStr(clipped)
	}
	span.Start = event.CreatedAt
	span.End = ptrFloat(event.CreatedAt)
	span.EndSeq = ptrFloat(event.Seq)
	b.addSpan(turn, span)
}

func itoa(f float64) string {
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func (b *TraceBuilder) foldInteraction(turnID string, hasTurn bool, interaction Json, event TraceEvent) {
	iid := text(interaction["id"])
	if iid == "" {
		return
	}
	id := "interaction:" + iid
	status := text(interaction["status"])
	waiting := status == "pending" || status == "resolving"
	if existing, ok := b.spans[id]; ok {
		if waiting || existing.End != nil {
			return
		}
		if turn, ok2 := b.turns[b.spanTurn[id]]; ok2 {
			b.touch(turn, event.Seq, event.CreatedAt)
		}
		existing.End = ptrFloat(maxFloat(event.CreatedAt, existing.Start))
		existing.EndSeq = ptrFloat(event.Seq)
		if status == "resolved" {
			existing.Status = "completed"
			existing.Error = nil
		} else {
			existing.Status = "interrupted"
			reason := text(interaction["statusReason"])
			if reason == "" {
				reason = status
			}
			existing.Error = ptrStr(reason)
		}
		return
	}
	if status != "pending" {
		return
	}
	turn := b.turnFor(turnID, hasTurn)
	if turn == nil {
		return
	}
	b.touch(turn, event.Seq, event.CreatedAt)
	name, detail := describeInteraction(record(interaction["payload"]))
	span := b.blankSpan(id, event.Seq)
	span.Kind = "waiting"
	span.Name = name
	span.Detail = detail
	span.Start = event.CreatedAt
	b.addSpan(turn, span)
}

var skippedItems = map[string]bool{"userMessage": true, "plan": true, "planSteps": true}

func (b *TraceBuilder) foldItem(turnID string, hasTurn bool, item Json, event TraceEvent) {
	id := text(item["id"])
	typ := text(item["type"])
	if id == "" || skippedItems[typ] {
		return
	}
	parentToolCallID := text(item["parentToolCallId"])
	if parentToolCallID == "" && hasTurn {
		parentToolCallID = b.turnParent[turnID]
	}
	var root string
	var ok bool
	if hasTurn {
		root, ok = b.rootTurn[turnID]
	} else {
		root, ok = b.spanTurn[id]
		if !ok {
			root, ok = b.spanTurn[parentToolCallID]
		}
	}
	if !ok {
		return
	}
	turn := b.turns[root]
	if turn == nil {
		return
	}
	b.touch(turn, event.Seq, event.CreatedAt)

	if typ == "reasoning" || typ == "agentMessage" {
		kind := "thinking"
		if typ == "agentMessage" {
			kind = "writing"
		}
		b.foldActivity(turn, id, kind, parentToolCallID, event)
		return
	}
	if typ == "backgroundTask" && text(item["taskType"]) == "local_agent" {
		// item.taskType read directly; text() matches TS === "local_agent" for strings.
		b.foldSubagentTask(parentToolCallID, item, event)
		return
	}
	if event.Type == "item/backgroundTask/progress" {
		return
	}
	finished := event.Type != "item/started"
	if existing, ok := b.spans[id]; ok {
		if !finished {
			return
		}
		if b.runningAgents[id] {
			existing.Background = true
		} else {
			b.finish(existing, item, event)
		}
		return
	}
	desc := describe(item)
	if parentToolCallID != "" {
		b.via[id] = parentToolCallID
	}
	span := b.blankSpan(id, event.Seq)
	span.ParentID = b.subagentLane(parentToolCallID)
	span.Kind = desc.kind
	span.Name = desc.name
	span.Detail = desc.detail
	span.Background = desc.background
	span.Start = event.CreatedAt
	if tok, ok := b.pendingTokens[id]; ok {
		span.Tokens = ptrFloat(tok)
	}
	if desc.background && parentToolCallID != "" {
		if launcher, ok := b.spans[parentToolCallID]; ok && launcher.Kind != "subagent" {
			span.LaunchedBy = ptrStr(launcher.ID)
		}
	}
	delete(b.pendingTokens, id)
	b.addSpan(turn, span)
	if finished {
		b.finish(span, item, event)
	}
}

func (b *TraceBuilder) finish(span *Span, item Json, event TraceEvent) {
	span.End = ptrFloat(maxFloat(event.CreatedAt, span.Start))
	span.EndSeq = ptrFloat(event.Seq)
	span.Status = itemStatus(item["status"])
	if ec, ok := numVal(item["exitCode"]); ok {
		span.ExitCode = ptrFloat(ec)
	}
	if e := errorOf(item); e != nil {
		span.Error = e
	}
}

func (b *TraceBuilder) foldActivity(turn *turnState, id, kind, parentToolCallID string, event TraceEvent) {
	lane := b.subagentLane(parentToolCallID)
	finished := event.Type == "item/completed"
	if parentToolCallID != "" {
		b.via[id] = parentToolCallID
	}
	if existing, ok := b.activities[id]; ok {
		if finished {
			existing.End = ptrFloat(maxFloat(event.CreatedAt, existing.Start))
		}
	} else {
		act := &Activity{ID: id, Lane: lane, Kind: kind, Start: event.CreatedAt}
		if finished {
			act.End = ptrFloat(event.CreatedAt)
		}
		b.activities[id] = act
		turn.activityIDs = append(turn.activityIDs, id)
	}
	if finished && kind == "writing" && parentToolCallID == "" {
		turn.messages = append(turn.messages, msgRef{seq: event.Seq, at: event.CreatedAt})
	}
}

func (b *TraceBuilder) subagentLane(parentToolCallID string) *string {
	cursor := parentToolCallID
	for depth := 0; cursor != "" && depth < 32; depth++ {
		if s, ok := b.spans[cursor]; ok && s.Kind == "subagent" {
			return ptrStr(cursor)
		}
		cursor = b.via[cursor]
	}
	return nil
}

func (b *TraceBuilder) foldSubagentTask(spanID string, item Json, event TraceEvent) {
	b.recordSubagentUsage(spanID, record(item["usage"]))
	span, ok := b.spans[spanID]
	if !ok {
		return
	}
	status := itemStatus(item["status"])
	finished := event.Type == "item/backgroundTask/completed" || status != "running"
	if !finished {
		if span.EndSeq != nil && !b.runningAgents[spanID] {
			span.Background = true
		}
		b.runningAgents[spanID] = true
		span.End = nil
		span.Status = "running"
		return
	}
	delete(b.runningAgents, spanID)
	endBase := span.Start
	if span.End != nil {
		endBase = *span.End
	}
	span.End = ptrFloat(maxFloat(event.CreatedAt, endBase))
	span.EndSeq = ptrFloat(event.Seq)
	span.Status = status
}

func (b *TraceBuilder) recordSubagentUsage(spanID string, usage Json) {
	tok, ok := numVal(usage["totalTokens"])
	if spanID == "" || !ok {
		return
	}
	if span, exists := b.spans[spanID]; exists {
		span.Tokens = ptrFloat(tok)
	} else {
		b.pendingTokens[spanID] = tok
	}
}
