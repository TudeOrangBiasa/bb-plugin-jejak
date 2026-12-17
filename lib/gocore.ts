/**
 * Thin shim over the Go core (`bin/agenttraces-core`, sources in
 * `go/agenttraces-core/`). Per-call spawn: the binary exits when done, so
 * it costs nothing while idle. Every function here throws `GoCoreError`
 * on any failure (missing binary, timeout, bad output) and the caller in
 * `server.ts` falls back to the TypeScript paths (`breakdown.ts`,
 * `insights.ts`, `otlp.ts`), warning once per load.
 *
 * Data-retention note: `store.ts` keeps only folded `TraceBuilder` state,
 * never raw events, so a stateless per-call refold of raw events is not
 * attempted here. The shim sends the folded `Turn[]` the store already
 * hands to `server.ts` (`snapshot(Date.now())` shape) and asks Go for the
 * pure aggregations over it: `analyze` (turnStats / threadTotals /
 * commandStats) and `otlp-turns` (toOtlp). Event folding itself stays in
 * `trace.ts` until a daemon/cache redesign retains raw events or builders
 * in Go. The spike `fold` / `otlp` event subcommands remain in the binary
 * and are covered by Go tests, but the plugin does not call them.
 *
 * Network sending stays in TypeScript (`server.ts` send path); this module
 * never touches the network and never reads plugin settings.
 */
import { spawn } from "node:child_process";
import { accessSync, constants } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import type { TurnStats } from "../breakdown.js";
import type { CommandStat, ThreadTotals } from "../insights.js";
import type { OtlpTraces } from "../otlp.js";
import type { Turn } from "../trace.js";
import type { ThreadInfo } from "../util.js";

export class GoCoreError extends Error {
  override readonly name = "GoCoreError";
}

/** Folded-turn analysis over one thread or many; the fold-stats budget. */
export const GO_FOLD_TIMEOUT_MS = 15_000;
export const GO_OTLP_TIMEOUT_MS = 15_000;
/** Folded-turn JSON plus OTLP output can run to MiBs; keep above that. */
export const GO_CORE_MAX_BUFFER = 16 * 1024 * 1024;
/**
 * Max serialized stdin bytes sent to the binary. Same bound as the Go
 * side (`maxStdinBytes` in main.go, which exits 2 over it); enforced
 * here before spawn so oversized folds fall back to TS without paying
 * spawn or buffer costs.
 */
export const GO_CORE_MAX_INPUT_BYTES = 64 * 1024 * 1024;
/** Stderr retained for diagnostics; excess drains. */
const STDERR_RETAIN_BYTES = 64 * 1024;
/** Grace after SIGTERM before SIGKILL escalation. */
const KILL_GRACE_MS = 500;

export interface GoAnalyzeThread {
  threadId: string;
  turnStats: TurnStats[];
  totals: ThreadTotals;
  commands: CommandStat[];
}

export interface GoAnalyzeOutput {
  now: number;
  threads: GoAnalyzeThread[];
  /** commandStats merged across all input threads (project-wide shape). */
  commands: CommandStat[];
}

let cachedBin: string | null = null;
let cachedEnvBin: string | undefined;

/**
 * Find the Go binary. Order: `AGENTTRACES_CORE_BIN`, then
 * `bin/agenttraces-core` relative to this module (covers both source
 * layout `lib/` and the bundled `dist/` layout), then `./bin/...` under
 * the working directory. A successful probe is cached for the life of
 * the plugin load; failures are re-probed on the next call so building
 * the binary late still works.
 */
export function resolveGoCoreBin(): string {
  const envBin = process.env.AGENTTRACES_CORE_BIN;
  if (envBin !== undefined && envBin !== "") {
    if (cachedBin !== null && cachedEnvBin === envBin) return cachedBin;
    cachedEnvBin = envBin;
    cachedBin = resolve(envBin);
    return cachedBin;
  }
  if (cachedBin !== null && cachedEnvBin === undefined) return cachedBin;

  const moduleDir = dirname(fileURLToPath(import.meta.url));
  const candidates = [
    join(moduleDir, "..", "bin", "agenttraces-core"),
    join(moduleDir, "bin", "agenttraces-core"),
    join(moduleDir, "..", "..", "bin", "agenttraces-core"),
    join(process.cwd(), "bin", "agenttraces-core"),
  ];
  for (const candidate of candidates) {
    try {
      accessSync(candidate, constants.R_OK | constants.X_OK);
      cachedEnvBin = undefined;
      cachedBin = candidate;
      return candidate;
    } catch {
      // Keep probing the next candidate.
    }
  }
  throw new GoCoreError(`agenttraces-core binary not found (looked in ${candidates.join(", ")})`);
}

function parseGoCoreOutput<T>(args: string[], stdout: string): T {
  const line = stdout.trim().split("\n")[0] ?? "";
  try {
    const parsed: unknown = JSON.parse(line);
    if (parsed === null || typeof parsed !== "object") {
      throw new Error("stdout was not a JSON object");
    }
    return parsed as T;
  } catch (cause) {
    throw new GoCoreError(
      `agenttraces-core ${args[0] ?? ""} returned unparseable output: ${
        cause instanceof Error ? cause.message : String(cause)
      }`,
    );
  }
}

/**
 * Spawn the binary with `input` on stdin. Stdin is written explicitly via
 * `spawn`, with timeout, stdout cap, stderr retain/drain, and
 * SIGTERM-to-SIGKILL escalation enforced by hand (ballast pattern).
 */
