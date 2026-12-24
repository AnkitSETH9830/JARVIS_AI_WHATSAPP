package commands

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/polymorfa/hypermeow/types"

	"whatsapp-bot/pkg/config"
	"whatsapp-bot/pkg/store"
)

// -----------------------------------------------------------------------------
// /start — PrismX HDFC-style native interactive command deck.
//
// Sends native WhatsApp InteractiveMessage / NativeFlowMessage cards:
//   - Main Welcome card with a `single_select` "Menu" button that opens the
//     native radio-button bottom sheet listing all 7 categories.
//   - Quick Actions card with native `quick_reply` buttons (Status, Deleted Log,
//     Digest).
//   - Category cards with a `single_select` list of every feature in that
//     section plus up to 3 top `quick_reply` buttons.
//
// Fallback: `/start text` prints the full plain-text deck, and bare numeric
// replies (`1`..`N`) continue to work while a session is open.
// -----------------------------------------------------------------------------

type deckEntry struct {
	Section string
	Title   string
	Desc1   string
	Desc2   string
	Usage   string
	AutoRun bool
}

type deckCategory struct {
	Slug        string
	Title       string // max 24 chars for WhatsApp single_select row title
	Section     string
	Description string // max 72 chars for WhatsApp single_select row description
}

const interactiveIDPrefix = "prismx:"

var deckCategories = []deckCategory{
	{Slug: "privacy", Title: "Privacy & Vanish", Section: "🛡️ PRIVACY & VANISH", Description: "Vanish, ghost, shred, anti-delete, edited log & digest"},
	{Slug: "status", Title: "Status & Control", Section: "📡 STATUS & CONTROL", Description: "Live status, companion app, ping, sleep, target & undo"},
	{Slug: "ai", Title: "AI & Assistant", Section: "🤖 AI & ASSISTANT", Description: "Ask Prism, catch up, OCR, summary, translate, calc, weather"},
	{Slug: "fun", Title: "Fun & Personas", Section: "🎭 FUN & PERSONAS", Description: "Draw AI art, fact, quote, roast, brainrot & personas"},
	{Slug: "media", Title: "Media & Voice", Section: "🎨 MEDIA & VOICE", Description: "View-once, Voice→EN, transcribe, TTS, stickers & music"},
	{Slug: "group", Title: "Group Admin", Section: "👥 GROUP ADMIN", Description: "Tag all, mute, welcome, stats, poll, notes & deadlines"},
	{Slug: "party", Title: "Party & Calls", Section: "🎧 PARTY & CALLS", Description: "Song party VoIP calls, queue, voicebot & voice picker"},
	{Slug: "tools", Title: "Tools & Downloads", Section: "🧰 TOOLS & DOWNLOADS", Description: "Universal DL, social DL, reports, reminders, QR & help"},
}

