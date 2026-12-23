#!/data/user/0/ai.antigem/files/usr/bin/env bash
# ==============================================================================
# PrismX watchdog — keeps the bot alive forever.
# Restarts on crash, holds a Termux wake-lock, logs every cycle.
# ==============================================================================
set -uo pipefail
cd "$(dirname "$0")"

BIN="${PRISMX_BIN:-./prismx}"
LOG_DIR="data"
WATCH_LOG="$LOG_DIR/watchdog.log"
BOT_LOG="$LOG_DIR/prismx.log"

mkdir -p "$LOG_DIR"
termux-wake-lock 2>/dev/null || true

if [ ! -x "$BIN" ]; then
  echo "[watchdog] binary $BIN missing — run ./build.sh first" | tee -a "$WATCH_LOG"
  exit 1
fi

restarts=0
while true; do
  started=$(date +%s)
  echo "[$(date -Iseconds)] start $BIN (restart #$restarts)" >> "$WATCH_LOG"
  "$BIN" >> "$BOT_LOG" 2>&1
  code=$?
  ran=$(( $(date +%s) - started ))
  restarts=$((restarts + 1))
  echo "[$(date -Iseconds)] exit code=$code after ${ran}s" >> "$WATCH_LOG"
  if [ "$ran" -lt 30 ]; then
    sleep 5
  else
    sleep 2
  fi
done
