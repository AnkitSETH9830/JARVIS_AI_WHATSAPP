package commands

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// -----------------------------------------------------------------------------
// /start — PrismX command deck (HDFC-style sectioned menu).
//
// Every feature is listed with a two-line description. Replying with the entry
// number either runs the command directly (AutoRun) or prints a usage card.
// -----------------------------------------------------------------------------

type deckEntry struct {
	Section string
	Title   string
	Desc1   string
	Desc2   string
	Usage   string
	AutoRun bool
}

var deckEntries = []deckEntry{
	// ── PRIVACY & VANISH ────────────────────────────────────────────────────
	{"🛡️ PRIVACY & VANISH", "Vanish", "Edit-to-decoy, then revoke the quoted message.", "Defeats cache-style anti-delete bots like PrismWA.", "/vanish", false},
	{"🛡️ PRIVACY & VANISH", "Ghost", "Send a text that self-destructs after N seconds.", "Window is configurable; default 10 seconds.", "/ghost <seconds> <text>", false},
	{"🛡️ PRIVACY & VANISH", "Shred", "Revoke your last N messages in this chat.", "Fast-delete path; media goes before it can be cached.", "/shred <n>", false},
	{"🛡️ PRIVACY & VANISH", "Anti-Delete", "Capture every message someone deletes in this chat.", "Instant alert plus permanent audit log entry.", "!antidelete on", false},
	{"🛡️ PRIVACY & VANISH", "Deleted Log", "List captured deleted messages for this chat.", "Recover text or media with `!deleted get <n>`.", "!deleted list", true},
	{"🛡️ PRIVACY & VANISH", "Digest", "Deleted-message summary for this chat.", "Counts per sender plus the five latest items.", "/digest", true},
	{"🛡️ PRIVACY & VANISH", "Panic Purge", "Wipe the audit vault and all cached media.", "Owner-only, one shot, no confirmation.", "/panic", false},

	// ── STATUS & CONTROL ────────────────────────────────────────────────────
	{"📡 STATUS & CONTROL", "Status", "Live bot card: uptime, link, cache, memory.", "Same data the Companion app renders.", "/status", true},
	{"📡 STATUS & CONTROL", "Companion App", "Server status, history and audit feed UI.", "Open it on the phone at the dashboard port.", "/companion", false},
	{"📡 STATUS & CONTROL", "Ping", "Round-trip latency and goroutine count.", "One-line health check.", "!ping", true},
	{"📡 STATUS & CONTROL", "Sleep / Wake", "Mute command processing, wake restores it.", "Wake always stays live while sleeping.", "!sleep | !wake", false},

	// ── AI ──────────────────────────────────────────────────────────────────
	{"🤖 AI", "Ask Prism", "Chat with the AI, vision included.", "Routes Gemini, OpenRouter, Groq or Ollama.", "@prism <text>", false},
	{"🤖 AI", "Catch Up", "Summarize what you missed in this chat.", "Reads the last 50 cached messages.", "!catchup", true},
	{"🤖 AI", "OCR / Read", "Extract text from a quoted image.", "`!sum` summarizes, `!tr` translates.", "!ocr", false},
	{"🤖 AI", "Imagine", "Generate an image from a text prompt.", "`!img` searches the web instead.", "!draw <prompt>", false},

	// ── MEDIA & VOICE ───────────────────────────────────────────────────────
	{"🎨 MEDIA & VOICE", "Sticker", "Turn a quoted image or video into WebP.", "`!toimg` reverses a sticker to an image.", "!s", false},
	{"🎨 MEDIA & VOICE", "View Once", "Reveal a view-once photo, video or voice note.", "Reply to the view-once message with the command.", "!vo", false},
	{"🎨 MEDIA & VOICE", "Transcribe", "Voice note to text through Groq Whisper.", "`!analyze` is the alias.", "!transcribe", false},
	{"🎨 MEDIA & VOICE", "TTS", "Generate speech with Fish Audio.", "`!voices` lists the available voices.", "!tts <voice> <text>", false},
	{"🎨 MEDIA & VOICE", "Play Music", "Search YouTube and send the audio.", "`!video` sends the video instead.", "!play <song>", false},

	// ── GROUP ADMIN ─────────────────────────────────────────────────────────
	{"👥 GROUP ADMIN", "Tag All", "Mention every member in the group.", "`!everyone` is the alias.", "!tagall <message>", false},
	{"👥 GROUP ADMIN", "Mute User", "Auto-revoke every message from that member.", "`!mutelist` shows the current mutes.", "!mute @user", false},
	{"👥 GROUP ADMIN", "Welcome", "Greeting text for new group members.", "`!poll` creates a poll in the chat.", "!welcome | !setwelcome", false},
	{"👥 GROUP ADMIN", "Notes", "Persistent snippet store per chat.", "`!notes`, `!tree`, `!getnote`, `!delnote`.", "!note save <key> <value>", false},
	{"👥 GROUP ADMIN", "Deadline PFP", "Countdown card rendered as group picture.", "`!deadline` shows the current countdown.", "!setdeadline <date> <desc>", false},

	// ── PARTY & CALLS ───────────────────────────────────────────────────────
	{"🎧 PARTY & CALLS", "Song Party", "Start a VoIP call and stream music into it.", "`!party add/skip/stop` steer the queue.", "!party start <song>", false},
	{"🎧 PARTY & CALLS", "Voicebot", "Real-time AI voice chat inside the call.", "Sub-400ms Groq Whisper pipeline.", "!party voicebot on", false},
	{"🎧 PARTY & CALLS", "Voice Pick", "Choose one of 29 character voices.", "`!party voices` lists them.", "!party voice <name>", false},

	// ── TOOLS & DOWNLOADS ───────────────────────────────────────────────────
	{"🧰 TOOLS & DOWNLOADS", "Universal DL", "Read any link from 15 sites, pick a quality.", "ankitseth.in downloader API; delivers the file here.", "/dl <url>", false},
	{"🧰 TOOLS & DOWNLOADS", "DL Platforms", "List every site the downloader supports.", "TikTok, IG, X, FB, YouTube, Reddit, Spotify and more.", "/dl platforms", true},
	{"🧰 TOOLS & DOWNLOADS", "Downloader", "Fetch media from IG, FB, Reddit, X, TikTok.", "Allowlisted hosts only, yt-dlp backend.", "!dl <url>", false},
	{"🧰 TOOLS & DOWNLOADS", "Reports", "Daily status reports and gamified points.", "`!reportboard` shows the leaderboard.", "!report", false},
	{"🧰 TOOLS & DOWNLOADS", "Reminders", "One-shot reminder timer.", "`!reminders` lists active timers.", "!remind 10m <text>", false},
	{"🧰 TOOLS & DOWNLOADS", "QR / PFP", "Generate a QR code or fetch a profile picture.", "`!pfp`, `!grouppfp`, `!qr <text>`.", "!qr <text>", false},
	{"🧰 TOOLS & DOWNLOADS", "Help", "Full upstream command reference.", "`/start` returns to this deck.", "!help", true},
}

