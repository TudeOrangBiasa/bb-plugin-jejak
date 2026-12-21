## A timeline for every turn

Open a thread's **Trace** tab, or use **Trace this turn** on any chat message,
to see the turn as a timeline: every command, tool call, subagent, and spawned
thread gets its own row, nested under the subagent that ran it. A bar above it
splits the turn into waiting on you, starting, compaction, tools, subagents,
writing, thinking, and model time, so a slow turn shows whether the agent, a
tool, or a question held it up.

## Zoom, filter, inspect

Zoom with the minimap or Ctrl/Cmd + scroll, filter spans by name, hide calls
under a second, and step through spans from the keyboard. Select a span for its
exit code, error, output, and arguments. **Show in chat** jumps to the reply
that followed it, and **Open trace** opens the trace of a thread the agent
spawned.

## Every thread and every pattern

The **Jejak** page in the sidebar lists every thread by project, with spawned
threads nested under their parents. **All threads** compares recent threads by
active time, turns, calls, and errors. **Commands** groups calls by what they
ran, with runs, total, average, slowest, and failures for one thread or the
project's recent threads. **Compare** puts two turns side by side.

## Export and agents

Copy or download a turn as OpenTelemetry (OTLP/JSON) or a standalone HTML
snapshot, or send it to an OTLP/HTTP collector. The `bb jejak` CLI and the
`jejak_trace` agent tool return the same reports. A bundled Go core folds raw
thread events and computes traces, breakdowns, insights, reports, and OTLP,
with a TypeScript fallback.

## Requirements

BB 0.47 or later. Traces come from each thread's own event history and stay on
the server unless an OTLP collector is configured.
