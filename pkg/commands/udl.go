package commands

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/polymorfa/hypermeow"
	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types"
	"google.golang.org/protobuf/proto"

	"whatsapp-bot/pkg/udl"
)

// -----------------------------------------------------------------------------
// Universal Downloader — imports the ankitseth.in/universal-downloader API
// with automatic local yt-dlp + ffmpeg fallback and tappable WhatsApp quality
// buttons.
//
//   /dl <url>              read the link → title, uploader, tappable quality card
//   /dl <url> <quality>    queue the download and deliver the file
//   /dl platforms          supported platforms
// -----------------------------------------------------------------------------

type pendingUDL struct {
	URL     string
	Title   string
	Info    *udl.Info
	Created time.Time
}

const pendingUDLTTL = 15 * time.Minute

var (
	pendingUDLMu sync.Mutex
	pendingUDLs  = make(map[string]*pendingUDL)

	// Fixes accidental spaces injected around dots/slashes when copying wrapped
	// WhatsApp links (e.g. "https://youtube .com/shorts/abc").
	brokenURLSpaceRE = regexp.MustCompile(`(https?://[^\s]*?)\s+\.(com|in|org|net|io|be|co|tv|me|gg|app|xyz|ly)(/[^\s]*)?`)
)

func udlClient() *udl.Client {
	return udl.New("")
}

func RegisterUDLCommands(r *CommandRegistry) {
	for _, p := range []string{"/dl", "/udl", "/download", "!udl", "/link"} {
		r.RegisterPrefix(p, handleUniversalDownload)
	}
	r.RegisterPrefix("/platforms", handleUDLPlatforms)
	r.RegisterPrefix("!platforms", handleUDLPlatforms)
}

func isUDLQualityToken(t string) bool {
	switch strings.ToLower(t) {
	case "audio", "best", "4k", "2k", "2160", "1440", "1080", "720", "480", "360", "240":
		return true
	}
	return false
}

// extractUDLArgs parses `/dl <url> [quality] [wa|save]` and repairs accidental
// spaces inside copied URLs such as "https://youtube .com/shorts/ID".
func extractUDLArgs(raw string) (link string, quality string) {
	link, quality, _ = extractUDLArgsWithDest(raw)
	return link, quality
}

func extractUDLArgsWithDest(raw string) (link string, quality string, dest string) {
	trimmed := strings.TrimSpace(raw)
	if idx := strings.IndexAny(trimmed, " \t\n"); idx == -1 {
		return "", "", ""
	} else {
		trimmed = strings.TrimSpace(trimmed[idx:])
	}

	// Repair "https://youtube .com/..." before token splitting.
	trimmed = brokenURLSpaceRE.ReplaceAllString(trimmed, "$1.$2$3")
	trimmed = strings.ReplaceAll(trimmed, "https:// ", "https://")
	trimmed = strings.ReplaceAll(trimmed, "http:// ", "http://")

	for _, f := range strings.Fields(trimmed) {
		low := strings.ToLower(f)
		if (strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://")) && link == "" {
			link = f
			continue
		}
		if isUDLQualityToken(low) && quality == "" {
			quality = low
			continue
		}
		switch low {
		case "save", "local", "download", "downloads", "storage":
			if dest == "" {
				dest = "save"
			}
		case "wa", "play", "whatsapp", "send":
			if dest == "" {
				dest = "wa"
			}
		}
	}
	return link, quality, dest
}

func savePendingUDL(link, title string, info *udl.Info) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)

	pendingUDLMu.Lock()
	defer pendingUDLMu.Unlock()
	now := time.Now()
	for k, v := range pendingUDLs {
		if now.Sub(v.Created) > pendingUDLTTL {
			delete(pendingUDLs, k)
		}
	}
	pendingUDLs[token] = &pendingUDL{
		URL:     link,
		Title:   title,
		Info:    info,
		Created: now,
	}
	return token
}

func getPendingUDL(token string) (*pendingUDL, bool) {
	pendingUDLMu.Lock()
	defer pendingUDLMu.Unlock()
	p, ok := pendingUDLs[token]
	if !ok {
		return nil, false
	}
	if time.Since(p.Created) > pendingUDLTTL {
		delete(pendingUDLs, token)
		return nil, false
	}
	return p, true
}