var deckEntries = []deckEntry{
	// ── PRIVACY & VANISH (8) ────────────────────────────────────────────────
	{"🛡️ PRIVACY & VANISH", "Vanish", "Edit-to-decoy, then revoke the quoted message.", "Defeats cache-style anti-delete bots like PrismWA.", "/vanish", false},
	{"🛡️ PRIVACY & VANISH", "Ghost", "Send a text that self-destructs after N seconds.", "Window is configurable; default 10 seconds.", "/ghost <seconds> <text>", false},
	{"🛡️ PRIVACY & VANISH", "Shred", "Revoke your last N messages in this chat.", "Fast-delete path; media goes before it can be cached.", "/shred <n>", false},
	{"🛡️ PRIVACY & VANISH", "Anti-Delete", "Capture every message someone deletes in this chat.", "Instant alert plus permanent audit log entry.", "!antidelete on", false},
	{"🛡️ PRIVACY & VANISH", "Deleted Log", "List captured deleted messages for this chat.", "Recover text or media with `!deleted get <n>`.", "!deleted list", true},
	{"🛡️ PRIVACY & VANISH", "Edited Log", "Show before & after text of edited messages.", "Live private alerts + `/edited all` history.", "/edited", true},
	{"🛡️ PRIVACY & VANISH", "Digest", "Deleted-message summary for this chat.", "Counts per sender plus the five latest items.", "/digest", true},
	{"🛡️ PRIVACY & VANISH", "Panic Purge", "Wipe the audit vault and all cached media.", "Owner-only, one shot, no confirmation.", "/panic", false},

	// ── STATUS & CONTROL (6) ────────────────────────────────────────────────
	{"📡 STATUS & CONTROL", "Status", "Live bot card: uptime, link, cache, memory.", "Same data the Companion app renders.", "/status", true},
	{"📡 STATUS & CONTROL", "Companion App", "Server status, history and audit feed UI.", "Open it on the phone at the dashboard port.", "/companion", true},
	{"📡 STATUS & CONTROL", "Ping", "Round-trip latency and goroutine count.", "One-line health check.", "!ping", true},
	{"📡 STATUS & CONTROL", "Sleep / Wake", "Mute command processing, wake restores it.", "Wake always stays live while sleeping.", "!sleep | !wake", false},
	{"📡 STATUS & CONTROL", "Pick Chat / Group", "Select any group, community or DM to inspect privately.", "Works even where you are not admin; zero trace.", "/target", true},
	{"📡 STATUS & CONTROL", "Undo / Clear", "Delete all menus & bot replies from this session.", "Clears PrismX's own messages & resets menu state.", "/undo", true},

	// ── AI & ASSISTANT (8) ──────────────────────────────────────────────────
	{"🤖 AI & ASSISTANT", "Ask Prism", "Chat with AI, vision included (`!ai`, `!solve`).", "Routes Gemini or OpenRouter with fallback.", "@prism <text>", false},
	{"🤖 AI & ASSISTANT", "Catch Up", "Summarize what you missed in this chat.", "Reads the last 50 cached messages.", "!catchup", true},
	{"🤖 AI & ASSISTANT", "OCR / Read", "Extract text from a quoted or attached image.", "Aliases: `!read`, `!scan`.", "!ocr", false},
	{"🤖 AI & ASSISTANT", "Summarize", "Summarize long text or a quoted message.", "Aliases: `!summarize`, `!tldr`.", "!sum <text>", false},
	{"🤖 AI & ASSISTANT", "Translate", "Translate text to any language.", "Auto-falls back to free translation if AI is busy.", "!tr <lang> <text>", false},
	{"🤖 AI & ASSISTANT", "Calculator", "Evaluate math & percentages offline.", "Example: `!calc 15% of 4500`.", "!calc <expr>", false},
	{"🤖 AI & ASSISTANT", "Weather", "Current weather & forecast for any city.", "Auto-falls back to wttr.in if AI is busy.", "!weather <city>", false},
	{"🤖 AI & ASSISTANT", "Dictionary", "Word definition, phonetic & examples.", "Auto-falls back to Free Dictionary API.", "!define <word>", false},

	// ── FUN & PERSONAS (6) ──────────────────────────────────────────────────
	{"🎭 FUN & PERSONAS", "Imagine / Draw", "Generate AI artwork from a text prompt.", "Aliases: `!imagine`, `!paint`, `!genimage`.", "!draw <prompt>", false},
	{"🎭 FUN & PERSONAS", "Fact / Quote", "Random mindblowing fact or daily quote.", "Aliases: `!mindblown`, `!motivation`.", "!fact", true},
	{"🎭 FUN & PERSONAS", "Roast", "Generate a roast of a user or quoted message.", "Aliases: `!cook`, `!burn`.", "!roast @user", false},
	{"🎭 FUN & PERSONAS", "Brainrot", "Rewrite text in Gen-Z slang.", "Aliases: `!yap`, `!skibidi`.", "!brainrot <text>", false},
	{"🎭 FUN & PERSONAS", "AI Mode / Model", "Switch AI provider or active model.", "`!aimode gemini|openrouter|groq`, `!model <id>`.", "!aimode", true},
	{"🎭 FUN & PERSONAS", "Style / Personas", "Set tone or chat with anime personas.", "`!style formal|genz|self` · `!zero2` `!gojo` `!sukuna`", "!style", true},

	// ── MEDIA & VOICE (10) ──────────────────────────────────────────────────
	{"🎨 MEDIA & VOICE", "View Once", "Auto-captures & reveals view-once photo/video/audio.", "All incoming view-once saves privately to self-chat.", "!vo", false},
	{"🎨 MEDIA & VOICE", "Voice to English", "Bengali/Hindi/Benglish/Hinglish voice → English only.", "Aliases: `!voiceen`, `!audioen`, `!listen`.", "!toen", false},
	{"🎨 MEDIA & VOICE", "Transcribe", "Verbatim voice-note transcript or image analysis.", "`!transcribe en` also outputs English only.", "!transcribe", false},
	{"🎨 MEDIA & VOICE", "TTS Speech", "Generate voice notes with 32 Fish Audio voices.", "Live Fish Audio key active (`trump`, `sreyan`, `modi`).", "!tts <voice> <text>", false},
	{"🎨 MEDIA & VOICE", "Voice List", "Show all 32 available TTS character voices.", "Instant list for `!tts` and `!party voice`.", "!voices", true},
	{"🎨 MEDIA & VOICE", "Sticker / GIF", "Convert image/video to sticker or reverse it.", "`!s`, `!toimg`, `!togif`.", "!s", false},
	{"🎨 MEDIA & VOICE", "Audio Convert", "Extract MP3/audio or turn audio into voice note.", "`!toaudio`, `!tomp3`, `!tovn`.", "!toaudio", false},
	{"🎨 MEDIA & VOICE", "Play Music", "Search YT Music/Spotify or `!play` with picker.", "Supports `!music`, `!ytm`, `!spotify`, Spotify links.", "!music <song>", false},
	{"🎨 MEDIA & VOICE", "Play Video", "Search YouTube & pick 720p/480p/Audio/Save.", "Supports `!yt`, `!watch`, `!video`, `!search`.", "!yt <query>", false},
	{"🎨 MEDIA & VOICE", "Image Search", "Search & send images from the web.", "Uses Wikipedia fallback without Serper key.", "!img <query>", false},

	// ── GROUP ADMIN (8) ─────────────────────────────────────────────────────
	{"👥 GROUP ADMIN", "Tag All", "Mention every member in the group.", "Alias: `!everyone` (admin/owner only).", "!tagall <message>", false},
	{"👥 GROUP ADMIN", "Mute / Unmute", "Auto-revoke every message from a member.", "`!unmute @user`, `!mutelist`.", "!mute @user", false},
	{"👥 GROUP ADMIN", "Welcome", "Greeting text for new group members.", "Toggle `!welcome on|off`, set `!setwelcome <msg>`.", "!welcome", false},
	{"👥 GROUP ADMIN", "Stats / Top", "Group message counts & activity leaderboard.", "`!stats`, `!leaderboard`, `!top`.", "!stats", false},
	{"👥 GROUP ADMIN", "Poll", "Create a native WhatsApp poll in chat.", "Supports up to 12 options.", "!poll \"Q\" \"A\" \"B\"", false},
	{"👥 GROUP ADMIN", "Notes / Tree", "Hierarchical snippet & media storage.", "`!notes`, `!tree`, `!cd`, `!getnote`, `!delnote`.", "!notes", true},
	{"👥 GROUP ADMIN", "Deadline PFP", "Countdown banner rendered as group photo.", "`!deadline`, `!updatepfp`, `!cleardeadline`.", "!setdeadline <YYYY-MM-DD> <title>", false},
	{"👥 GROUP ADMIN", "React", "React to a quoted message with an emoji.", "Alias: `!r <emoji>`.", "!react 🔥", false},

	// ── PARTY & CALLS (4) ───────────────────────────────────────────────────
	{"🎧 PARTY & CALLS", "Song Party", "Start a VoIP call and stream music into it.", "Aliases: `!songparty`, `!meowcaller`, `!caller`.", "!party start <song>", false},
	{"🎧 PARTY & CALLS", "Party Queue", "Check queue, skip, pause, resume or stop.", "`!party add/queue/skip/pause/resume/stop`.", "!party queue", false},
	{"🎧 PARTY & CALLS", "Voicebot", "Real-time AI voice chat inside the call.", "Toggle `!party voicebot on|off`.", "!party voicebot on", false},
	{"🎧 PARTY & CALLS", "Voice Pick", "Choose one of 32 character voices for calls.", "`!party voices` lists all synced voices.", "!party voice <name>", false},

	// ── TOOLS & DOWNLOADS (10) ──────────────────────────────────────────────
	{"🧰 TOOLS & DOWNLOADS", "Universal DL", "Read any link from 15 sites with quality buttons.", "Choose Play on WhatsApp or Save to Downloads.", "/dl <url>", false},
	{"🧰 TOOLS & DOWNLOADS", "DL Platforms", "List every site Universal DL supports.", "TikTok, IG, X, FB, YouTube, Reddit, Spotify & more.", "/dl platforms", true},
	{"🧰 TOOLS & DOWNLOADS", "Social DL", "Direct yt-dlp fetch for IG, FB, X, TikTok, Reddit.", "Aliases: `!ig`, `!fb`, `!tw`, `!tiktok`, `!pin`.", "!dl <url>", false},
	{"🧰 TOOLS & DOWNLOADS", "Reports", "Submit daily status report & earn points.", "Also `!mystatus`, `!streak`, `!reportgroup`.", "!report <text>", false},
	{"🧰 TOOLS & DOWNLOADS", "Report Board", "View daily report points & streak leaderboard.", "Aliases: `!streaks`, `!points`, `!reportleaderboard`.", "!reportboard", true},
	{"🧰 TOOLS & DOWNLOADS", "Reminders", "Set a one-shot reminder timer.", "Formats: `30s`, `10m`, `2h`, `1d`.", "!remind 10m <text>", false},
	{"🧰 TOOLS & DOWNLOADS", "My Reminders", "List active timers & cancel with short ID.", "Cancel via `!cancelremind <id>`.", "!reminders", true},
	{"🧰 TOOLS & DOWNLOADS", "Auto-Reply", "Manage keyword auto-reply rules.", "Add with `!autoreply add <trigger> | <reply>`.", "!autoreply", true},
	{"🧰 TOOLS & DOWNLOADS", "QR / PFP", "Generate a QR code or fetch a profile picture.", "`!qr <text>`, `!pfp @user`, `!grouppfp`.", "!qr <text>", false},
	{"🧰 TOOLS & DOWNLOADS", "Help", "Full upstream command reference.", "`!help party|ai|media|tools|admin`.", "!help", true},
}

