package udl

import (
	"net"
	"strings"
	"testing"
)

func TestCatalogContainsAll15Platforms(t *testing.T) {
	list := Catalog()
	if len(list) != 15 {
		t.Fatalf("expected 15 platforms, got %d", len(list))
	}
	seen := map[string]bool{}
	for _, p := range list {
		if p.Slug == "" || p.Name == "" {
			t.Errorf("incomplete platform entry: %+v", p)
		}
		if seen[p.Slug] {
			t.Errorf("duplicate slug: %q", p.Slug)
		}
		seen[p.Slug] = true
	}
	for _, req := range []string{"tiktok", "instagram", "x", "facebook", "youtube", "reddit", "telegram", "spotify", "any"} {
		if !seen[req] {
			t.Errorf("missing platform %q", req)
		}
	}
}

func TestIsPrivateIPAndValidatePublicURL(t *testing.T) {
	priv := []string{"127.0.0.1", "10.0.0.1", "172.16.0.5", "192.168.1.10", "169.254.169.254", "100.64.0.1", "::1", "fc00::1", "fe80::1"}
	for _, s := range priv {
		if !isPrivateIP(net.ParseIP(s)) {
			t.Errorf("expected %s to be private", s)
		}
	}
	pub := []string{"8.8.8.8", "1.1.1.1", "142.250.190.78"}
	for _, s := range pub {
		if isPrivateIP(net.ParseIP(s)) {
			t.Errorf("expected %s to be public", s)
		}
	}
	for _, bad := range []string{"file:///etc/passwd", "http://localhost:3000", "http://127.0.0.1/", "http://169.254.169.254/latest/meta-data/", "http://192.168.1.1/admin"} {
		if err := ValidatePublicURL(bad); err == nil {
			t.Errorf("expected ValidatePublicURL(%q) to fail", bad)
		}
	}
}

func TestPlatformDetectors(t *testing.T) {
	if !IsDirectMedia("https://cdn.example.com/clip.mp4?token=1") {
		t.Errorf("expected direct mp4")
	}
	if IsDirectMedia("https://youtube.com/watch?v=abc") {
		t.Errorf("expected youtube watch not direct")
	}
	if !IsTelegram("https://t.me/somechannel/42") || !IsTelegram("https://t.me/c/123456/7") {
		t.Errorf("expected telegram urls detected")
	}
	if !IsSpotify("https://open.spotify.com/track/4cOdK2wGLETKBW3PvgPWqT") || !IsSpotify("https://spotify.link/abc123") {
		t.Errorf("expected spotify urls detected")
	}
}

func TestParseTelegramHTML(t *testing.T) {
	html := `<div class="tgme_widget_message_owner_name"><a href="#">MyChan</a></div>
	<video src="https://cdn4.telesco.pe/file/test.mp4"></video>
	<div class="message_video_duration">1:25</div>
	<div class="tgme_widget_message_text">Hello <b>world</b></div>`
	direct, kind, _, title, uploader, dur := parseTelegramHTML(html)
	if direct != "https://cdn4.telesco.pe/file/test.mp4" || kind != "video" || dur != 85 || title != "Hello world" || uploader != "MyChan" {
		t.Fatalf("unexpected telegram parse: direct=%q kind=%q dur=%v title=%q uploader=%q", direct, kind, dur, title, uploader)
	}
}

func TestParseSpotifyEmbedHTML(t *testing.T) {
	html := `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"name":"Blinding Lights","duration":200040,"artists":[{"name":"The Weeknd"}],"coverArt":{"sources":[{"url":"https://i.scdn.co/image/cover.jpg"}]}}}}}}}</script>`
	title, uploader, cover, dur, ok := parseSpotifyEmbedHTML(html)
	if !ok || title != "Blinding Lights" || uploader != "The Weeknd" || cover != "https://i.scdn.co/image/cover.jpg" || dur < 200 {
		t.Fatalf("unexpected spotify parse: ok=%v title=%q uploader=%q cover=%q dur=%v", ok, title, uploader, cover, dur)
	}
}

func TestParseVimeoPlayerConfig(t *testing.T) {
	page := `<script>window.playerConfig = {"request":{"files":{"progressive":[{"url":"https://vod.vimeo.com/720.mp4"}]}},"video":{"title":"Demo","duration":42}};</script>`
	cfg, ok := parseVimeoPlayerConfig(page)
	if !ok || cfg["request"] == nil || cfg["video"] == nil {
		t.Fatalf("expected vimeo playerConfig parsed, got ok=%v cfg=%+v", ok, cfg)
	}
}

func TestParseOpenGraphMedia(t *testing.T) {
	page := `<meta property="og:title" content="Cool Clip"><meta property="og:video" content="https://cdn.example.com/a.mp4">`
	info := parseOpenGraphMedia(page, "https://example.com/post")
	if info == nil || info.DirectURL != "https://cdn.example.com/a.mp4" || info.Title != "Cool Clip" {
		t.Fatalf("unexpected og video parse: %+v", info)
	}
	// Bare og:image on YouTube must return nil
	yt := `<meta property="og:image" content="https://i.ytimg.com/vi/abc/hqdefault.jpg">`
	if got := parseOpenGraphMedia(yt, "https://www.youtube.com/watch?v=abc"); got != nil {
		t.Fatalf("expected nil for bare og:image on youtube, got %+v", got)
	}
	// Direct URL contains no localhost
	if strings.Contains(info.DirectURL, "localhost") {
		t.Fatalf("unexpected localhost")
	}
}
