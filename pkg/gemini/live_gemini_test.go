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

// Live check for the Gemini provider (Helium / Hydrogen at MEDIUM thinking).
// Skipped when no key is present.
func TestGeminiLive(t *testing.T) {
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{Timeout: 5 * time.Second}
			return d.DialContext(ctx, "udp", "8.8.8.8:53")
		},
	}

	key := os.Getenv("GEMINI_API_KEY")
	if key == "" {
		t.Skip("GEMINI_API_KEY not set")
	}
	model := os.Getenv("GEMINI_MODEL")
	if model == "" {
		model = "gemini-4-helium"
	}
	c := NewClient(key, model)
	c.SetThinkingLevel("MEDIUM")
	if err := c.SetProvider("gemini"); err != nil {
		t.Fatalf("SetProvider: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	start := time.Now()
	out, err := c.Generate(ctx, GenerateRequest{
		Contents: []Content{{Role: "user", Parts: []Part{{Text: "Reply with exactly: PONG"}}}},
	})
	if err != nil {
		t.Fatalf("text: %v", err)
	}
	t.Logf("text ok in %s: %q", time.Since(start).Round(time.Millisecond), out)

	if calc, err := c.Calculate(ctx, "17*23"); err != nil {
		t.Fatalf("calculate: %v", err)
	} else {
		t.Logf("calc ok: %.120s", calc)
	}

	// Vision: solid red 64x64 PNG.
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

	// Audio: spoken sentence from the keyless TTS endpoint.
	req, _ := http.NewRequest(http.MethodGet,
		"https://translate.google.com/translate_tts?ie=UTF-8&tl=en&client=tw-ob&q=the+quick+brown+fox+jumps+over+the+lazy+dog", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("tts fetch: %v", err)
	}
	defer resp.Body.Close()
	mp3, _ := io.ReadAll(resp.Body)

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
		t.Fatalf("audio: %v", err)
	}
	t.Logf("audio ok: %q", tr)
}
