#!/data/user/0/ai.antigem/files/usr/bin/env bash
# ==============================================================================
# PrismX launcher — always-on, supervised by watchdog.sh
#   ./start.sh          run under the watchdog (never exits)
#   ./start.sh once     run the binary in the foreground
# ==============================================================================
set -uo pipefail
cd "$(dirname "$0")"

termux-wake-lock 2>/dev/null || true
export GOLANG_PROTOBUF_REGISTRATION_CONFLICT=ignore
export PORT="${PORT:-3000}"

BIN="./prismx"
if [ ! -x "$BIN" ]; then
  for cand in ./prismbot ./prismbot-termux-arm64; do
    if [ -x "$cand" ]; then BIN="$cand"; break; fi
  done
fi

if [ ! -x "$BIN" ]; then
  echo "No binary found. Building..."
  CGO_ENABLED=0 go build -ldflags="-s -w" -o prismx .
  chmod +x ./prismx
  BIN="./prismx"
fi

echo "🤖 PrismX starting"
echo "🌐 Companion  : http://localhost:${PORT}/companion"
echo "🌐 Dashboard  : http://localhost:${PORT}/"

if [ "${1:-}" = "once" ]; then
  exec "$BIN"
fi

exec ./watchdog.sh
