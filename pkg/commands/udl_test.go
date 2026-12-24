package commands

import (
	"testing"

	"whatsapp-bot/pkg/udl"
)

func TestIsUDLQualityToken(t *testing.T) {
	for _, q := range []string{"audio", "best", "720", "1080", "4K", "2160"} {
		if !isUDLQualityToken(q) {
			t.Errorf("%q should be a quality token", q)
		}
	}
	for _, q := range []string{"", "video", "999", "hq"} {
		if isUDLQualityToken(q) {
			t.Errorf("%q should not be a quality token", q)
		}
	}
}

func TestFormatUDLDuration(t *testing.T) {
	cases := map[float64]string{0: "0:00", 65: "1:05", 3725: "1:02:05"}
	for in, want := range cases {
		if got := formatUDLDuration(in); got != want {
			t.Errorf("formatUDLDuration(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestExtractUDLArgsFixesBrokenSpaces(t *testing.T) {
	cases := []struct {
		raw     string
		wantURL string
		wantQ   string
	}{
		{"/dl https://youtube .com/shorts/Uz7gsUu5LZA audio", "https://youtube.com/shorts/Uz7gsUu5LZA", "audio"},
		{"/dl https://www.youtube.com/watch?v=abc 720", "https://www.youtube.com/watch?v=abc", "720"},
		{"/dl https://youtu .be/abc", "https://youtu.be/abc", ""},
		{"/dl https://example .org/video.mp4 best", "https://example.org/video.mp4", "best"},
	}
	for _, tc := range cases {
		u, q := extractUDLArgs(tc.raw)
		if u != tc.wantURL || q != tc.wantQ {
			t.Errorf("extractUDLArgs(%q) = (%q, %q), want (%q, %q)", tc.raw, u, q, tc.wantURL, tc.wantQ)
		}
	}
}

func TestPendingUDLAndQualityUI(t *testing.T) {
	info := &udl.Info{
		Title: "Test Clip",
		Qualities: []udl.Quality{
			{ID: "1080", Label: "1080p"},
			{ID: "720", Label: "720p"},
			{ID: "480", Label: "480p"},
			{ID: "audio", Label: "MP3"},
		},
	}
	token := savePendingUDL("https://youtube.com/shorts/Uz7gsUu5LZA", info.Title, info)
	p, ok := getPendingUDL(token)
	if !ok || p.Title != "Test Clip" {
		t.Fatalf("expected pending UDL for token %q", token)
	}
	secs, btns := buildUDLQualityUI(token, info)
	if len(secs) != 1 || len(secs[0].Rows) < 4 {
		t.Fatalf("expected quality dropdown rows, got %+v", secs)
	}
	if len(btns) < 3 || len(btns) > 4 {
		t.Fatalf("expected 3..4 quick buttons, got %d", len(btns))
	}
}

func TestExtractUDLArgsWithDestAndDestUI(t *testing.T) {
	u, q, d := extractUDLArgsWithDest("/dl https://youtube.com/shorts/Uz7gsUu5LZA audio save")
	if u != "https://youtube.com/shorts/Uz7gsUu5LZA" || q != "audio" || d != "save" {
		t.Fatalf("got (%q, %q, %q)", u, q, d)
	}
	u, q, d = extractUDLArgsWithDest("/dl https://youtube.com/shorts/Uz7gsUu5LZA 720 wa")
	if u != "https://youtube.com/shorts/Uz7gsUu5LZA" || q != "720" || d != "wa" {
		t.Fatalf("got (%q, %q, %q)", u, q, d)
	}
	secs, btns := buildUDLDestUI("abcd1234", "audio")
	if len(btns) != 2 || btns[0].Title != "Play on WhatsApp" || btns[1].Title != "Save to Downloads" {
		t.Fatalf("unexpected dest buttons: %+v", btns)
	}
	if len(secs) != 1 || len(secs[0].Rows) != 2 {
		t.Fatalf("unexpected dest sections: %+v", secs)
	}
}