type menuSession struct {
	Created       time.Time
	Entries       []deckEntry
	TargetChatJID types.JID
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
	r.RegisterPrefix("/companion", handleCompanionCommand)
	r.RegisterPrefix("!companion", handleCompanionCommand)
	r.Register(func(text string) bool { return IsInteractiveSelection(text) }, handleInteractiveSelection)
	r.Register(func(text string) bool { return isNumericSelection(text) }, handleMenuSelection)
}

// IsInteractiveSelection reports whether text is a PrismX native interactive ID.
func IsInteractiveSelection(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), interactiveIDPrefix)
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

func touchMenuSession(chat string, target types.JID) {
	menuMu.Lock()
	if target.IsEmpty() {
		if prev, ok := menuSessions[chat]; ok && !prev.TargetChatJID.IsEmpty() {
			target = prev.TargetChatJID
		}
	}
	menuSessions[chat] = &menuSession{
		Created:       time.Now(),
		Entries:       deckEntries,
		TargetChatJID: target,
	}
	menuMu.Unlock()
}

func getSessionTarget(chat string) types.JID {
	menuMu.Lock()
	defer menuMu.Unlock()
	if sess, ok := menuSessions[chat]; ok && time.Since(sess.Created) <= menuTTL {
		return sess.TargetChatJID
	}
	return types.EmptyJID
}

