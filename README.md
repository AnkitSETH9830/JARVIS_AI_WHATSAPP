# JARVIS_AI_WHATSAPP

An always-on, Android/Termux-friendly **WhatsApp AI Assistant & Media Automation Bot** built in Go (forked from PrismWA / `hypermeow`) with an **HDFC-style native interactive menu**, **private stealth privacy tools**, **Bengali/Hindi/Benglish/Hinglish → English voice translation**, **Fish Audio 32-voice TTS**, **built-in local Universal Downloader** (YouTube, YouTube Music, Spotify, Telegram, Instagram, X, Reddit, Vimeo & more), and a **live mobile Companion web app**.

![Banner](assets/banner.png)

> **Security Note:** This public repository contains **source code, assets, scripts, and tests only**. All credentials (`.env`), WhatsApp sessions (`data/prismbot.db`), cached media (`data/media/`), and logs are strictly excluded via `.gitignore`.

---

## Key Features

### Interactive Command Deck (`/start`)
- **60 features organized across 8 native WhatsApp categories** inside a scrollable `single_select` bottom-sheet picker + quick-reply action cards (`Menu` + category buttons).
- **Owner-only hidden mode:** control commands typed in any DM, group, or announcement-only community automatically revoke your trigger and reply privately inside your **Message yourself** chat.
- **`/target` (Pick Chat / Group):** inspect any joined group, community, or DM privately from **Message yourself**.
- **`/undo` / `/clear`:** delete PrismX's own menus and replies from the active session.

### Privacy, Anti-Delete & View-Once
- **Hidden Anti-Delete (default ON):** captures deleted texts, edit trails, photos, videos, audio, and stickers across all chats/groups/communities and delivers them privately to **Message yourself**.
- **Edit Shield + `/edited`:** logs original text before edits and sends instant private **Before / After** alerts.
- **Complete View-Once Auto-Capture + `!vo`:** detects `ViewOnceMessage`, `ViewOnceMessageV2`, `ViewOnceMessageV2Extension` (voice notes), and direct `ViewOnce: true` flags; silently saves & forwards incoming photos, videos, and voice notes to **Message yourself** with local cache fallback.
- **`/vanish`, `/ghost`, `/shred`, `/digest`, `/panic`:** decoy-edit-before-revoke, self-destructing messages, audit digests, and owner-only vault purge.

### AI, Voice & Languages
- **Multi-provider AI:** Gemini (`gemini-4-hydrogen`, MEDIUM thinking) with OpenRouter / Groq fallbacks and automatic keyless fallbacks for `!tr`, `!define`, `!weather`, `!calc`, `!fact`, and `!quote`.
- **`!toen` (Voice → English Only):** converts **Bengali, Hindi, English, Benglish, and Hinglish** voice notes/audio directly into natural **English text only** in a single Gemini call.
- **`!tts` & `!voices`:** 32 synced Fish Audio character voices (`s2.1-pro-free` model) with automatic multi-chunk Google Translate TTS fallback.
- **Vision & Productivity:** `!ocr`, `!catchup`, `!sum`, `!draw`/`!imagine`, `!img`, `!roast`, `!brainrot`, and anime roleplay personas.

### Native Local Media & Universal Downloader
- **Zero-sleep local Go engine (`pkg/udl`):** 15-platform catalog, SSRF guard, Telegram public post resolver, Spotify public embed resolver (`ytsearch1:` audio download), Vimeo embed config resolver, OpenGraph fallback, and local `yt-dlp` + `ffmpeg` (with `--js-runtimes node` and H.264/AAC MP4 selection for native WhatsApp playback).
- **`!yt` / `!watch` / `!music` / `!ytm` / `!spotify` / `!play` / `!video`:** interactive top-5 search picker with one-tap **Watch Video (720p)**, **Video (480p Fast)**, **Play Audio (MP3)**, and **Save to Downloads** (`/sdcard/Download`).
- **Multi-tap cards:** pick multiple formats from the same card within its 10-minute TTL without re-searching.
- **`/dl <url>` & `/platforms`:** quality buttons + **Play on WhatsApp** / **Save to Downloads**.
- **Stickers, conversion & tools:** `!s`, `!toimg`, `!togif`, `!toaudio`, `!tovn`, `!poll`, `!qr`, `!pfp`, `!grouppfp`, `!remind`/`!reminders`/`!cancelremind` (unique suffix IDs), hierarchical `!notes`, daily `!report` streaks, `!setdeadline` countdown PFPs, and `!channel <link>`.

### Companion Web App & Always-On Ops
- **Dashboard & Companion UI** on `http://localhost:3000/companion` (Status, live Logs bridge, Audit feed, System diagnostics) plus native local API endpoints (`/api/udl/platforms`, `/api/udl/info`, `/api/companion/overview`, `/api/companion/logs`, `/api/companion/channel/follow`).
- **Always-on Termux stack:** `watchdog.sh`, `keepalive.sh` (Android Doze-safe 420s heartbeat threshold), `data/heartbeat.json`, and `boot/prismx.sh`.

---

## Quick Start (Termux / Linux)

```bash
git clone https://github.com/AnkitSETH9830/JARVIS_AI_WHATSAPP.git
cd JARVIS_AI_WHATSAPP
cp .env.example .env
# Edit .env with your own OWNER_JIDS and API keys (Gemini / Fish Audio / etc.)

# Prerequisites: Go, ffmpeg, yt-dlp, node
./build.sh
./start.sh   # launches under watchdog.sh with dashboard at http://localhost:3000/companion
```

---

## Tests

```bash
go vet ./...
go test -count=1 ./pkg/...
```

See [FEATURES.md](FEATURES.md) for the full feature map.

---

## Credits & License

Built by [Ankit Seth](https://ankitseth.in) — forked from `Pritam2707/PrismWA` using `github.com/polymorfa/hypermeow`.
