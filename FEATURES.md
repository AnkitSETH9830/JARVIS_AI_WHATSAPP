# PrismX — the PrismWA fork

PrismX is PrismWA upstream (`Pritam2707/PrismWA`, v2 Go branch) with four
capability groups added: the `/start` command deck, the vanish suite, the
edit shield, and the Companion app — plus always-on supervision.

Run: `./start.sh` (watchdog, never exits) · `./start.sh once` (foreground)
Build: `./build.sh` · arm64: `./build.sh termux`
Dashboard: `http://localhost:3000/` · Companion: `http://localhost:3000/companion`

---

## 1. `/start` — the command deck

HDFC-style sectioned menu. Every feature is listed with a two-line
description. Reply with the entry number to run it (or print its usage).

Sections: 🛡️ Privacy & Vanish · 📡 Status & Control · 🤖 AI ·
🎨 Media & Voice · 👥 Group Admin · 🎧 Party & Calls · 🧰 Tools & Downloads.

Aliases: `/menu`, `!start`. `/start 7` jumps straight to entry 7.
A bare number only selects while a deck session is open (15 min TTL per chat).

## 2. Vanish suite (counter anti-delete)

| Command | What it does |
|---|---|
| `/vanish` (reply) | Edit the quoted own message to a decoy, then revoke it |
| `/vanish <text>` | Send, edit to decoy, revoke — full sequence |
| `/ghost <secs> <text>` | Send now, decoy + revoke after N seconds (default 10) |
| `/shred [n]` | Revoke your last N messages in this chat (default 5, max 50) |

Why it beats cache bots: PrismWA's `MessageStore.Put` overwrites a cached
message by ID and `extractMessageInfo` returns `""` for protocol frames. A
`MESSAGE_EDIT` frame therefore clobbers the cached original to empty; the
later revoke logs `[Message deleted]`. Media is defeated by the fast-delete
path: the download is async, so revoking before the file lands leaves
`LocalFilePath` empty in the audit record.

Honest limit: a bot that already cached plaintext keeps it until an edit
frame arrives. Vanish works because the edit lands before the revoke.

## 3. Edit shield (our anti-delete stays unbeatable)

`pkg/whatsapp/edit_shield.go` intercepts every `MESSAGE_EDIT` frame before it
can touch the cache. The original text is preserved verbatim and the edit is
appended to `CachedMessage.EditTrail`. An edit-then-delete attack on PrismX
still yields the original message in `!deleted`.

## 4. Companion app

Served from the bot: `GET /companion` — single-file, zero-dependency UI.
Polls `GET /api/companion/overview` every 5 s.

Shows: connection state and linked phone, uptime, cached messages, workers,
processed count, deleted-audit records, media files, goroutines, heap,
Go version, platform, PID, heartbeat age, the deleted-message history feed
(newest first, media badge) and the live log tail.

Standalone copy: `companion/index.html` — open it anywhere and pass the bot
URL as `?api=http://<phone-ip>:3000`.

## 5. Always-on

- `pkg/health` writes `data/heartbeat.json` every 10 s (atomic rename).
- `watchdog.sh` restarts the binary on any exit, holds a Termux wake-lock,
  backs off 5 s after a crash under 30 s, logs to `data/watchdog.log`.
- `boot/prismx.sh` — copy to `~/.termux/boot/` (Termux:Boot) for boot start.
- `fixDNS()` in `main.go` pins the pure-Go resolver to 8.8.8.8 so a
  `CGO_ENABLED=0` build resolves on Android.

## 6. Upstream feature surface (unchanged)

AI (Gemini / OpenRouter / Groq / Ollama, vision, OCR, catch-up, translate),
media (stickers, view-once reveal, transcribe, TTS, YouTube audio/video),
group admin (mute, welcome, tagall, polls, notes tree, deadlines + PFP card),
social downloader (`!dl` allowlisted yt-dlp), reports/streaks, party VoIP +
voicebot, reminders, QR/PFP tools, full dashboard API.