func qualityDisplayLabel(id string) string {
	switch strings.ToLower(id) {
	case "audio":
		return "Audio (MP3)"
	case "best":
		return "Best Quality"
	case "4k", "2160":
		return "4K Video"
	case "2k", "1440":
		return "2K Video"
	case "1080":
		return "1080p HD"
	case "720":
		return "720p HD"
	case "480":
		return "480p SD"
	case "360":
		return "360p"
	case "240":
		return "240p"
	default:
		return strings.ToUpper(id)
	}
}

func buildUDLQualityUI(token string, info *udl.Info) ([]ListSection, []QuickButton) {
	ids := make([]string, 0, 8)
	seen := map[string]bool{}
	add := func(id string) {
		k := strings.ToLower(strings.TrimSpace(id))
		if k == "" || seen[k] || !isUDLQualityToken(k) {
			return
		}
		seen[k] = true
		ids = append(ids, k)
	}

	if info != nil {
		for _, q := range info.Qualities {
			add(q.ID)
		}
	}
	// Guarantee the common presets are always selectable.
	for _, def := range []string{"audio", "720", "1080", "best"} {
		add(def)
	}

	rows := make([]ListRow, 0, len(ids))
	for _, id := range ids {
		desc := "Download & send to WhatsApp"
		if id == "audio" {
			desc = "Extract MP3 audio via ffmpeg"
		}
		rows = append(rows, ListRow{
			ID:          fmt.Sprintf("%sdl:%s:%s", interactiveIDPrefix, token, id),
			Title:       clipText(qualityDisplayLabel(id), 24),
			Description: desc,
		})
	}

	// Quick buttons: Audio (MP3), 720p, Best, plus 1080p if present.
	preferred := []string{"audio", "720", "best", "1080"}
	quick := make([]QuickButton, 0, 4)
	for _, id := range preferred {
		if seen[id] {
			quick = append(quick, QuickButton{
				ID:    fmt.Sprintf("%sdl:%s:%s", interactiveIDPrefix, token, id),
				Title: clipText(qualityDisplayLabel(id), 20),
			})
		}
	}
	return []ListSection{{Title: "Choose Quality", Rows: rows}}, quick
}

const defaultDownloadsDir = "/sdcard/Download"

func buildUDLDestUI(token, quality string) ([]ListSection, []QuickButton) {
	waID := fmt.Sprintf("%sdl:%s:%s:wa", interactiveIDPrefix, token, quality)
	saveID := fmt.Sprintf("%sdl:%s:%s:save", interactiveIDPrefix, token, quality)
	btns := []QuickButton{
		{ID: waID, Title: "Play on WhatsApp"},
		{ID: saveID, Title: "Save to Downloads"},
	}
	sections := []ListSection{{
		Title: "Where to deliver?",
		Rows: []ListRow{
			{ID: waID, Title: "Play on WhatsApp", Description: "Upload & play directly inside this chat"},
			{ID: saveID, Title: "Save to Downloads", Description: "Save to phone Downloads folder (no 64 MB cap)"},
		},
	}}
	return sections, btns
}

func sendUDLDestChoice(c *CommandContext, token, quality, title, link string) error {
	secs, btns := buildUDLDestUI(token, quality)
	header := clipText(title, 60)
	if header == "" || header == "media" {
		header = "Choose Option"
	}
	body := fmt.Sprintf("Selected: *%s*\n\n1. *Play on WhatsApp*\n2. *Save to Downloads* (`/sdcard/Download`)", qualityDisplayLabel(quality))
	fallback := fmt.Sprintf("*%s* (%s)\n\n1. Play on WhatsApp: `/dl %s %s wa`\n2. Save to Downloads: `/dl %s %s save`", header, qualityDisplayLabel(quality), link, quality, link, quality)
	return c.ReplyMixedMenu(header, body, "Universal Downloader", "Options", secs, btns, fallback)
}

