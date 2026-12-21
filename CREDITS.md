# Credits

Jejak (`bb-plugin-jejak`) is a standalone continuation of the Agent Traces
plugin from [charpeni/bb-plugins](https://github.com/charpeni/bb-plugins) by
Nicolas Charpentier, used under the MIT license in [LICENSE](LICENSE).

Upstream provided the original Agent Traces plugin: event projection, turn
phases, waterfall UI, commands and compare views, CLI, agent tool, OTLP
export, and Vitest suites.

Changes in this repository:

- Added the Go analysis core under `go/agenttraces-core` for folded turns,
  breakdown, insights, reports, and OTLP.
- Added `lib/gocore.ts` with bounded stdin/stdout, timeouts, panic guards, and
  a TypeScript fallback.
- Fixed empty OTLP attributes and fractional timing handling in the Go core.
- Renamed the plugin and package to Jejak (`bb-plugin-jejak`), renamed the
  CLI to `bb jejak`, and renamed the agent tool to `jejak_trace`.
- Updated listing metadata, screenshots, and documentation.
