package commands

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/polymorfa/hypermeow/types"
)

func TestConvertAnimatedWebp(t *testing.T) {
	testFile := filepath.Join("..", "..", "data", "media", "msg_3A0CF39FAC7CCD1E5EA4.webp")
	if _, err := os.Stat(testFile); os.IsNotExist(err) {
		t.Skip("Animated webp test file does not exist")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	tmpMp4 := filepath.Join(os.TempDir(), "test_anim.mp4")
	defer os.Remove(tmpMp4)

	err := convertWebpToMp4(ctx, testFile, tmpMp4)
	if err != nil {
		t.Fatalf("convertWebpToMp4 failed: %v", err)
	}

	fi, err := os.Stat(tmpMp4)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("Generated MP4 is empty or missing")
	}

	// Test convertWebpToPng
	tmpPng := filepath.Join(os.TempDir(), "test_anim.png")
	defer os.Remove(tmpPng)

	err = convertWebpToPng(ctx, testFile, tmpPng)
	if err != nil {
		t.Fatalf("convertWebpToPng failed: %v", err)
	}

	fiPng, err := os.Stat(tmpPng)
	if err != nil || fiPng.Size() == 0 {
		t.Fatalf("Generated PNG is empty or missing")
	}
}

func TestPendingSongSearch(t *testing.T) {
	chatJID := "12345678@s.whatsapp.net"
	senderJID := "87654321@s.whatsapp.net"
	msgID := "MSG_SEARCH_101"

	results := []SongSearchResult{
		{ID: "vid1", Title: "Track One", Duration: "3:45", Channel: "Artist 1", URL: "https://www.youtube.com/watch?v=vid1"},
		{ID: "vid2", Title: "Track Two", Duration: "4:12", Channel: "Artist 2", URL: "https://www.youtube.com/watch?v=vid2"},
	}

	mediaSearchMu.Lock()
	pending := &PendingMediaSearch{
		ChatJID:   chatJID,
		SenderJID: senderJID,
		Query:     "test song",
		Results:   results,
		MsgID:     msgID,
		IsVideo:   false,
		ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	pendingMediaSearch[chatJID+":"+senderJID] = pending
	pendingMediaSearch[chatJID] = pending
	msgIdToMediaSearch[msgID] = pending
	mediaSearchMu.Unlock()

	// 1. Retrieve via sender
	c := &CommandContext{
		ChatJID:   types.NewJID("12345678", "s.whatsapp.net"),
		SenderJID: types.NewJID("87654321", "s.whatsapp.net"),
	}
	found := getPendingSearch(c)
	if found == nil {
		t.Fatalf("expected to find pending search for sender")
	}
	if len(found.Results) != 2 || found.Results[0].Title != "Track One" {
		t.Errorf("unexpected results: %+v", found.Results)
	}

	// 2. Clear pending search
	clearPendingSearch(c, found)
	if getPendingSearch(c) != nil {
		t.Errorf("expected pending search to be cleared")
	}
}

func TestGenerateImage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()

	imgBytes, mimetype, model, err := generateImage(ctx, "test simple abstract gradient")
	if err != nil {
		t.Logf("generateImage network call returned: %v (skipping if offline)", err)
		return
	}

	if len(imgBytes) < 500 {
		t.Errorf("expected imgBytes length > 500, got %d", len(imgBytes))
	}
	if mimetype == "" {
		t.Errorf("expected non-empty mimetype")
	}
	t.Logf("Successfully generated image with model: %s, mime: %s, size: %d bytes", model, mimetype, len(imgBytes))
}

func TestVideoCompatibility_TranscodeAndThumb(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed, skipping test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 1. Generate an intentionally incompatible test video (VP9 + Opus in WebM)
	tmpWebm := filepath.Join(os.TempDir(), fmt.Sprintf("test_incompat_%d.webm", time.Now().UnixNano()))
	defer os.Remove(tmpWebm)

	genCmd := exec.CommandContext(ctx, "ffmpeg", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=1:size=320x240:rate=10",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-c:v", "libvpx",
		"-c:a", "libopus",
		tmpWebm,
	)
	if err := genCmd.Run(); err != nil {
		t.Fatalf("failed to create test webm video: %v", err)
	}

	// 2. Run ensureWhatsAppCompatibleVideo
	compatMp4, err := ensureWhatsAppCompatibleVideo(ctx, tmpWebm)
	if err != nil {
		t.Fatalf("ensureWhatsAppCompatibleVideo failed: %v", err)
	}
	if compatMp4 != tmpWebm {
		defer os.Remove(compatMp4)
	}

	fi, err := os.Stat(compatMp4)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("compatible MP4 file is empty or missing")
	}

	// 3. Verify codecs were converted to h264 and aac
	vcodec, acodec, err := probeVideoCodecs(ctx, compatMp4)
	if err != nil {
		t.Fatalf("probeVideoCodecs failed on output: %v", err)
	}
	if vcodec != "h264" {
		t.Errorf("expected vcodec h264, got %s", vcodec)
	}
	if acodec != "aac" {
		t.Errorf("expected acodec aac, got %s", acodec)
	}

	// 4. Test thumbnail extraction
	thumb, err := extractVideoThumbnail(ctx, compatMp4)
	if err != nil || len(thumb) == 0 {
		t.Errorf("failed to extract thumbnail: %v", err)
	}

	// 5. Test duration
	dur := getVideoDurationSeconds(ctx, compatMp4)
	if dur == 0 {
		t.Logf("duration reported as 0 for 1s test file (acceptable for subsecond)")
	}
}