// HandleUDLSelection dispatches interactive `dl:<token>:<quality>[:wa|:save]` button taps.
func HandleUDLSelection(c *CommandContext, action string) (bool, error) {
	parts := strings.Split(action, ":")
	if len(parts) < 3 || len(parts) > 4 {
		return true, c.ReplyText("⚠️ Invalid download button. Send `/dl <url>` again.")
	}
	token, quality := parts[1], strings.ToLower(parts[2])
	if !isUDLQualityToken(quality) {
		return true, c.ReplyText("⚠️ Unknown quality `" + quality + "`.")
	}
	pending, ok := getPendingUDL(token)
	if !ok {
		return true, c.ReplyText("⌛ That download card expired. Send `/dl <url>` again.")
	}
	if len(parts) == 3 {
		return true, sendUDLDestChoice(c, token, quality, pending.Title, pending.URL)
	}
	dest := strings.ToLower(parts[3])
	if dest != "wa" && dest != "save" {
		return true, sendUDLDestChoice(c, token, quality, pending.Title, pending.URL)
	}
	startUDLJob(c, pending.URL, quality, pending.Title, pending.Info, dest)
	return true, nil
}

func handleUDLPlatforms(c *CommandContext) (bool, error) {
	list := udl.Catalog()
	var sb strings.Builder
	sb.WriteString("🌐 *Universal Downloader · Platforms (Local Engine)*\n\n")
	for _, p := range list {
		hosts := strings.Join(p.Hosts, ", ")
		if hosts == "" {
			hosts = "any public link"
		}
		sb.WriteString(fmt.Sprintf("• *%s* — %s\n", p.Name, hosts))
	}
	sb.WriteString("\nRuns locally on this device (no sleeping server).\nUse `/dl <url>` to read a link.")
	return true, c.ReplyText(sb.String())
}

func handleUniversalDownload(c *CommandContext) (bool, error) {
	fields := strings.Fields(strings.TrimSpace(c.RawText))
	if len(fields) < 2 {
		return true, c.ReplyText("*Universal Downloader (Local)*\nUsage: `/dl <url> [quality]`\nExamples:\n`/dl <url>` — read link & pick quality buttons\n`/dl <url> audio` — audio only (MP3)\n`/dl <url> 720` — 720p video\n`/dl platforms` — supported sites (15 platforms + Spotify + Telegram)")
	}
	if strings.ToLower(fields[1]) == "platforms" {
		return handleUDLPlatforms(c)
	}

	link, quality, dest := extractUDLArgsWithDest(c.RawText)
	if link == "" {
		return true, c.ReplyText("⚠️ No valid link found. Usage: `/dl <url> [quality] [wa|save]`")
	}

	// Local-first resolver: direct file, Spotify embed, Telegram post, local yt-dlp,
	// Vimeo embed, and OpenGraph page fallback — zero Render cold-start timeouts.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	info, err := udl.ResolveLocal(ctx, link)
	cancel()

	if err != nil {
		if quality != "" {
			if dest == "" {
				token := savePendingUDL(link, "media", nil)
				return true, sendUDLDestChoice(c, token, quality, "Download Ready", link)
			}
			startUDLJob(c, link, quality, "media", nil, dest)
			return true, nil
		}
		if findLocalBinary("yt-dlp", "/data/user/0/ai.antigem/files/usr/bin/yt-dlp") != "" {
			token := savePendingUDL(link, "media", nil)
			secs, btns := buildUDLQualityUI(token, nil)
			body := "Couldn't read metadata (" + clipText(err.Error(), 70) + ") — tap a quality below to try downloading locally anyway."
			return true, c.ReplyMixedMenu("Download Link", body, "Local engine · No sleep", "Qualities", secs, btns, body)
		}
		return true, c.ReplyText("❌ Could not read that link: " + err.Error())
	}

	title := info.Title
	if title == "" {
		title = info.Extractor
	}
	if title == "" {
		title = "media"
	}

	// Read-only: send HDFC-style tappable quality card (buttons + dropdown).
	if quality == "" {
		var body strings.Builder
		meta := []string{}
		if info.Uploader != "" {
			meta = append(meta, "👤 "+info.Uploader)
		}
		if info.Duration > 0 {
			meta = append(meta, "⏱ "+formatUDLDuration(info.Duration))
		}
		if info.Extractor != "" {
			meta = append(meta, "🧩 "+info.Extractor)
		}
		if len(meta) > 0 {
			body.WriteString(strings.Join(meta, " · ") + "\n")
		}
		body.WriteString("Tap a quality below (then pick Play on WhatsApp or Save to Downloads).")

		token := savePendingUDL(link, title, info)
		secs, btns := buildUDLQualityUI(token, info)
		fallback := fmt.Sprintf("🎬 *%s*\n%s\n\n*Audio:* `/dl %s audio`\n*720p:* `/dl %s 720`\n*Best:* `/dl %s best`", title, strings.Join(meta, " · "), link, link, link)
		return true, c.ReplyMixedMenu(clipText(title, 60), body.String(), "Universal Downloader", "Qualities", secs, btns, fallback)
	}

	if dest == "" {
		token := savePendingUDL(link, title, info)
		return true, sendUDLDestChoice(c, token, quality, title, link)
	}
	startUDLJob(c, link, quality, title, info, dest)
	return true, nil
}

