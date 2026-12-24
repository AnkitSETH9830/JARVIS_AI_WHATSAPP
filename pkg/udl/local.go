package udl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	localBrowserUA = "Mozilla/5.0 (Linux; Android 13; SM-S936B) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36"
	termuxYtDlp    = "/data/user/0/ai.antigem/files/usr/bin/yt-dlp"
	termuxFFmpeg   = "/data/user/0/ai.antigem/files/usr/bin/ffmpeg"
)

// Catalog returns the full 15-platform list imported from Downloader_Vault
// (server/catalog.js), served locally with zero network dependency.
func Catalog() []Platform {
	return []Platform{
		{Slug: "tiktok", Name: "TikTok", Hosts: []string{"tiktok.com", "vm.tiktok.com", "vt.tiktok.com"}},
		{Slug: "instagram", Name: "Instagram", Hosts: []string{"instagram.com", "instagr.am", "ig.me"}},
		{Slug: "x", Name: "Twitter / X", Hosts: []string{"x.com", "twitter.com", "t.co"}},
		{Slug: "facebook", Name: "Facebook", Hosts: []string{"facebook.com", "fb.com", "fb.watch", "fb.me"}},
		{Slug: "youtube", Name: "YouTube", Hosts: []string{"youtube.com", "youtu.be", "youtube-nocookie.com"}, Search: true},
		{Slug: "reddit", Name: "Reddit", Hosts: []string{"reddit.com", "redd.it"}},
		{Slug: "pinterest", Name: "Pinterest", Hosts: []string{"pinterest.com", "pin.it", "pinterest.co.uk", "pinterest.de", "pinterest.fr"}},
		{Slug: "threads", Name: "Threads", Hosts: []string{"threads.net", "threads.com"}},
		{Slug: "snapchat", Name: "Snapchat", Hosts: []string{"snapchat.com", "snap.com"}},
		{Slug: "twitch", Name: "Twitch", Hosts: []string{"twitch.tv", "clips.twitch.tv"}},
		{Slug: "vimeo", Name: "Vimeo", Hosts: []string{"vimeo.com", "player.vimeo.com"}},
		{Slug: "dailymotion", Name: "Dailymotion", Hosts: []string{"dailymotion.com", "dai.ly"}},
		{Slug: "telegram", Name: "Telegram", Hosts: []string{"t.me", "telegram.me", "telegram.dog"}},
		{Slug: "spotify", Name: "Spotify", Hosts: []string{"open.spotify.com", "spotify.com", "spotify.link"}, Search: true},
		{Slug: "any", Name: "Any public page", Hosts: []string{}},
	}
}

// FindLocalBinary checks PATH first, then the known Termux binary path.
func FindLocalBinary(name, fallback string) string {
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	if fallback != "" {
		if st, err := os.Stat(fallback); err == nil && !st.IsDir() {
			return fallback
		}
	}
	return ""
}

// -----------------------------------------------------------------------------
// SSRF Guard
// -----------------------------------------------------------------------------

var privateHostRE = regexp.MustCompile(`(?i)^(localhost|.*\.localhost|.*\.local|.*\.internal|metadata\.google\.internal|metadata\.goog|instance-data)$`)

func isPrivateIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 0 || v4[0] == 10 || v4[0] == 127 {
			return true
		}
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
		if v4[0] == 169 && v4[1] == 254 {
			return true
		}
		if v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31 {
			return true
		}
		if v4[0] == 192 && v4[1] == 168 {
			return true
		}
		if v4[0] == 192 && v4[1] == 0 && (v4[2] == 0 || v4[2] == 2) {
			return true
		}
		if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19 || (v4[1] == 51 && v4[2] == 100)) {
			return true
		}
		if v4[0] == 203 && v4[1] == 0 && v4[2] == 113 {
			return true
		}
		if v4[0] >= 224 {
			return true
		}
		return false
	}
	// IPv6
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	if len(ip) == net.IPv6len && (ip[0]&0xfe) == 0xfc { // fc00::/7 ULA
		return true
	}
	return false
}

