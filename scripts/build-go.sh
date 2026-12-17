#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$ROOT/bin"
cd "$ROOT/go/agenttraces-core"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o ../../bin/agenttraces-core .
printf '%s\n' "built: $ROOT/bin/agenttraces-core"
wc -c < "$ROOT/bin/agenttraces-core"