func saveToDownloads(fileName string, data []byte) (string, error) {
	if err := os.MkdirAll(defaultDownloadsDir, 0775); err != nil {
		return "", err
	}
	base := filepath.Base(strings.TrimSpace(fileName))
	if base == "" || base == "." || base == "/" {
		base = fmt.Sprintf("prismx-%d.bin", time.Now().Unix())
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem = "prismx"
	}
	dest := filepath.Join(defaultDownloadsDir, base)
	for i := 1; i < 1000; i++ {
		if _, err := os.Stat(dest); os.IsNotExist(err) {
			break
		}
		dest = filepath.Join(defaultDownloadsDir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
	}
	if err := os.WriteFile(dest, data, 0664); err != nil {
		return "", err
	}
	// Best-effort Android media index refresh (non-fatal if unavailable).
	if scan := findLocalBinary("termux-media-scan", ""); scan != "" {
		_ = exec.Command(scan, dest).Start()
	}
	return dest, nil
}

func humanBytes(n int) string {
	const mb = 1024 * 1024
	const kb = 1024
	if n >= mb {
		return fmt.Sprintf("%.2f MB", float64(n)/mb)
	}
	if n >= kb {
		return fmt.Sprintf("%.0f KB", float64(n)/kb)
	}
	return fmt.Sprintf("%d B", n)
}

func displayTitleFromFile(title, fileName string) string {
	if title != "" && title != "media" {
		return title
	}
	stem := strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName))
	stem = strings.Trim(strings.ReplaceAll(stem, "_", " "), " ")
	if stem != "" {
		return stem
	}
	return title
}