type menuSession struct {
	Created time.Time
	Entries []deckEntry
}

var (
	menuMu       sync.Mutex
	menuSessions = make(map[string]*menuSession)
)

const menuTTL = 15 * time.Minute

func RegisterStartCommands(r *CommandRegistry) {
	r.RegisterPrefix("/start", handleStartMenu)
	r.RegisterPrefix("/menu", handleStartMenu)
	r.RegisterPrefix("!start", handleStartMenu)
	r.Register(func(text string) bool { return isNumericSelection(text) }, handleMenuSelection)
}

// IsMenuSelection reports whether text is a bare numeric menu pick.
func IsMenuSelection(text string) bool { return isNumericSelection(text) }

// HasActiveMenuSession reports whether chat has an unexpired deck session.
func HasActiveMenuSession(chat string) bool {
	menuMu.Lock()
	defer menuMu.Unlock()
	sess, ok := menuSessions[chat]
	if !ok {
		return false
	}
	if time.Since(sess.Created) > menuTTL {
		delete(menuSessions, chat)
		return false
	}
	return true
}

func isNumericSelection(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" || len(t) > 3 {
		return false
	}
	for _, r := range t {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func renderDeck() string {
	var sb strings.Builder
	sb.WriteString("🤖 *PRISMX · COMMAND DECK*\n")
	sb.WriteString("━━━━━━━━━━━━━━━━━━\n\n")
	sb.WriteString("Welcome to *PrismX*.\n")
	sb.WriteString("Select from the options below or *reply with a number* to get started.\n\n")

	lastSection := ""
	for i, e := range deckEntries {
		if e.Section != lastSection {
			lastSection = e.Section
			sb.WriteString("━━━━━━━━━━━━━━━━━━\n")
			sb.WriteString(e.Section + "\n")
			sb.WriteString("━━━━━━━━━━━━━━━━━━\n")
		}
		sb.WriteString(fmt.Sprintf("*%d.* *%s* — _%s_\n", i+1, e.Title, e.Desc1))
		sb.WriteString(fmt.Sprintf("   └ %s\n", e.Desc2))
	}
	sb.WriteString("━━━━━━━━━━━━━━━━━━\n")
	sb.WriteString("Reply with a *number* to run or inspect that feature.\n")
	sb.WriteString("`/start` reopens this deck · `!help` shows the raw command reference.")
	return sb.String()
}

func handleStartMenu(c *CommandContext) (bool, error) {
	fields := strings.Fields(strings.TrimSpace(c.RawText))
	if len(fields) > 1 && isNumericSelection(fields[1]) {
		idx, _ := strconv.Atoi(fields[1])
		return runDeckEntry(c, idx)
	}

	menuMu.Lock()
	menuSessions[c.ChatJID.String()] = &menuSession{
		Created: time.Now(),
		Entries: deckEntries,
	}
	menuMu.Unlock()

	return true, c.ReplyText(renderDeck())
}

func handleMenuSelection(c *CommandContext) (bool, error) {
	chat := c.ChatJID.String()

	menuMu.Lock()
	sess, ok := menuSessions[chat]
	if ok && time.Since(sess.Created) > menuTTL {
		delete(menuSessions, chat)
		ok = false
	}
	menuMu.Unlock()

	if !ok {
		return false, nil
	}

	idx, err := strconv.Atoi(strings.TrimSpace(c.RawText))
	if err != nil {
		return false, nil
	}
	return runDeckEntry(c, idx)
}

func runDeckEntry(c *CommandContext, idx int) (bool, error) {
	if idx < 1 || idx > len(deckEntries) {
		return true, c.ReplyText(fmt.Sprintf("⚠️ Pick a number between *1* and *%d*.", len(deckEntries)))
	}

	entry := deckEntries[idx-1]

	if entry.AutoRun && entry.Usage != "" && GlobalRegistry != nil {
		sub := *c
		sub.RawText = entry.Usage
		handled, err := GlobalRegistry.Dispatch(&sub)
		if handled {
			return true, err
		}
	}

	card := fmt.Sprintf("*%s*\n_%s_\n%s\n\n*Use:* `%s`", entry.Title, entry.Desc1, entry.Desc2, entry.Usage)
	return true, c.ReplyText(card)
}