func targetLabel(c *CommandContext) string {
	target := c.EffectiveTargetChat()
	if target.IsEmpty() || c.IsSelfChat(target) {
		return ""
	}
	if store.GlobalStore != nil {
		if name := store.GlobalStore.GetContact(target.String()); name != "" {
			return name
		}
	}
	if target.User != "" {
		return target.User
	}
	return strings.Split(target.String(), "@")[0]
}

// preparePrivateContext redirects owner control/menu commands to Ankit's
// private "Message yourself" self-chat and revokes the trigger message if it
// was typed inside another contact's DM or group.
// Returns (nil, false) when a non-owner tries to invoke private menus.
func preparePrivateContext(c *CommandContext) (*CommandContext, bool) {
	if !c.IsSenderOwner() {
		return nil, false
	}
	priv, redirected := c.PrivateOwnerContext()
	if redirected {
		go c.RevokeTrigger()
		touchMenuSession(priv.ChatJID.String(), priv.TargetChatJID)
	} else {
		// Inside self-chat: keep using the last bound target chat (if any)
		if priv.TargetChatJID.IsEmpty() || c.IsSelfChat(priv.TargetChatJID) {
			if bound := getSessionTarget(priv.ChatJID.String()); !bound.IsEmpty() {
				priv.TargetChatJID = bound
			}
		}
		touchMenuSession(priv.ChatJID.String(), priv.TargetChatJID)
	}
	return priv, true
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

func findCategoryBySlug(slug string) (deckCategory, bool) {
	for _, cat := range deckCategories {
		if cat.Slug == slug {
			return cat, true
		}
	}
	return deckCategory{}, false
}

func findCategoryBySection(section string) (deckCategory, bool) {
	for _, cat := range deckCategories {
		if cat.Section == section {
			return cat, true
		}
	}
	return deckCategory{}, false
}

func entriesForSection(section string) []struct {
	Index int // 1-based global index into deckEntries
	Entry deckEntry
} {
	out := make([]struct {
		Index int
		Entry deckEntry
	}, 0, 8)
	for i, e := range deckEntries {
		if e.Section == section {
			out = append(out, struct {
				Index int
				Entry deckEntry
			}{Index: i + 1, Entry: e})
		}
	}
	return out
}

func clipText(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return strings.TrimSpace(s[:maxLen-1]) + "…"
}

func buildMainMenuSections() []ListSection {
	rows := make([]ListRow, 0, len(deckCategories)+2)
	for _, cat := range deckCategories {
		rows = append(rows, ListRow{
			ID:          interactiveIDPrefix + "cat:" + cat.Slug,
			Title:       clipText(cat.Title, 24),
			Description: clipText(cat.Description, 72),
		})
	}
	rows = append(rows, ListRow{
		ID:          interactiveIDPrefix + "cmd:status",
		Title:       "Live Bot Status",
		Description: "Uptime, memory, workers & connection health",
	})
	rows = append(rows, ListRow{
		ID:          interactiveIDPrefix + "cmd:companion",
		Title:       "Companion Web App",
		Description: "Open status, live logs & audit feed in browser",
	})
	return []ListSection{{Title: "PrismX Services", Rows: rows}}
}

// buildAllFeaturesSections puts all 35 PrismX commands in one multi-section
// native WhatsApp `single_select` dropdown sheet.
func buildAllFeaturesSections() []ListSection {
	sections := make([]ListSection, 0, len(deckCategories))
	for _, cat := range deckCategories {
		items := entriesForSection(cat.Section)
		rows := make([]ListRow, 0, len(items))
		for _, it := range items {
			rows = append(rows, ListRow{
				ID:          fmt.Sprintf("%sitem:%d", interactiveIDPrefix, it.Index),
				Title:       clipText(it.Entry.Title, 24),
				Description: clipText(it.Entry.Desc1, 72),
			})
		}
		sections = append(sections, ListSection{
			Title: clipText(cat.Title, 24),
			Rows:  rows,
		})
	}
	return sections
}

func buildCategorySections(cat deckCategory) []ListSection {
	items := entriesForSection(cat.Section)
	rows := make([]ListRow, 0, len(items)+1)
	for _, it := range items {
		rows = append(rows, ListRow{
			ID:          fmt.Sprintf("%sitem:%d", interactiveIDPrefix, it.Index),
			Title:       clipText(it.Entry.Title, 24),
			Description: clipText(it.Entry.Desc1, 72),
		})
	}
	rows = append(rows, ListRow{
		ID:          interactiveIDPrefix + "home",
		Title:       "Main Menu",
		Description: "Back to all PrismX categories",
	})
	return []ListSection{{Title: clipText(cat.Title, 24), Rows: rows}}
}

func buildCategoryQuickButtons(cat deckCategory) []QuickButton {
	items := entriesForSection(cat.Section)
	limit := len(items)
	if limit > 3 {
		limit = 3
	}
	btns := make([]QuickButton, 0, limit)
	for i := 0; i < limit; i++ {
		it := items[i]
		btns = append(btns, QuickButton{
			ID:    fmt.Sprintf("%sitem:%d", interactiveIDPrefix, it.Index),
			Title: clipText(it.Entry.Title, 20),
		})
	}
	return btns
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

func sendMainInteractiveMenu(c *CommandContext) error {
	// Card 1: HDFC-style mixed card (`single_select` dropdown with ALL 35 commands
	// grouped into 7 sections + top quick_reply actions). Always sent strictly to
	// the owner's private self-chat so other contacts never see the menu.
	body := fmt.Sprintf("Welcome to PrismX!\nTap Menu below to browse all %d commands, or pick a quick action.", len(deckEntries))
	footer := "Private menu · /start text for plain list"
	if tgt := targetLabel(c); tgt != "" {
		body = fmt.Sprintf("Welcome to PrismX! (Private)\nTarget chat: *%s*\nTap Menu below to browse all %d commands.", tgt, len(deckEntries))
		footer = "Only you see this · Target: " + clipText(tgt, 28)
	}
	if err := c.ReplyMixedMenu(
		"PrismX",
		body,
		footer,
		"Menu",
		buildAllFeaturesSections(),
		[]QuickButton{
			{ID: interactiveIDPrefix + "cmd:target", Title: "Pick Chat / Group"},
			{ID: interactiveIDPrefix + "cmd:deleted", Title: "Deleted Log"},
			{ID: interactiveIDPrefix + "cmd:status", Title: "Status"},
			{ID: interactiveIDPrefix + "cmd:undo", Title: "Undo / Clear"},
		},
		renderDeck(),
	); err != nil {
		return err
	}

	// Card 2: HDFC-style category quick-reply buttons (one tap into each section).
	catButtons := make([]QuickButton, 0, len(deckCategories))
	for _, cat := range deckCategories {
		catButtons = append(catButtons, QuickButton{
			ID:    interactiveIDPrefix + "cat:" + cat.Slug,
			Title: clipText(cat.Title, 20),
		})
	}
	_ = c.ReplyQuickButtons(
		"Browse by Category",
		"Or jump straight into a section:",
		"",
		catButtons,
		"",
	)
	return nil
}

func sendCategoryMenu(c *CommandContext, cat deckCategory) error {
	items := entriesForSection(cat.Section)
	var fallback strings.Builder
	fallback.WriteString(fmt.Sprintf("*%s*\n%s\n\n", cat.Section, cat.Description))
	for _, it := range items {
		fallback.WriteString(fmt.Sprintf("*%d.* *%s* — %s\n", it.Index, it.Entry.Title, it.Entry.Desc1))
	}
	fallback.WriteString("\nReply with a number or `/start` for the main menu.")

	// Mixed card: native `:☰ Menu` listing EVERY command in this category +
	// direct `quick_reply` buttons for quick access + Main Menu return!
	quick := make([]QuickButton, 0, len(items)+1)
	for _, it := range items {
		quick = append(quick, QuickButton{
			ID:    fmt.Sprintf("%sitem:%d", interactiveIDPrefix, it.Index),
			Title: clipText(it.Entry.Title, 20),
		})
	}
	quick = append(quick, QuickButton{ID: interactiveIDPrefix + "home", Title: "Main Menu"})

	return c.ReplyMixedMenu(
		cat.Title,
		fmt.Sprintf("%s\nTap a command below or open Menu.", cat.Description),
		"PrismX · "+cat.Title,
		"Menu",
		buildCategorySections(cat),
		quick,
		fallback.String(),
	)
}

func handleStartMenu(c *CommandContext) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		// Silently ignore non-owners so PrismX menus are never revealed.
		return true, nil
	}

	fields := strings.Fields(strings.TrimSpace(c.RawText))
	if len(fields) > 1 {
		arg := strings.ToLower(fields[1])
		if isNumericSelection(arg) {
			idx, _ := strconv.Atoi(arg)
			return runDeckEntry(priv, idx)
		}
		if arg == "text" || arg == "full" || arg == "list" {
			return true, priv.ReplyText(renderDeck())
		}
		if cat, found := findCategoryBySlug(arg); found {
			return true, sendCategoryMenu(priv, cat)
		}
	}

	return true, sendMainInteractiveMenu(priv)
}