async function runGoCoreWithStdin<T>(args: string[], input: string, timeoutMs: number): Promise<T> {
  if (Buffer.byteLength(input, "utf8") > GO_CORE_MAX_INPUT_BYTES) {
    throw new GoCoreError(
      `agenttraces-core ${args[0] ?? ""} input exceeds ${GO_CORE_MAX_INPUT_BYTES} byte limit`,
    );
  }
  const bin = resolveGoCoreBin();
  const stdout = await new Promise<string>((resolvePromise, rejectPromise) => {
    const child = spawn(bin, args, { stdio: ["pipe", "pipe", "pipe"] });
    const outChunks: Buffer[] = [];
    const errChunks: Buffer[] = [];
    let outBytes = 0;
    let errBytes = 0;
    let settled = false;
    let closed = false;
    let killTimer: ReturnType<typeof setTimeout> | null = null;
    const killChild = (): void => {
      try {
        child.kill("SIGTERM");
      } catch {
        // Child already gone; the close handler owns final cleanup.
      }
      if (killTimer !== null) return;
      killTimer = setTimeout(() => {
        killTimer = null;
        if (!closed) {
          try {
            child.kill("SIGKILL");
          } catch {
            // Already reaped between the check and the kill.
          }
        }
      }, KILL_GRACE_MS);
      killTimer.unref?.();
    };
    const fail = (cause: unknown): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      rejectPromise(
        cause instanceof GoCoreError
          ? cause
          : new GoCoreError(
              `agenttraces-core ${args[0] ?? ""} failed: ${cause instanceof Error ? cause.message : String(cause)}`,
            ),
      );
    };
    const timer = setTimeout(() => {
      killChild();
      fail(new GoCoreError(`agenttraces-core ${args[0] ?? ""} timed out after ${timeoutMs}ms`));
    }, timeoutMs);
    child.on("error", (cause) => {
      killChild();
      fail(cause);
    });
    child.stdout.on("data", (chunk: Buffer) => {
      if (settled) return;
      outBytes += chunk.length;
      if (outBytes > GO_CORE_MAX_BUFFER) {
        killChild();
        fail(new GoCoreError(`agenttraces-core ${args[0] ?? ""} exceeded max output buffer`));
        return;
      }
      outChunks.push(chunk);
    });
    child.stderr.on("data", (chunk: Buffer) => {
      if (settled || errBytes >= STDERR_RETAIN_BYTES) return;
      const keep = Math.min(chunk.length, STDERR_RETAIN_BYTES - errBytes);
      errChunks.push(chunk.subarray(0, keep));
      errBytes += keep;
    });
    child.on("close", (code) => {
      closed = true;
      clearTimeout(timer);
      if (killTimer !== null) {
        clearTimeout(killTimer);
        killTimer = null;
      }
      if (settled) return;
      settled = true;
      if (code !== 0) {
        const stderr = Buffer.concat(errChunks).toString("utf8").trim().slice(0, 200);
        rejectPromise(
          new GoCoreError(
            `agenttraces-core ${args[0] ?? ""} failed with exit code ${code}${stderr === "" ? "" : ` (${stderr})`}`,
          ),
        );
        return;
      }
      resolvePromise(Buffer.concat(outChunks).toString("utf8"));
    });
    child.stdin.on("error", (cause) => {
      killChild();
      fail(cause);
    });
    child.stdin.end(input);
  });
  return parseGoCoreOutput<T>(args, stdout);
}

/**
 * turnStats + threadTotals + commandStats over folded turns, mirroring
 * `breakdown.ts` / `insights.ts` in Go. The reply carries one entry per
 * input thread, in input order. Any failure throws `GoCoreError`.
 */
export async function analyzeGoCore(
  threads: ReadonlyArray<{ threadId: string; turns: readonly Turn[] }>,
  now: number,
  commandsLimit = 50,
): Promise<GoAnalyzeOutput> {
  const input = JSON.stringify({ now, commands: commandsLimit, threads });
  const out = await runGoCoreWithStdin<GoAnalyzeOutput>(["analyze"], input, GO_FOLD_TIMEOUT_MS);
  if (
    !Array.isArray(out.threads) ||
    !Array.isArray(out.commands) ||
    out.threads.length !== threads.length ||
    out.threads.some(
      (thread) =>
        typeof thread?.threadId !== "string" ||
        !Array.isArray(thread.turnStats) ||
        !Array.isArray(thread.commands) ||
        thread.totals === null ||
        typeof thread.totals !== "object",
    )
  ) {
    throw new GoCoreError("agenttraces-core analyze returned an incomplete object");
  }
  return out;
}

/**
 * OTLP/JSON payload construction over folded turns, mirroring `otlp.ts`
 * `toOtlp` in Go. Any failure throws `GoCoreError`; the caller must fall
 * back to TS `toOtlp` so an export or auto-export send is never lost.
 */
export async function otlpTurnsGoCore(
  thread: Pick<ThreadInfo, "id" | "title" | "projectId" | "providerId">,
  turns: readonly Turn[],
  now: number,
  version: string,
): Promise<OtlpTraces> {
  const input = JSON.stringify({ now, version, thread, turns });
  const out = await runGoCoreWithStdin<OtlpTraces>(["otlp-turns"], input, GO_OTLP_TIMEOUT_MS);
  const spans = (out as OtlpTraces).resourceSpans?.[0]?.scopeSpans?.[0]?.spans;
  if (!Array.isArray((out as OtlpTraces).resourceSpans) || !Array.isArray(spans)) {
    throw new GoCoreError("agenttraces-core otlp-turns returned an incomplete object");
  }
  return out;
}
