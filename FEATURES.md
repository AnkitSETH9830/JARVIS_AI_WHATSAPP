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

## 6. Universal Downloader (ankitseth.in)

Imports the operator's Universal Downloader API (`/universal-downloader/api`):
15 platforms — TikTok, Instagram, X, Facebook, YouTube, Reddit, Pinterest,
Threads, Snapchat, Twitch, Vimeo, Dailymotion, Telegram, Spotify, any page.

| Command | What it does |
|---|---|
| `/dl <url>` | Read the link: title, uploader, duration, quality ids |
| `/dl <url> <quality>` | Queue the job, poll it, deliver the file to WhatsApp |
| `/dl platforms` | Supported sites and hosts |

Quality tokens: `best`, `4k`, `2k`, `2160`, `1440`, `1080`, `720`, `480`, `360`, `240`, `audio`.
Delivery picks the right WhatsApp type by extension (image / video / audio / document).
Client: `pkg/udl/client.go`; command: `pkg/commands/udl.go`.

## 7. Operator ops

- `/digest` — deleted-log summary for this chat (counts per sender + latest five).
- `/panic` — owner-only: clear the audit vault and delete every cached media file.

## 8. Pairing + session bootstrap

- `PAIR_PHONE=91xxxxxxxxxx` in `.env` → the bot requests an 8-character
  pairing code (WhatsApp → Linked devices → Link with phone number) and
  auto-refreshes it every expiry. Current code is shown at `/companion`.
- `refreshWAWebVersion()` fetches the live WhatsApp web client version on
  boot and calls `store.SetWAVersion`; without it the pinned hypermeow build
  fails with `405 client outdated`.
- `OWNER_JIDS` in `.env` gates owner commands.

## 9. Live session hardening

- **Anti-delete is ON for every chat** (PrismX default). `!antidelete` turns the
  alert off for a chat; the audit row is still written either way.
- **Numeric deck replies from your own device** now dispatch: a bare number is
  accepted while a `/start` session is open for that chat.
- **Pairing code auto-refresh**: the loop re-requests a code every ~60 s and
  clears it at 140 s; the live code is exposed at `/companion`.
- **`keepalive.sh`** — run every 5 minutes by the automation scheduler:
  restarts `watchdog.sh` if missing, and kills a hung bot whose heartbeat is
  older than 120 s so the watchdog can restart it.
- **`[CMD]` log line** in `data/prismx.log` for every handled command.

## 10. Runs with or without AI keys

No `GEMINI_API_KEY` / `OPENROUTER_API_KEY` / `GROQ_API_KEY` needed for the
utility commands — each falls back to a free, keyless service:

| Command | Fallback | Source |
|---|---|---|
| `!calc` `!math` | local arithmetic parser | in-process, no network |
| `!define` `!dict` | dictionary lookup | api.dictionaryapi.dev |
| `!weather` `!forecast` | current conditions + today's range | wttr.in |
| `!tr` `!translate` | text translation | MyMemory API |
| `!img` `!image` | first Wikipedia page image | en.wikipedia.org API |
| `!fact` `!mindblown` `!quote` `!motivation` | local curated lists | in-process |
| `!imagine` `!draw` `!paint` `!genimage` | Pollinations tiers | keyless already |

Everything that still needs a real model (chat, roast, brainrot, summarize,
OCR, transcribe, catch-up, personas) now answers with a clear
"AI provider not configured" note instead of failing silently.

## 11. Self-vanish audit

`/vanish`, `/ghost` and `/shred` write their own audit row (sender label
`You (vanished by PrismX)`) because the bot never receives its own revoke frame
back. `/digest` and `!deleted list` now show self-vanished messages too.

## 12. Gemini (Helium / Hydrogen) — primary AI provider

`.env`: `AI_PROVIDER=gemini`, `GEMINI_MODEL=gemini-4-hydrogen`,
`GEMINI_THINKING_LEVEL=MEDIUM`, `GEMINI_API_KEY` (free-tier account, quota shared —
keep traffic light). The OpenRouter block stays in `.env` as a backup.

- **Endpoint**: `v1/models/...:generateContent`. `v1beta` answers 503
  "high demand" for helium/hydrogen far more often; `v1` answered in ~1.3 s.
- **Thinking level**: every Gemini request carries
  `generationConfig.thinkingConfig.thinkingLevel = MEDIUM` unless the caller
  set its own. `thought` parts in the response are skipped.
- **Chain**: configured model → `gemini-4-hydrogen` → `gemini-4-helium` →
  `gemini-3.1-flash-lite`. Two attempts per model; 500/502/503/429 get a 1.2 s
  backoff before the chain moves on.
- **Cross-provider fallback**: if the whole Gemini chain fails (quota spent),
  the request is retried on the OpenRouter free chain when a key is present, so
  commands keep answering instead of returning an error.
- **Voice notes**: Gemini accepts inline audio natively, so `!transcribe` on a
  voice note works on this provider (OpenRouter free cannot do audio).

## 13. OpenRouter (free tier) — backup AI provider

`.env` carries `AI_PROVIDER=openrouter`,
`OPENROUTER_MODEL=nvidia/nemotron-3-ultra-550b-a55b:free`, `OPENROUTER_API_KEY`.

**Model chain.** Free OpenRouter models share an upstream pool and return
HTTP 429/404 or an empty `content` field (reasoning-only models). Every
request now walks a verified chain and logs which model answered:

| Request | Chain |
|---|---|
| text | nemotron-3-ultra-550b → particle-1 → nemotron-3-nano-omni → nemotron-3.5-lightning |
| image | particle-1 → nemotron-3-nano-omni → nemotron-3.5-super-vl → gemma-4-31b-it |
| audio | nemotron-3-nano-omni → nemotron-3.5-super-vl |

**Voice notes.** Audio is transcoded with ffmpeg (ogg/opus → 16 kHz mono wav)
and sent as `input_audio`. OpenRouter requires a $0.50 balance for audio, so on
a free account `!transcribe` on a voice note replies with that exact reason and
points at `GROQ_API_KEY` (free Whisper) or `GEMINI_API_KEY` instead of failing
silently. Photo analysis with `!transcribe` works now.

**Free-tier caveat.** A model can still 429 on all four chain entries under
load. The reply then says so; retry a moment later.

## 14. Upstream feature surface (unchanged)

AI (Gemini / OpenRouter / Groq / Ollama, vision, OCR, catch-up, translate),
media (stickers, view-once reveal, transcribe, TTS, YouTube audio/video),
group admin (mute, welcome, tagall, polls, notes tree, deadlines + PFP card),
social downloader (`!dl` allowlisted yt-dlp), reports/streaks, party VoIP +
voicebot, reminders, QR/PFP tools, full dashboard API.