// ValidatePublicURL rejects non-http(s) URLs, private hostnames, and private IPs.
func ValidatePublicURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("only http(s) links are supported")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return fmt.Errorf("URL has no host")
	}
	if privateHostRE.MatchString(host) {
		return fmt.Errorf("links to local or internal hosts are not allowed")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateIP(ip) {
			return fmt.Errorf("links to private or local addresses are not allowed")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("could not resolve %s", host)
	}
	for _, a := range addrs {
		if isPrivateIP(a.IP) {
			return fmt.Errorf("%s resolves to a private or local address", host)
		}
	}
	return nil
}

func doCheckedGET(ctx context.Context, rawURL, referer string, maxBytes int64) (*http.Response, error) {
	client := &http.Client{
		Timeout: 25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return ValidatePublicURL(req.URL.String())
		},
	}
	if err := ValidatePublicURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", localBrowserUA)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	return client.Do(req)
}

func fetchCheckedText(ctx context.Context, rawURL, referer string, limit int64) (string, string, error) {
	resp, err := doCheckedGET(ctx, rawURL, referer, limit)
	if err != nil {
		return "", rawURL, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", resp.Request.URL.String(), fmt.Errorf("that page answered HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return "", resp.Request.URL.String(), err
	}
	return string(data), resp.Request.URL.String(), nil
}

// FetchDirectFile downloads a direct media URL (Telegram, OpenGraph, direct MP4/MP3/JPG)
// with SSRF validation, browser UA, referer, and size safety limit.
func FetchDirectFile(ctx context.Context, rawURL, referer string, maxBytes int64) (string, []byte, error) {
	resp, err := doCheckedGET(ctx, rawURL, referer, maxBytes)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", nil, fmt.Errorf("media host answered HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes && maxBytes > 0 {
		return "", nil, fmt.Errorf("file too large (%.1f MB)", float64(resp.ContentLength)/(1024*1024))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", nil, err
	}
	if int64(len(data)) > maxBytes {
		return "", nil, fmt.Errorf("file exceeds %.0f MB limit", float64(maxBytes)/(1024*1024))
	}
	if len(data) == 0 {
		return "", nil, errors.New("empty response from media host")
	}

	name := path.Base(resp.Request.URL.Path)
	if name == "" || name == "." || name == "/" || !strings.Contains(name, ".") {
		ext := extFromContentType(resp.Header.Get("Content-Type"))
		name = "media" + ext
	}
	return sanitizeFileName(name), data, nil
}

func extFromContentType(ct string) string {
	ct = strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	switch ct {
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "audio/mpeg":
		return ".mp3"
	case "audio/mp4", "audio/x-m4a":
		return ".m4a"
	case "audio/ogg":
		return ".ogg"
	case "audio/opus":
		return ".opus"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".bin"
	}
}

var unsafeNameRE = regexp.MustCompile(`[^\w.\- ()[\]]+`)

func sanitizeFileName(name string) string {
	b := path.Base(strings.TrimSpace(name))
	b = unsafeNameRE.ReplaceAllString(b, "_")
	if b == "" || b == "." || b == "/" {
		return "media.bin"
	}
	return b
}

// -----------------------------------------------------------------------------
// Platform Detectors & Resolvers (ported from Downloader_Vault)
// -----------------------------------------------------------------------------

