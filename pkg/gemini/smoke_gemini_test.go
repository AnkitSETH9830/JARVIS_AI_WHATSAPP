package gemini

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

// Single-call smoke check for the Gemini provider. One request only — the key
// is a shared free-tier quota. Skipped when no key is present.
func TestGeminiSmoke(t *testing.T) {
	key := os.Getenv("GEMINI_API_KEY")
	if key == "" {
		t.Skip("GEMINI_API_KEY not set")
	}
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{Timeout: 5 * time.Second}
			return d.DialContext(ctx, "udp", "8.8.8.8:53")
		},
	}

	model := os.Getenv("GEMINI_MODEL")
	if model == "" {
		model = "gemini-4-hydrogen"
	}
	c := NewClient(key, model)
	c.SetThinkingLevel("MEDIUM")
	if err := c.SetProvider("gemini"); err != nil {
		t.Fatalf("SetProvider: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	start := time.Now()
	out, err := c.Generate(ctx, GenerateRequest{
		Contents: []Content{{Role: "user", Parts: []Part{{Text: "Reply with exactly: PONG"}}}},
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	t.Logf("%s in %s: %q", model, time.Since(start).Round(time.Millisecond), out)
}