func handleCompanionCommand(c *CommandContext) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}
	port := "3000"
	if config.AppConfig != nil && config.AppConfig.DashboardPort != "" {
		port = config.AppConfig.DashboardPort
	}
	state := "active"
	cached := 0
	if store.GlobalStore != nil {
		if store.GlobalStore.IsSleeping() {
			state = "sleeping"
		}
		cached = store.GlobalStore.Count()
	}
	url := fmt.Sprintf("http://localhost:%s/companion", port)
	dashURL := fmt.Sprintf("http://localhost:%s/", port)
	text := fmt.Sprintf(
		"📱 *PrismX Companion*\n\n"+
			"Open on this device:\n%s\n\n"+
			"Full Dashboard:\n%s\n\n"+
			"• State: *%s*\n"+
			"• Cached messages: *%d*\n"+
			"• Anti-delete: *Default ON*",
		url, dashURL, state, cached,
	)
	err := priv.ReplyQuickButtons(
		"PrismX Companion",
		text,
		"Private · Only you see this",
		[]QuickButton{
			{ID: interactiveIDPrefix + "cmd:status", Title: "Status"},
			{ID: interactiveIDPrefix + "cmd:digest", Title: "Digest"},
			{ID: interactiveIDPrefix + "home", Title: "Main Menu"},
		},
		text,
	)
	return true, err
}