var (
	directMediaRE  = regexp.MustCompile(`(?i)\.(mp4|m4v|mkv|webm|mov|mp3|m4a|aac|opus|ogg|oga|flac|wav|jpg|jpeg|png)(\?|#|$)`)
	telegramPrivRE = regexp.MustCompile(`(?i)^https?://(?:www\.)?(?:t\.me|telegram\.me|telegram\.dog)/c/\d+(?:/\d+)?`)
	telegramRE     = regexp.MustCompile(`(?i)^https?://(?:www\.)?(?:t\.me|telegram\.me|telegram\.dog)/(?:s/)?([A-Za-z0-9_]{3,64})/(\d+)`)
	spotifyRE      = regexp.MustCompile(`(?i)^https?://(?:www\.|open\.)?spotify\.com/(?:intl-[a-z-]+/)?(track|album|playlist|artist|episode|show)/([A-Za-z0-9]{22})`)
	spotifyShortRE = regexp.MustCompile(`(?i)^https?://(?:www\.)?spotify\.link/[A-Za-z0-9_-]+`)
	vimeoRE        = regexp.MustCompile(`(?i)vimeo\.com/(?:channels/[^/]+/|video/)?(\d+)(?:/([a-zA-Z0-9]+))?`)
	vimeoHashRE    = regexp.MustCompile(`[?&]h=([a-zA-Z0-9]+)`)
	htmlTagRE      = regexp.MustCompile(`<[^>]*>`)
	wsRE           = regexp.MustCompile(`\s+`)

	tgVideoRE   = regexp.MustCompile(`(?i)<video[^>]+src=["']([^"']+)["']`)
	tgDocRE     = regexp.MustCompile(`(?is)tgme_widget_message_document_wrap.{0,1000}?href=["']([^"']*telesco\.pe/file/[^"']+)["']`)
	tgPhotoRE   = regexp.MustCompile(`(?i)tgme_widget_message_photo_wrap[^>]*background-image:url\(['"]?([^'")]+)['"]?\)`)
	tgThumbRE   = regexp.MustCompile(`(?i)tgme_widget_message_video_thumb[^>]*background-image:url\(['"]?([^'")]+)['"]?\)`)
	tgTextRE    = regexp.MustCompile(`(?is)tgme_widget_message_text[^>]*>([\s\S]*?)</div>`)
	tgAuthorRE  = regexp.MustCompile(`(?is)tgme_widget_message_owner_name[^>]*>([\s\S]*?)</a>`)
	tgDurRE     = regexp.MustCompile(`(?i)message_video_duration[^>]*>([\d:]+)<`)
	tgNotSuppRE = regexp.MustCompile(`(?is)message_media_not_supported_label[^>]*>([\s\S]*?)</div>`)

	nextDataRE  = regexp.MustCompile(`(?is)<script id="__NEXT_DATA__" type="application/json">([\s\S]*?)</script>`)
	videoSrcRE  = regexp.MustCompile(`(?i)<video[^>]+src=["']([^"']+)["']`)
	sourceSrcRE = regexp.MustCompile(`(?i)<source[^>]+src=["']([^"']+\.(?:mp4|webm|m4a|mp3)[^"']*)["']`)
	contentURL  = regexp.MustCompile(`(?i)"contentUrl"\s*:\s*"([^"]+)"`)
)

func IsDirectMedia(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return directMediaRE.MatchString(u.Path + "?" + u.RawQuery)
}

func IsTelegram(raw string) bool {
	return telegramRE.MatchString(raw) || telegramPrivRE.MatchString(raw)
}

func IsSpotify(raw string) bool {
	return spotifyRE.MatchString(raw) || spotifyShortRE.MatchString(raw)
}

func isKnownVideoHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	known := []string{
		"youtube.com", "youtu.be", "youtube-nocookie.com",
		"tiktok.com", "instagram.com", "instagr.am", "ig.me",
		"facebook.com", "fb.com", "fb.watch", "fb.me",
		"x.com", "twitter.com", "t.co", "twitch.tv",
		"dailymotion.com", "dai.ly", "reddit.com", "redd.it",
		"vimeo.com", "threads.net", "threads.com",
	}
	for _, k := range known {
		if host == k || strings.HasSuffix(host, "."+k) {
			return true
		}
	}
	return false
}

func stripTags(s string) string {
	return strings.TrimSpace(wsRE.ReplaceAllString(html.UnescapeString(htmlTagRE.ReplaceAllString(s, " ")), " "))
}

func clampStr(s string, max int) string {
	s = strings.TrimSpace(s)
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return strings.TrimSpace(string(rs[:max-1])) + "…"
}

func firstSubmatch(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) >= 2 {
		return m[1]
	}
	return ""
}