func startUDLJob(c *CommandContext, link, quality, title string, info *udl.Info, dest string) {
	if c.Client == nil {
		return
	}
	if dest == "" {
		dest = "wa"
	}
	cli := c.Client
	chat := c.ChatJID
	api := udlClient()

	destLabel := "Play on WhatsApp"
	if dest == "save" {
		destLabel = "Save to Downloads"
	}
	status, _ := cli.SendMessage(context.Background(), chat, &waProto.Message{
		Conversation: proto.String(fmt.Sprintf("⏳ *Queued:* %s\n🎚 %s · %s", title, qualityDisplayLabel(quality), destLabel)),
	})
	statusID := status.ID
	if statusID != "" {
		recordBotSent(chat, statusID)
	}

	go func() {
		edit := func(text string) {
			if statusID == "" {
				return
			}
			m := cli.BuildEdit(chat, statusID, &waProto.Message{Conversation: proto.String(text)})
			_, _ = cli.SendMessage(context.Background(), chat, m)
		}

		deliver := func(fileName string, data []byte) {
			shown := displayTitleFromFile(title, fileName)
			if dest == "save" {
				savedPath, saveErr := saveToDownloads(fileName, data)
				if saveErr != nil {
					edit(fmt.Sprintf("❌ *Save failed:* %s\n%v", shown, saveErr))
					return
				}
				edit(fmt.Sprintf("✅ *Saved to Downloads:* %s\n📁 `%s`\n📦 %s", shown, savedPath, humanBytes(len(data))))
				return
			}
			edit(fmt.Sprintf("📤 *Delivering:* %s", shown))
			if sendErr := sendUDLMedia(cli, chat, fileName, data, shown); sendErr != nil {
				edit(fmt.Sprintf("❌ *Send failed:* %v", sendErr))
				return
			}
			edit(fmt.Sprintf("✅ *Delivered:* %s", shown))
		}

		// Run 100% locally inside PrismX — zero sleeping Render server dependency.
		// 1. Direct media URLs resolved by Telegram / OpenGraph / Vimeo / direct link
		if info != nil && info.DirectURL != "" && !strings.HasPrefix(info.DirectURL, "ytsearch1:") &&
			(info.Source == "direct" || info.Source == "telegram" || info.Source == "page") {
			edit(fmt.Sprintf("⬇️ *Downloading locally:* %s", title))
			maxBytes := int64(64 << 20)
			if dest == "save" {
				maxBytes = int64(250 << 20)
			}
			dlCtx, dlCancel := context.WithTimeout(context.Background(), 3*time.Minute)
			fileName, data, dErr := udl.FetchDirectFile(dlCtx, info.DirectURL, info.Referer, maxBytes)
			dlCancel()
			if dErr == nil && len(data) > 0 {
				deliver(fileName, data)
				return
			}
			// Fall through to local yt-dlp if direct HTTP fetch failed.
		}

		// 2. Local yt-dlp + ffmpeg (handles YouTube, TikTok, IG, X, FB, Reddit, Vimeo,
		//    and Spotify `ytsearch1:` tracks seamlessly on-device).
		target := link
		effectiveQuality := quality
		if info != nil && strings.HasPrefix(info.DirectURL, "ytsearch1:") {
			target = info.DirectURL
			effectiveQuality = "audio"
		}
		edit(fmt.Sprintf("⬇️ *Downloading locally:* %s\n🎚 %s", title, qualityDisplayLabel(effectiveQuality)))
		localCtx, localCancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer localCancel()
		allowLarge := dest == "save"
		fileName, data, localErr := runLocalUDLDownload(localCtx, target, effectiveQuality, allowLarge)
		if localErr == nil {
			deliver(fileName, data)
			return
		}

		// 3. Optional remote fallback ONLY if UDL_REMOTE_URL is explicitly configured.
		if remoteBase := strings.TrimSpace(os.Getenv("UDL_REMOTE_URL")); remoteBase != "" {
			edit(fmt.Sprintf("⚙️ *Trying remote mirror:* %s", title))
			api = udl.New(remoteBase)
			job, err := api.StartDownload(context.Background(), udl.DownloadRequest{
				URL:     link,
				Quality: quality,
				Title:   title,
				Single:  true,
				Webpage: link,
			})
			if err == nil {
				waitCtx, waitCancel := context.WithTimeout(context.Background(), 4*time.Minute)
				final, wErr := api.Wait(waitCtx, job.ID, 2*time.Second)
				waitCancel()
				if wErr == nil && final != nil && final.FileName != "" {
					fileCtx, fileCancel := context.WithTimeout(context.Background(), 3*time.Minute)
					rData, _, fErr := api.FetchFile(fileCtx, final.FileName)
					fileCancel()
					if fErr == nil && len(rData) > 0 {
						deliver(final.FileName, rData)
						return
					}
				}
			}
		}

		edit(fmt.Sprintf("❌ *Download failed:* %s\n%s", title, clipText(localErr.Error(), 180)))
	}()
}

func findLocalBinary(name, termuxFallback string) string {
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	if termuxFallback != "" {
		if st, err := os.Stat(termuxFallback); err == nil && !st.IsDir() {
			return termuxFallback
		}
	}
	return ""
}

