package gemini

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// Live check for the OpenRouter chain. Skipped when no key is present.
func TestOpenRouterLive(t *testing.T) {
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{Timeout: 5 * time.Second}
			return d.DialContext(ctx, "udp", "8.8.8.8:53")
		},
	}
	key := os.Getenv("OPENROUTER_API_KEY")
	if key == "" {
		t.Skip("OPENROUTER_API_KEY not set")
	}
	c := NewClient("", "")
	c.ConfigureOpenRouter(key, os.Getenv("OPENROUTER_MODEL"), "")
	if err := c.SetProvider("openrouter"); err != nil {
		t.Fatalf("SetProvider: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	out, err := c.Generate(ctx, GenerateRequest{
		Contents: []Content{{Role: "user", Parts: []Part{{Text: "Reply with exactly: PONG"}}}},
	})
	if err != nil {
		t.Fatalf("text generate: %v", err)
	}
	t.Logf("text ok: %q", out)

	calc, err := c.Calculate(ctx, "17*23")
	if err != nil {
		t.Fatalf("calculate: %v", err)
	}
	t.Logf("calc ok: %.120s", calc)

	// Vision: hand the model a solid red 64x64 PNG.
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for x := 0; x < 64; x++ {
		for y := 0; y < 64; y++ {
			img.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	vis, err := c.Generate(ctx, GenerateRequest{
		Contents: []Content{{
			Role: "user",
			Parts: []Part{
				{InlineData: &InlineData{MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}},
				{Text: "What single colour fills this image? One word."},
			},
		}},
	})
	if err != nil {
		t.Fatalf("vision: %v", err)
	}
	t.Logf("vision ok: %q", vis)

	// Audio: a spoken sentence, straight from the keyless TTS endpoint.
	req, _ := http.NewRequest(http.MethodGet,
		"https://translate.google.com/translate_tts?ie=UTF-8&tl=en&client=tw-ob&q=the+quick+brown+fox+jumps+over+the+lazy+dog", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("tts fetch: %v", err)
	}
	defer resp.Body.Close()
	mp3, err := io.ReadAll(resp.Body)
	if err != nil || len(mp3) == 0 {
		t.Fatalf("tts body: %v (%d bytes)", err, len(mp3))
	}

	tr, err := c.Generate(ctx, GenerateRequest{
		Contents: []Content{{
			Role: "user",
			Parts: []Part{
				{InlineData: &InlineData{MimeType: "audio/mpeg", Data: base64.StdEncoding.EncodeToString(mp3)}},
				{Text: "Transcribe this audio exactly. Output only the words."},
			},
		}},
	})
	if err != nil {
		if IsAudioUnsupported(err) {
			t.Skipf("audio not available on this account: %v", err)
		}
		t.Fatalf("audio: %v", err)
	}
	t.Logf("audio ok: %q", tr)
}