func metaContent(pageHTML, prop string) string {
	esc := regexp.QuoteMeta(prop)
	p1 := regexp.MustCompile(`(?i)<meta[^>]+(?:property|name)=["']` + esc + `["'][^>]*content=["']([^"']+)["']`)
	if v := firstSubmatch(p1, pageHTML); v != "" {
		return html.UnescapeString(v)
	}
	p2 := regexp.MustCompile(`(?i)<meta[^>]+content=["']([^"']+)["'][^>]*(?:property|name)=["']` + esc + `["']`)
	if v := firstSubmatch(p2, pageHTML); v != "" {
		return html.UnescapeString(v)
	}
	return ""
}

func absolutizeURL(cand, base string) string {
	if cand == "" {
		return ""
	}
	cand = html.UnescapeString(cand)
	if strings.HasPrefix(cand, "//") {
		cand = "https:" + cand
	}
	bu, err := url.Parse(base)
	if err != nil {
		return ""
	}
	cu, err := url.Parse(cand)
	if err != nil {
		return ""
	}
	abs := bu.ResolveReference(cu).String()
	if strings.HasPrefix(strings.ToLower(abs), "http://") || strings.HasPrefix(strings.ToLower(abs), "https://") {
		return abs
	}
	return ""
}

func parseTelegramHTML(pageHTML string) (direct, kind, thumb, title, uploader string, duration float64) {
	if v := firstSubmatch(tgVideoRE, pageHTML); v != "" {
		direct = html.UnescapeString(v)
		kind = "video"
	}
	if direct == "" {
		if d := firstSubmatch(tgDocRE, pageHTML); d != "" {
			direct = html.UnescapeString(d)
			kind = "document"
		}
	}
	if direct == "" {
		if p := firstSubmatch(tgPhotoRE, pageHTML); p != "" {
			direct = html.UnescapeString(p)
			if strings.HasPrefix(direct, "//") {
				direct = "https:" + direct
			}
			kind = "photo"
		}
	}
	if th := firstSubmatch(tgThumbRE, pageHTML); th != "" {
		thumb = html.UnescapeString(th)
		if strings.HasPrefix(thumb, "//") {
			thumb = "https:" + thumb
		}
	}
	title = clampStr(stripTags(firstSubmatch(tgTextRE, pageHTML)), 110)
	uploader = stripTags(firstSubmatch(tgAuthorRE, pageHTML))
	if durStr := firstSubmatch(tgDurRE, pageHTML); durStr != "" {
		var secs float64
		for _, part := range strings.Split(durStr, ":") {
			n, _ := strconv.Atoi(part)
			secs = secs*60 + float64(n)
		}
		duration = secs
	}
	return
}

// ResolveTelegram extracts direct media URLs from public t.me/<channel>/<post> pages.
func ResolveTelegram(ctx context.Context, rawURL string) (*Info, error) {
	if telegramPrivRE.MatchString(rawURL) {
		return nil, errors.New("links starting with t.me/c/ are private — copy the public t.me/<channel>/<number> link")
	}
	m := telegramRE.FindStringSubmatch(rawURL)
	if len(m) < 3 {
		return nil, errors.New("that is not a valid Telegram post link")
	}
	channel, post := m[1], m[2]
	embedHTML, _, _ := fetchCheckedText(ctx, fmt.Sprintf("https://t.me/%s/%s?embed=1&mode=tme&single=1", channel, post), "", 2<<20)
	direct, kind, thumb, title, uploader, dur := parseTelegramHTML(embedHTML)

	if direct == "" {
		if postNum, err := strconv.Atoi(post); err == nil {
			feedHTML, _, _ := fetchCheckedText(ctx, fmt.Sprintf("https://t.me/s/%s?before=%d", channel, postNum+1), "", 3<<20)
			marker := fmt.Sprintf(`data-post="%s/%s"`, channel, post)
			if at := strings.Index(feedHTML, marker); at >= 0 {
				slice := feedHTML[at:]
				if len(slice) > 40000 {
					slice = slice[:40000]
				}
				direct, kind, thumb, _, _, _ = parseTelegramHTML(slice)
			}
		}
	}
	if direct == "" {
		lbl := strings.ToLower(stripTags(firstSubmatch(tgNotSuppRE, embedHTML)))
		switch {
		case strings.Contains(lbl, "too big"):
			return nil, errors.New("Telegram refuses to serve this file to the web (media is too big)")
		case strings.Contains(lbl, "not supported"):
			return nil, errors.New("Telegram does not publish a web download link for this media")
		case strings.Contains(strings.ToLower(embedHTML), "channel is private"):
			return nil, errors.New("that Telegram channel is private")
		default:
			return nil, errors.New("no downloadable media found in that public Telegram post")
		}
	}
	if title == "" {
		title = "Telegram " + kind
	}
	return &Info{
		Success:   true,
		Title:     title,
		Uploader:  uploader,
		Duration:  dur,
		Thumbnail: thumb,
		Webpage:   rawURL,
		Extractor: "telegram",
		Single:    true,
		Source:    "telegram",
		DirectURL: direct,
		Qualities: []Quality{{ID: "best", Label: "Original"}, {ID: "audio", Label: "Audio (MP3)"}},
	}, nil
}