func localFormatSelector(quality string) string {
	switch strings.ToLower(quality) {
	case "audio":
		return "ba[ext=m4a]/ba/b"
	case "4k", "2160":
		return "bv*[vcodec^=avc1][height<=2160]+ba[acodec^=mp4a]/bv*[height<=2160]+ba/b[height<=2160]/b"
	case "2k", "1440":
		return "bv*[vcodec^=avc1][height<=1440]+ba[acodec^=mp4a]/bv*[height<=1440]+ba/b[height<=1440]/b"
	case "1080":
		return "bv*[vcodec^=avc1][height<=1080]+ba[acodec^=mp4a]/bv*[height<=1080]+ba/b[height<=1080]/b"
	case "720":
		return "bv*[vcodec^=avc1][height<=720]+ba[acodec^=mp4a]/b[ext=mp4][height<=720]/bv*[height<=720]+ba/b[height<=720]/b"
	case "480":
		return "bv*[vcodec^=avc1][height<=480]+ba[acodec^=mp4a]/b[ext=mp4][height<=480]/bv*[height<=480]+ba/b[height<=480]/b"
	case "360":
		return "bv*[vcodec^=avc1][height<=360]+ba[acodec^=mp4a]/b[ext=mp4][height<=360]/bv*[height<=360]+ba/b[height<=360]/b"
	case "240":
		return "bv*[vcodec^=avc1][height<=240]+ba[acodec^=mp4a]/b[ext=mp4][height<=240]/bv*[height<=240]+ba/b[height<=240]/b"
	default:
		return "bv*[vcodec^=avc1]+ba[acodec^=mp4a]/b[ext=mp4]/bv*+ba/b"
	}
}

// runLocalUDLDownload downloads and postprocesses media locally with yt-dlp + ffmpeg.
func runLocalUDLDownload(ctx context.Context, link, quality string, allowLarge bool) (string, []byte, error) {
	ytdlp := findLocalBinary("yt-dlp", "/data/user/0/ai.antigem/files/usr/bin/yt-dlp")
	if ytdlp == "" {
		return "", nil, fmt.Errorf("yt-dlp not installed on device")
	}
	ffmpeg := findLocalBinary("ffmpeg", "/data/user/0/ai.antigem/files/usr/bin/ffmpeg")

	tmpDir, err := os.MkdirTemp("", "prismx-udl-*")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(tmpDir)

	args := []string{
		"--no-playlist",
		"--no-warnings",
		"--restrict-filenames",
		"-P", tmpDir,
		"-o", "%(title).60s.%(ext)s",
		"-f", localFormatSelector(quality),
	}
	if node := findLocalBinary("node", "/data/user/0/ai.antigem/files/usr/bin/node"); node != "" {
		args = append(args, "--js-runtimes", "node")
	}
	if _, err := os.Stat("cookies.txt"); err == nil {
		args = append(args, "--cookies", "cookies.txt")
	}
	if strings.EqualFold(quality, "audio") {
		if ffmpeg == "" {
			return "", nil, fmt.Errorf("ffmpeg not installed on device")
		}
		args = append(args, "-x", "--audio-format", "mp3", "--audio-quality", "0", "--ffmpeg-location", ffmpeg)
	} else {
		args = append(args, "--merge-output-format", "mp4")
		if ffmpeg != "" {
			args = append(args, "--ffmpeg-location", ffmpeg)
		}
	}
	args = append(args, link)

	cmd := exec.CommandContext(ctx, ytdlp, args...)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 220 {
			msg = msg[len(msg)-220:]
		}
		if msg == "" {
			msg = runErr.Error()
		}
		return "", nil, fmt.Errorf("%s", msg)
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return "", nil, err
	}
	var bestName string
	var bestSize int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasSuffix(n, ".part") || strings.HasSuffix(n, ".ytdl") {
			continue
		}
		if info, sErr := e.Info(); sErr == nil && info.Size() > bestSize {
			bestSize = info.Size()
			bestName = n
		}
	}
	if bestName == "" {
		return "", nil, fmt.Errorf("no output file produced")
	}
	const maxMedia = 64 << 20
	if !allowLarge && bestSize > maxMedia {
		return "", nil, fmt.Errorf("file too large for WhatsApp (%.1f MB > 64 MB) — pick Save to Downloads instead", float64(bestSize)/(1024*1024))
	}
	const maxLocal = 250 << 20
	if allowLarge && bestSize > maxLocal {
		return "", nil, fmt.Errorf("file exceeds 250 MB local safety cap (%.1f MB)", float64(bestSize)/(1024*1024))
	}
	data, err := os.ReadFile(filepath.Join(tmpDir, bestName))
	if err != nil {
		return "", nil, err
	}
	return bestName, data, nil
}