func handleInteractiveSelection(c *CommandContext) (bool, error) {
	id := strings.TrimSpace(c.RawText)
	if !strings.HasPrefix(id, interactiveIDPrefix) {
		return false, nil
	}
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}
	action := strings.TrimPrefix(id, interactiveIDPrefix)

	switch {
	case action == "home":
		return true, sendMainInteractiveMenu(priv)

	case strings.HasPrefix(action, "cat:"):
		slug := strings.TrimPrefix(action, "cat:")
		cat, found := findCategoryBySlug(slug)
		if !found {
			return true, sendMainInteractiveMenu(priv)
		}
		return true, sendCategoryMenu(priv, cat)

	case strings.HasPrefix(action, "item:"):
		idx, err := strconv.Atoi(strings.TrimPrefix(action, "item:"))
		if err != nil {
			return true, sendMainInteractiveMenu(priv)
		}
		return runDeckEntry(priv, idx)

	case action == "cmd:status":
		return runDeckCommand(priv, "/status")

	case action == "cmd:deleted":
		return runDeckCommand(priv, "!deleted list")

	case action == "cmd:edited":
		sub := *priv
		sub.RawText = "/edited"
		return handleEditedLog(&sub)

	case action == "cmd:edited_all":
		sub := *priv
		sub.RawText = "/edited all"
		return handleEditedLog(&sub)

	case action == "cmd:digest":
		return runDeckCommand(priv, "/digest")

	case action == "cmd:companion":
		return handleCompanionCommand(priv)

	case action == "cmd:undo":
		sub := *priv
		sub.RawText = "/undo"
		return handleUndo(&sub)

	case action == "cmd:target":
		sub := *priv
		sub.RawText = "/target"
		return handleTargetPicker(&sub)

	case strings.HasPrefix(action, "tgt:"):
		return HandleTargetSelection(priv, action)

	case strings.HasPrefix(action, "dl:"):
		return HandleUDLSelection(c, action)

	case strings.HasPrefix(action, "media:"):
		return HandleMediaSearchSelection(c, action)

	case strings.HasPrefix(action, "ytact:"):
		return HandleMediaActionSelection(c, action)

	default:
		return true, sendMainInteractiveMenu(priv)
	}
}

func handleMenuSelection(c *CommandContext) (bool, error) {
	if !c.IsSenderOwner() {
		return false, nil
	}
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
	priv, _ := preparePrivateContext(c)
	return runDeckEntry(priv, idx)
}

func runDeckCommand(c *CommandContext, usage string) (bool, error) {
	if GlobalRegistry != nil && usage != "" {
		sub := *c
		sub.RawText = usage
		handled, err := GlobalRegistry.Dispatch(&sub)
		if handled {
			return true, err
		}
	}
	return true, c.ReplyText("Use: `" + usage + "`")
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

	body := fmt.Sprintf("_%s_\n%s\n\n*Use:* `%s`", entry.Desc1, entry.Desc2, entry.Usage)
	card := fmt.Sprintf("*%s*\n%s", entry.Title, body)
	btns := []QuickButton{
		{ID: interactiveIDPrefix + "home", Title: "Main Menu"},
	}
	if cat, ok := findCategoryBySection(entry.Section); ok {
		btns = append([]QuickButton{{ID: interactiveIDPrefix + "cat:" + cat.Slug, Title: clipText(cat.Title, 20)}}, btns...)
	}
	return true, c.ReplyQuickButtons(entry.Title, body, "", btns, card)
}
