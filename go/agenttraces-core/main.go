// agenttraces-core: CLI for the agent-traces pure fold/OTLP core.
// No network, no SDK, no writes outside stdout.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const usage = `usage:
  agenttraces-core fold [--file PATH] [--now MS] [--commands N] [--slowest N]
  agenttraces-core otlp [--file PATH] [--now MS] [--thread-id ID]
                        [--thread-title S] [--thread-project-id ID]
                        [--thread-provider-id ID] [--version S]
  agenttraces-core analyze   folded-turns JSON on stdin, stats on stdout
  agenttraces-core otlp-turns folded-turns JSON on stdin, OTLP/JSON on stdout
Input for fold/otlp: JSON array or JSONL of events from stdin (or --file).
Input for analyze/otlp-turns: one JSON object carrying folded Turn[].
One JSON object to stdout. Errors to stderr, exit 2.
`

type flagSet map[string]string

func parseFlags(args []string) (flagSet, []string, error) {
	flags := flagSet{}
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") {
			name := a[2:]
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				flags[name[:eq]] = name[eq+1:]
				continue
			}
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("flag --%s needs a value", name)
			}
			i++
			flags[name] = args[i]
		} else {
			positional = append(positional, a)
		}
	}
	return flags, positional, nil
}

func readInput(flags flagSet, positional []string) ([]byte, error) {
	if f, ok := flags["file"]; ok {
		return os.ReadFile(f)
	}
	if len(positional) > 0 {
		return os.ReadFile(positional[0])
	}
	return io.ReadAll(os.Stdin)
}

func optFloat(flags flagSet, name string) (*float64, error) {
	v, ok := flags[name]
	if !ok {
		return nil, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return nil, fmt.Errorf("flag --%s: %w", name, err)
	}
	return &f, nil
}

func optInt(flags flagSet, name string, def int) (int, error) {
	v, ok := flags[name]
	if !ok {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("flag --%s: %w", name, err)
	}
	if n < 0 {
		return 0, fmt.Errorf("flag --%s must be >= 0", name)
	}
	return n, nil
}

// maxStdinBytes bounds analyze / otlp-turns stdin. The shim
// (lib/gocore.ts GO_CORE_MAX_INPUT_BYTES) enforces the same bound
// before spawning; this is the binary-side backstop so a direct
// invocation cannot buffer unbounded input. Package var so tests
// can shrink it.
var maxStdinBytes int64 = 64 << 20

func readBoundedStdin(r io.Reader) ([]byte, error) {
	// Pre-size once at the cap: io.ReadAll on a LimitReader would
	// double-grow past the limit while probing for the extra byte.
	// (Cap is a fixed 64 MiB default; tests shrink it, never grow it.)
	var buf bytes.Buffer
	buf.Grow(int(maxStdinBytes + 1))
	if _, err := io.Copy(&buf, io.LimitReader(r, maxStdinBytes+1)); err != nil {
		return nil, err
	}
	if int64(buf.Len()) > maxStdinBytes {
		return nil, fmt.Errorf("stdin input exceeds %d byte limit", maxStdinBytes)
	}
	return buf.Bytes(), nil
}

func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("missing subcommand")
	}
	switch args[0] {
	case "fold":
		flags, positional, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		now, err := optFloat(flags, "now")
		if err != nil {
			return err
		}
		cmds, err := optInt(flags, "commands", 50)
		if err != nil {
			return err
		}
		slow, err := optInt(flags, "slowest", 8)
		if err != nil {
			return err
		}
		raw, err := readInput(flags, positional)
		if err != nil {
			return err
		}
		events, err := parseEvents(raw)
		if err != nil {
			return err
		}
		return writeJSON(foldEvents(events, foldOpts{now: now, commands: cmds, slowest: slow}))
	case "otlp":
		flags, positional, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		now, err := optFloat(flags, "now")
		if err != nil {
			return err
		}
		if v := flags["version"]; v != "" {
			threadVersion = v
		}
		raw, err := readInput(flags, positional)
		if err != nil {
			return err
		}
		events, err := parseEvents(raw)
		if err != nil {
			return err
		}
		var info threadInfo
		if v := flags["thread-title"]; v != "" {
			info.Title = v
		}
		if v := flags["thread-project-id"]; v != "" {
			info.ProjectID = &v
		}
		if v := flags["thread-provider-id"]; v != "" {
			info.ProviderID = &v
		}
		var tidFlag *string
		if v, ok := flags["thread-id"]; ok {
			tidFlag = &v
		}
		out, err := otlpForEvents(events, foldOpts{now: now, commands: 50, slowest: 8}, info, tidFlag)
		if err != nil {
			return err
		}
		return writeJSON(out)
	case "analyze":
		raw, err := readBoundedStdin(os.Stdin)
		if err != nil {
			return err
		}
		var in analyzeInput
		if err := decodeOneJSON(raw, &in); err != nil {
			return err
		}
		return writeJSON(analyzeTurns(in))
	case "otlp-turns":
		raw, err := readBoundedStdin(os.Stdin)
		if err != nil {
			return err
		}
		var in otlpTurnsInput
		if err := decodeOneJSON(raw, &in); err != nil {
			return err
		}
		return writeJSON(otlpForTurns(in))
	case "-h", "--help", "help":
		fmt.Fprint(os.Stdout, usage)
		return nil
	case "version":
		fmt.Fprintln(os.Stdout, "agenttraces-core (fold/otlp/analyze/otlp-turns)")
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "agenttraces-core:", err)
		os.Exit(2)
	}
}
