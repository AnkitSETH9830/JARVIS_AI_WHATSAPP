#!/data/user/0/ai.antigem/files/usr/bin/env bash
# PrismX keepalive — run by the automation scheduler.
# 1. Watchdog gone  -> start it detached.
# 2. Bot alive but heartbeat stale (>120s) -> kill it; the watchdog restarts.
DIR=/data/user/0/ai.antigem/files/home/projects/prismx
cd "$DIR" || exit 1
LOG="$DIR/data/keepalive.log"
stamp() { date '+%Y-%m-%dT%H:%M:%S%z'; }

if ! pgrep -f 'watchdog.sh' >/dev/null 2>&1; then
  echo "[$(stamp)] watchdog missing — starting" >> "$LOG"
  (nohup setsid ./watchdog.sh >/dev/null 2>&1 &)
  sleep 2
fi

if pgrep -f '^\./prismx$' >/dev/null 2>&1; then
  HB="$DIR/data/heartbeat.json"
  if [ -f "$HB" ]; then
    AGE=$(( $(date +%s) - $(stat -c %Y "$HB" 2>/dev/null || echo 0) ))
    if [ "$AGE" -gt 420 ]; then
      echo "[$(stamp)] heartbeat stale ${AGE}s — restarting bot" >> "$LOG"
      pkill -f '^\./prismx$'
    fi
  fi
fi
exit 0
