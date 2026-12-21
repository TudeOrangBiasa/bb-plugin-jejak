# Jejak

See where an agent's time went, and why. Open **Jejak** in the sidebar to see
every thread, or **Trace** from a thread's side panel to see its turns. Pick a
turn for a waterfall of every command, tool call, subagent, and spawned child
thread on one timeline, with the agent's own time split into phases.

![Jejak turn waterfall](screenshots/jejak-trace.png)

## What you get

- **Traces page**: every thread grouped by project, with spawned threads under
  their parent, plus **All threads** and **Most time** views.
- **One turn waterfall**: spans in start order, nested subagents and child
  threads, zoom and pan on a minimap, span filtering, duration floor, and
  keyboard stepping.
- **Phase breakdown**: Tools, Subagents, Thinking, Writing, Model, Waiting on
  you, Compaction, and Starting. Phases add up to the turn; background work
  does not count against them.
- **Commands view**: calls grouped by command (`pnpm test`, `git diff`, etc.)
  with runs, total, average, slowest, and failures, for one thread or the
  project's recent threads.
- **Compare turns**: phase and call-level diff between two turns.
- **Export**: copy or download a turn as OpenTelemetry (OTLP/JSON) or a
  standalone HTML snapshot, or send it to an OTLP/HTTP collector. Optional
  auto-export sends turns as they finish.
- **Go core**: folded turn analysis, breakdown, insights, report, and OTLP
  building run in a bundled Go binary with a TypeScript fallback.
- **CLI and agent tool**: `bb jejak ...` and the `jejak_trace` tool give the
  same answers without opening the panel.

## Install

```sh
bb plugin install git:https://github.com/TudeOrangBiasa/bb-plugin-jejak --yes
```

From a local clone:

```sh
npm ci
npm run build
sh scripts/build-go.sh
bb plugin install . --yes
```

Requires BB `>=0.47` and Plugin SDK `>=0.6.79`.

## Use it

Open **Jejak** in the sidebar navigation. From a thread, choose **Trace** from
the side panel actions, use **Trace this turn** on any chat message, or run
**Jejak: open this thread's trace** from the command palette (Mod+Shift+P).
The expand button opens the side panel view in the full Jejak page.

The panel opens on the running turn while the agent works and on the list of
turns otherwise. After that it stays put; a newer turn shows a button instead
of pulling the view away.

### Investigate a turn

| To | Do this |
| --- | --- |
| Zoom into time | Drag across the minimap, or Ctrl/Cmd + scroll, or pinch |
| Pan while zoomed | Drag the minimap window, or Shift + scroll |
| Zoom to one span | Double-click it, or select and press Enter |
| Show the whole turn | **Fit**, or press 0 |
| Hide short spans | **>= 1s** keeps spans of one second or more |
| Find a span | Type in **Filter spans**; matching subagents open |
| Inspect a call | Select it; the details pane shows exit code, error, output, arguments |
| Step through spans | Arrow keys move; left/right open and close subagents; Esc clears |

A span that never reported finishing ends with its turn; after six hours
without any event, nothing in the thread counts as still running.

## Where the time went

Every moment of a turn gets one phase, so the phases add up to the turn:

| Phase | Means |
| --- | --- |
| Tools | Commands and tool calls the agent waited on |
| Subagents | Waiting on subagents with nothing else running |
| Thinking | The agent's visible thinking |
| Writing | The agent streaming its reply |
| Model | Model time nothing else explains: response latency and writing tool calls |
| Waiting on you | Approvals, questions, and forms the agent waited on you for |
| Compaction | Summarizing the conversation to free context |
| Starting | Between sending the prompt and the agent starting, unless another turn held it |

Background work (dev servers, background subagents, child threads it spawned)
runs alongside the agent, so it never takes a moment away from these phases.
Provider errors, BB errors, and stops show as red markers where they happened.

## CLI

```sh
bb jejak show [thread] [--turn n|latest|previous] [--limit 8] [--json]
bb jejak turns [thread] [--json]
bb jejak commands [thread] [--project] [--threads 20] [--json]
bb jejak compare <a> <b> [thread] [--json]
bb jejak export [thread] [--turn n] [--format otlp|html] [--send]
```

- `show` splits a turn into phases and lists slowest calls, subagents, child
  threads, and failures with exit codes.
- `turns` lists turns in a thread.
- `commands` groups calls by command, most total time first; `--project` reads
  the project's most recently active threads.
- `compare` shows where time moved between two turns.
- `export` prints OTLP/JSON, prints standalone HTML, or sends the turn to the
  configured collector.

## Agent tool

`jejak_trace` accepts a thread ID (defaults to the current thread), a view
(`turn`, `turns`, `commands`, `compare`), an optional turn reference, an
optional compare-with turn, and `scope` (`thread` or `project`). It returns the
same plain-text report as the CLI.

## Export collector settings

```sh
bb plugin config jejak set otlpEndpoint http://localhost:4318/v1/traces
bb plugin config jejak set otlpHeaders "authorization=Bearer <token>"   # secret
bb plugin config jejak set autoExport true
```

Turns become one trace each with stable IDs, so sending a turn twice updates
it. Spans follow OpenTelemetry GenAI conventions where they fit
(`execute_tool`, `invoke_agent`, `chat`).

## Architecture and tech stack

- **Frontend**: React 19, TypeScript, BB Plugin SDK app APIs, a custom
  waterfall/minimap renderer, page routes with browser history, and side-panel
  actions.
- **Backend**: TypeScript on the BB Plugin SDK, Zod contracts, thread event
  projection, caching, CLI registration, agent tool, and OTLP sender.
- **Go core**: `go/agenttraces-core` folds raw JSONL thread events and computes
  traces, phase breakdowns, insights, reports, and OTLP with unit tests and
  golden fixtures. `lib/gocore.ts` bounds stdin, stdout, stderr, and time, and
  falls back to the TypeScript implementation on failure.
- **Tests**: Vitest suites for trace math, insights, OTLP, reports, routes,
  view, and server RPC; Go tests for the core.

Key files: `server.ts` (store, RPC, CLI, tool), `trace.ts` + `breakdown.ts` +
`insights.ts` (analysis), `otlp.ts` (export), `traces.tsx` + `waterfall.tsx` +
`thread-trace.tsx` (UI), `go/agenttraces-core/` (Go core),
`skills/jejak/SKILL.md`.

## Limitations

- **No cost**: BB does not record a cost for Claude Code, Codex, or OpenCode
  threads, and its history keeps only the latest token count of a thread.
- **Thinking and writing** are only as visible as the provider streams them.
- **Timing precision** depends on when each provider reports events.
- **OpenCode** reports no subagents, so its turns show a flat list of tool
  calls.
- **Show in chat** jumps to the nearest reply because BB links messages, not
  individual tool calls.

## Development

See [docs/SETUP.md](docs/SETUP.md) for BB and Instabox setup.

```sh
npm ci
npm run typecheck
npm test
sh scripts/build-go.sh
npm run build
bb plugin install . --yes
bb plugin dev .
```

Follow logs with `bb plugin logs jejak -f`.

## Credits and license

Jejak is a standalone continuation of the
[Agent Traces plugin](https://github.com/charpeni/bb-plugins/tree/main/plugins/agent-traces)
by Nicolas Charpentier (MIT). This repository adds the Go analysis and OTLP
core, bounded subprocess shims, and the Jejak rename; upstream history is
preserved in Git. See [CREDITS.md](CREDITS.md).

[MIT](LICENSE)