func parseSpotifyEmbedHTML(pageHTML string) (title, uploader, cover string, dur float64, ok bool) {
	raw := firstSubmatch(nextDataRE, pageHTML)
	if raw == "" {
		return "", "", "", 0, false
	}
	var parsed struct {
		Props struct {
			PageProps struct {
				State struct {
					Data struct {
						Entity struct {
							Name     string  `json:"name"`
							Title    string  `json:"title"`
							Duration float64 `json:"duration"`
							Artists  []struct {
								Name string `json:"name"`
							} `json:"artists"`
							TrackList []struct {
								Title    string  `json:"title"`
								Name     string  `json:"name"`
								Subtitle string  `json:"subtitle"`
								Duration float64 `json:"duration"`
							} `json:"trackList"`
							VisualIdentity struct {
								Image []struct {
									URL string `json:"url"`
								} `json:"image"`
							} `json:"visualIdentity"`
							CoverArt struct {
								Sources []struct {
									URL string `json:"url"`
								} `json:"sources"`
							} `json:"coverArt"`
						} `json:"entity"`
					} `json:"data"`
				} `json:"state"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return "", "", "", 0, false
	}
	ent := parsed.Props.PageProps.State.Data.Entity
	var artists []string
	for _, a := range ent.Artists {
		if strings.TrimSpace(a.Name) != "" {
			artists = append(artists, strings.TrimSpace(a.Name))
		}
	}
	owner := strings.Join(artists, ", ")
	t := strings.TrimSpace(ent.Name)
	if t == "" {
		t = strings.TrimSpace(ent.Title)
	}
	d := ent.Duration / 1000.0
	if len(ent.TrackList) > 0 {
		first := ent.TrackList[0]
		if t == "" {
			t = strings.TrimSpace(first.Title)
			if t == "" {
				t = strings.TrimSpace(first.Name)
			}
		}
		if owner == "" {
			owner = strings.TrimSpace(first.Subtitle)
		}
		if d == 0 {
			d = first.Duration / 1000.0
		}
	}
	if t == "" {
		return "", "", "", 0, false
	}
	if n := len(ent.VisualIdentity.Image); n > 0 {
		cover = ent.VisualIdentity.Image[n-1].URL
	} else if n := len(ent.CoverArt.Sources); n > 0 {
		cover = ent.CoverArt.Sources[n-1].URL
	}
	return clampStr(t, 120), clampStr(owner, 80), cover, d, true
}

// ResolveSpotify reads Spotify's public embed page and returns a ytsearch1: query
// so PrismX downloads the matching audio locally with yt-dlp.
func ResolveSpotify(ctx context.Context, rawURL string) (*Info, error) {
	target := rawURL
	if spotifyShortRE.MatchString(target) {
		if _, finalURL, err := fetchCheckedText(ctx, target, "", 1<<20); err == nil && finalURL != "" {
			target = finalURL
		}
	}
	m := spotifyRE.FindStringSubmatch(target)
	if len(m) < 3 {
		return nil, errors.New("that is not a valid Spotify link")
	}
	kind, id := strings.ToLower(m[1]), m[2]
	embedHTML, _, err := fetchCheckedText(ctx, fmt.Sprintf("https://open.spotify.com/embed/%s/%s", kind, id), "", 2<<20)
	if err != nil {
		return nil, err
	}
	title, uploader, cover, dur, ok := parseSpotifyEmbedHTML(embedHTML)
	if !ok {
		return nil, errors.New("Spotify did not return track details for that link")
	}
	searchQ := strings.TrimSpace(title + " " + uploader + " audio")
	return &Info{
		Success:   true,
		Title:     title,
		Uploader:  uploader,
		Duration:  dur,
		Thumbnail: cover,
		Webpage:   rawURL,
		Extractor: "spotify",
		Single:    true,
		Spotify:   true,
		Source:    "spotify",
		DirectURL: "ytsearch1:" + searchQ,
		Qualities: []Quality{{ID: "audio", Label: "Audio (MP3)"}},
	}, nil
}

func parseVimeoPlayerConfig(pageHTML string) (map[string]interface{}, bool) {
	idx := strings.Index(pageHTML, "window.playerConfig")
	if idx < 0 {
		return nil, false
	}
	start := strings.IndexByte(pageHTML[idx:], '{')
	if start < 0 {
		return nil, false
	}
	s := pageHTML[idx+start:]
	depth := 0
	inStr := false
	esc := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inStr {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				var out map[string]interface{}
				if err := json.Unmarshal([]byte(s[:i+1]), &out); err != nil {
					return nil, false
				}
				return out, true
			}
		}
	}
	return nil, false
}

// ResolveVimeo reads Vimeo's public embed player config and flags DRM honestly.
func ResolveVimeo(ctx context.Context, rawURL string) (*Info, error) {
	m := vimeoRE.FindStringSubmatch(rawURL)
	if len(m) < 2 {
		return nil, nil
	}
	id := m[1]
	hash := ""
	if hm := vimeoHashRE.FindStringSubmatch(rawURL); len(hm) >= 2 {
		hash = hm[1]
	} else if len(m) >= 3 {
		hash = m[2]
	}
	embed := fmt.Sprintf("https://player.vimeo.com/video/%s", id)
	if hash != "" {
		embed += "?h=" + hash
	}
	var cfg map[string]interface{}
	if body, _, err := fetchCheckedText(ctx, embed, "https://vimeo.com/"+id, 2<<20); err == nil {
		cfg, _ = parseVimeoPlayerConfig(body)
	}
	if cfg == nil {
		if body, _, err := fetchCheckedText(ctx, fmt.Sprintf("https://player.vimeo.com/video/%s/config", id), embed, 1<<20); err == nil {
			_ = json.Unmarshal([]byte(body), &cfg)
		}
	}
	if cfg == nil {
		return nil, errors.New("Vimeo did not return a player config — video may be private")
	}
	req, _ := cfg["request"].(map[string]interface{})
	if req == nil {
		return nil, errors.New("Vimeo player exposes no stream info")
	}
	if _, hasDRM := req["drm"]; hasDRM && req["drm"] != nil {
		return nil, errors.New("Vimeo serves this video with DRM — cannot be downloaded")
	}
	direct := ""
	if files, ok := req["files"].(map[string]interface{}); ok {
		if prog, ok := files["progressive"].([]interface{}); ok && len(prog) > 0 {
			if last, ok := prog[len(prog)-1].(map[string]interface{}); ok {
				if u, ok := last["url"].(string); ok {
					direct = u
				}
			}
		}
		if direct == "" {
			if hls, ok := files["hls"].(map[string]interface{}); ok {
				if cdns, ok := hls["cdns"].(map[string]interface{}); ok {
					for _, v := range cdns {
						if cm, ok := v.(map[string]interface{}); ok {
							if u, ok := cm["url"].(string); ok && u != "" {
								direct = u
								break
							}
						}
					}
				}
			}
		}
	}
	if direct == "" {
		return nil, errors.New("Vimeo keeps this video private or password-protected")
	}
	if strings.Contains(strings.ToLower(direct), "/drm/") {
		return nil, errors.New("Vimeo serves this video with DRM — cannot be downloaded")
	}
	title, uploader, thumb := "", "", ""
	var dur float64
	if vid, ok := cfg["video"].(map[string]interface{}); ok {
		if t, ok := vid["title"].(string); ok {
			title = clampStr(t, 120)
		}
		if d, ok := vid["duration"].(float64); ok {
			dur = d
		}
		if th, ok := vid["thumbnail_url"].(string); ok {
			thumb = th
		}
		if ow, ok := vid["owner"].(map[string]interface{}); ok {
			if n, ok := ow["name"].(string); ok {
				uploader = clampStr(n, 80)
			}
		}
	}
	return &Info{
		Success:   true,
		Title:     title,
		Uploader:  uploader,
		Duration:  dur,
		Thumbnail: thumb,
		Webpage:   rawURL,
		Extractor: "vimeo",
		Single:    true,
		Source:    "vimeo",
		DirectURL: direct,
		Referer:   "https://player.vimeo.com/",
		Qualities: []Quality{{ID: "best", Label: "Best available"}, {ID: "720", Label: "720p HD"}, {ID: "audio", Label: "Audio (MP3)"}},
	}, nil
}

func parseOpenGraphMedia(pageHTML, baseURL string) *Info {
	cands := []string{
		metaContent(pageHTML, "og:video:secure_url"),
		metaContent(pageHTML, "og:video"),
		metaContent(pageHTML, "og:video:url"),
		metaContent(pageHTML, "twitter:player:stream"),
		firstSubmatch(videoSrcRE, pageHTML),
		firstSubmatch(sourceSrcRE, pageHTML),
		firstSubmatch(contentURL, pageHTML),
	}
	title := clampStr(metaContent(pageHTML, "og:title"), 120)
	if title == "" {
		title = clampStr(metaContent(pageHTML, "twitter:title"), 120)
	}
	uploader := clampStr(metaContent(pageHTML, "og:site_name"), 80)
	thumb := metaContent(pageHTML, "og:image")
	if thumb == "" {
		thumb = metaContent(pageHTML, "twitter:image")
	}

	for _, c := range cands {
		abs := absolutizeURL(c, baseURL)
		if abs != "" && directMediaRE.MatchString(abs) {
			return &Info{
				Success:   true,
				Title:     title,
				Uploader:  uploader,
				Thumbnail: thumb,
				Webpage:   baseURL,
				Extractor: "page",
				Single:    true,
				Source:    "page",
				DirectURL: abs,
				Qualities: []Quality{{ID: "best", Label: "Original"}, {ID: "audio", Label: "Audio (MP3)"}},
			}
		}
	}
	if isKnownVideoHost(baseURL) {
		return nil
	}
	if img := absolutizeURL(thumb, baseURL); img != "" {
		return &Info{
			Success:   true,
			Title:     title,
			Uploader:  uploader,
			Thumbnail: img,
			Webpage:   baseURL,
			Extractor: "page",
			Single:    true,
			Source:    "page",
			DirectURL: img,
			Qualities: []Quality{{ID: "best", Label: "Original image"}},
		}
	}
	return nil
}

// ResolvePage scrapes OpenGraph / <video> metadata from public pages.
func ResolvePage(ctx context.Context, rawURL string) (*Info, error) {
	body, finalURL, err := fetchCheckedText(ctx, rawURL, "", 1500000)
	if err != nil {
		return nil, err
	}
	info := parseOpenGraphMedia(body, finalURL)
	if info == nil {
		return nil, errors.New("no downloadable media found on that page")
	}
	return info, nil
}

// LocalYtDlpInfo runs local yt-dlp --dump-single-json to read real metadata & qualities.
func LocalYtDlpInfo(ctx context.Context, rawURL string) (*Info, error) {
	ytdlp := FindLocalBinary("yt-dlp", termuxYtDlp)
	if ytdlp == "" {
		return nil, errors.New("yt-dlp is not installed on this device")
	}
	args := []string{"--dump-single-json", "--no-playlist", "--no-warnings", "--skip-download"}
	if node := FindLocalBinary("node", "/data/user/0/ai.antigem/files/usr/bin/node"); node != "" {
		args = append(args, "--js-runtimes", "node")
	}
	if _, err := os.Stat("cookies.txt"); err == nil {
		args = append(args, "--cookies", "cookies.txt")
	}
	args = append(args, rawURL)

	cmd := exec.CommandContext(ctx, ytdlp, args...)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		if err != nil {
			return nil, fmt.Errorf("yt-dlp info failed: %w", err)
		}
		return nil, errors.New("yt-dlp returned empty metadata")
	}
	var parsed struct {
		ID         string  `json:"id"`
		Title      string  `json:"title"`
		Uploader   string  `json:"uploader"`
		Channel    string  `json:"channel"`
		Duration   float64 `json:"duration"`
		Thumbnail  string  `json:"thumbnail"`
		WebpageURL string  `json:"webpage_url"`
		Extractor  string  `json:"extractor_key"`
		Formats    []struct {
			Height int    `json:"height"`
			VCodec string `json:"vcodec"`
		} `json:"formats"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("bad yt-dlp JSON: %w", err)
	}
	maxH := 0
	for _, f := range parsed.Formats {
		if f.VCodec != "" && f.VCodec != "none" && f.Height > maxH {
			maxH = f.Height
		}
	}
	var qualities []Quality
	for _, preset := range []struct {
		h     int
		id    string
		label string
	}{
		{2160, "2160", "4K (2160p)"},
		{1440, "1440", "2K (1440p)"},
		{1080, "1080", "1080p HD"},
		{720, "720", "720p HD"},
		{480, "480", "480p SD"},
	} {
		if maxH == 0 || maxH >= preset.h-80 {
			qualities = append(qualities, Quality{ID: preset.id, Label: preset.label})
		}
	}
	qualities = append(qualities, Quality{ID: "best", Label: "Best available"}, Quality{ID: "audio", Label: "Audio (MP3)"})
	uploader := parsed.Uploader
	if uploader == "" {
		uploader = parsed.Channel
	}
	webpage := parsed.WebpageURL
	if webpage == "" {
		webpage = rawURL
	}
	return &Info{
		Success:   true,
		ID:        parsed.ID,
		Title:     parsed.Title,
		Uploader:  uploader,
		Duration:  parsed.Duration,
		Thumbnail: parsed.Thumbnail,
		Webpage:   webpage,
		Extractor: strings.ToLower(parsed.Extractor),
		Single:    true,
		Source:    "local-ytdlp",
		Qualities: qualities,
	}, nil
}

// ResolveLocal resolves any link 100% locally on the phone — zero dependency on
// sleeping Render servers. Order: SSRF check → Direct file → Spotify → Telegram →
// local yt-dlp → Vimeo embed fallback → OpenGraph page fallback.
func ResolveLocal(ctx context.Context, rawURL string) (*Info, error) {
	link := strings.TrimSpace(rawURL)
	if err := ValidatePublicURL(link); err != nil {
		return nil, err
	}
	if IsDirectMedia(link) {
		return &Info{
			Success:   true,
			Title:     sanitizeFileName(path.Base(link)),
			Webpage:   link,
			Extractor: "direct",
			Single:    true,
			Source:    "direct",
			DirectURL: link,
			Qualities: []Quality{{ID: "best", Label: "Original"}, {ID: "audio", Label: "Audio (MP3)"}},
		}, nil
	}
	if IsSpotify(link) {
		return ResolveSpotify(ctx, link)
	}
	if IsTelegram(link) {
		return ResolveTelegram(ctx, link)
	}
	if info, err := LocalYtDlpInfo(ctx, link); err == nil && info != nil {
		return info, nil
	}
	if vimeoRE.MatchString(link) {
		if info, err := ResolveVimeo(ctx, link); err == nil && info != nil {
			return info, nil
		} else if err != nil {
			return nil, err
		}
	}
	return ResolvePage(ctx, link)
}