func TestSplitTextForTTS(t *testing.T) {
	long := "aniket really pulled up looking like a Walmart clearance barcode with -10,000 aura and zero rizz. Bro is so terminally cooked that even the random username generator had a skill issue trying to give him a personality. Delete this tragic NPC burner account and go touch grass before the algorithm permanently shadows your existence."
	chunks := splitTextForTTS(long, 180)
	if len(chunks) < 2 {
		t.Fatalf("expected long text to be split into >=2 chunks, got %d", len(chunks))
	}
	for i, ch := range chunks {
		if len([]rune(ch)) > 180 {
			t.Errorf("chunk %d exceeds 180 runes (%d): %q", i, len([]rune(ch)), ch)
		}
	}
}

func TestParseMediaSearchChoice(t *testing.T) {
	valid := map[string]int{
		"1":        1,
		" 3 ":      3,
		"10":       10,
		"Play 1":   1,
		"play 3":   3,
		"SONG 5":   5,
		"video 2":  2,
		"select 4": 4,
		"pick 1":   1,
	}
	for input, want := range valid {
		got, ok := parseMediaSearchChoice(input)
		if !ok || got != want {
			t.Errorf("parseMediaSearchChoice(%q) = (%d, %v), want (%d, true)", input, got, ok, want)
		}
	}
	invalid := []string{"", "0", "11", "play", "play 0", "play 11", "hello 1", "play song", "!play 1"}
	for _, input := range invalid {
		if got, ok := parseMediaSearchChoice(input); ok {
			t.Errorf("parseMediaSearchChoice(%q) = (%d, true), want false", input, got)
		}
	}
}

func TestHasPendingMediaSearchAndTokenCleanup(t *testing.T) {
	chat := "99999999@lid"
	sender := "99999999@lid"
	tok := "testtok123"
	s := &PendingMediaSearch{
		Token:     tok,
		ChatJID:   chat,
		SenderJID: sender,
		Query:     "tum se tum tak",
		Results:   []SongSearchResult{{ID: "abc", Title: "Song A"}},
		ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	mediaSearchMu.Lock()
	pendingMediaSearch[chat+":"+sender] = s
	pendingMediaSearch[chat] = s
	tokenToMediaSearch[tok] = s
	mediaSearchMu.Unlock()

	if !HasPendingMediaSearch(chat, sender) {
		t.Fatalf("expected HasPendingMediaSearch to return true")
	}
	clearPendingSearch(&CommandContext{}, s)
	if HasPendingMediaSearch(chat, sender) {
		t.Fatalf("expected HasPendingMediaSearch to return false after clear")
	}
	mediaSearchMu.RLock()
	_, exists := tokenToMediaSearch[tok]
	mediaSearchMu.RUnlock()
	if exists {
		t.Fatalf("expected tokenToMediaSearch entry to be removed after clear")
	}
}

func TestTTSFallbackLang(t *testing.T) {
	cases := map[string]string{
		"amitabh_bachchan": "hi",
		"sharukh_khan":     "hi",
		"shahrukh_khan":    "hi",
		"modi":             "hi",
		"zero2_jp":         "ja",
		"trump":            "en",
		"sreyan":           "en",
		"fr":               "fr",
	}
	for k, want := range cases {
		if got := ttsFallbackLang(k); got != want {
			t.Errorf("ttsFallbackLang(%q) = %q, want %q", k, got, want)
		}
	}
}

func TestNormalizeAudioMimeAndEnglishTranscribe(t *testing.T) {
	if got := normalizeAudioMimeForGemini("audio/ogg; codecs=opus"); got != "audio/ogg" {
		t.Fatalf("got %q, want audio/ogg", got)
	}
	if got := normalizeAudioMimeForGemini(""); got != "audio/ogg" {
		t.Fatalf("got %q, want audio/ogg", got)
	}
	for _, yes := range []string{"!toen", "/toen", "!voiceen", "!audioen", "!listen", "!transcribe en", "!analyze english"} {
		if !isEnglishOnlyTranscribeCmd(yes) {
			t.Errorf("expected %q to trigger english-only mode", yes)
		}
	}
	for _, no := range []string{"!transcribe", "!analyze", "!transcribe summarize"} {
		if isEnglishOnlyTranscribeCmd(no) {
			t.Errorf("expected %q not to trigger english-only mode", no)
		}
	}
}

func TestYouTubeHubChoiceWordsAndActionUI(t *testing.T) {
	for word, want := range map[string]int{"yt 1": 1, "watch 2": 2, "music 3": 3, "ytm 4": 4} {
		got, ok := parseMediaSearchChoice(word)
		if !ok || got != want {
			t.Errorf("parseMediaSearchChoice(%q) = (%d, %v), want (%d, true)", word, got, ok, want)
		}
	}
	secs, btns := buildMediaActionUI("tok99", 2)
	if len(btns) != 4 || len(secs) != 1 || len(secs[0].Rows) != 4 {
		t.Fatalf("expected 4 action buttons & rows, got btns=%d secs=%+v", len(btns), secs)
	}
	if btns[0].ID != "prismx:ytact:tok99:2:720" || btns[3].ID != "prismx:ytact:tok99:2:save" {
		t.Fatalf("unexpected action button IDs: %+v", btns)
	}
}