func formatUDLDuration(secs float64) string {
	s := int(secs)
	if s <= 0 {
		return "0:00"
	}
	h := s / 3600
	m := (s % 3600) / 60
	sec := s % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}

func audioMimeForExt(ext string) string {
	switch ext {
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".ogg", ".opus":
		return "audio/ogg; codecs=opus"
	case ".wav":
		return "audio/wav"
	case ".aac":
		return "audio/aac"
	}
	return "audio/mpeg"
}

// sendUDLMedia uploads bytes to WhatsApp and sends them with the right type.
func sendUDLMedia(cli *whatsmeow.Client, chat types.JID, fileName string, data []byte, title string) error {
	ext := strings.ToLower(filepath.Ext(fileName))
	size := uint64(len(data))
	const maxMedia = 64 << 20
	caption := title

	switch {
	case (ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp") && len(data) <= maxMedia:
		up, err := cli.Upload(context.Background(), data, whatsmeow.MediaImage)
		if err != nil {
			return err
		}
		mime := "image/jpeg"
		switch ext {
		case ".png":
			mime = "image/png"
		case ".webp":
			mime = "image/webp"
		}
		msg := &waProto.Message{ImageMessage: &waProto.ImageMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String(mime),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(size),
			Caption:       proto.String(caption),
		}}
		_, err = cli.SendMessage(context.Background(), chat, msg)
		return err

	case (ext == ".mp4" || ext == ".mov" || ext == ".webm" || ext == ".mkv") && len(data) <= maxMedia:
		tmpVid := filepath.Join(os.TempDir(), fmt.Sprintf("udl_vid_%d%s", time.Now().UnixNano(), ext))
		var thumb []byte
		var dur uint32
		if os.WriteFile(tmpVid, data, 0600) == nil {
			defer os.Remove(tmpVid)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			thumb, _ = extractVideoThumbnail(ctx, tmpVid)
			dur = getVideoDurationSeconds(ctx, tmpVid)
			cancel()
		}
		up, err := cli.Upload(context.Background(), data, whatsmeow.MediaVideo)
		if err != nil {
			return err
		}
		vm := &waProto.VideoMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String("video/mp4"),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(size),
			Caption:       proto.String(caption),
		}
		if len(thumb) > 0 {
			vm.JPEGThumbnail = thumb
		}
		if dur > 0 {
			vm.Seconds = proto.Uint32(dur)
		}
		msg := &waProto.Message{VideoMessage: vm}
		_, err = cli.SendMessage(context.Background(), chat, msg)
		return err

	case (ext == ".mp3" || ext == ".m4a" || ext == ".ogg" || ext == ".opus" || ext == ".wav" || ext == ".aac") && len(data) <= maxMedia:
		up, err := cli.Upload(context.Background(), data, whatsmeow.MediaAudio)
		if err != nil {
			return err
		}
		msg := &waProto.Message{AudioMessage: &waProto.AudioMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String(audioMimeForExt(ext)),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(size),
		}}
		_, err = cli.SendMessage(context.Background(), chat, msg)
		return err

	default:
		up, err := cli.Upload(context.Background(), data, whatsmeow.MediaDocument)
		if err != nil {
			return err
		}
		docName := fileName
		if docName == "" {
			docName = "download.bin"
		}
		msg := &waProto.Message{DocumentMessage: &waProto.DocumentMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String("application/octet-stream"),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(size),
			FileName:      proto.String(docName),
			Title:         proto.String(title),
			Caption:       proto.String(caption),
		}}
		_, err = cli.SendMessage(context.Background(), chat, msg)
		return err
	}
}
