package gemini

import (
	"bytes"
	"context"
	"encoding/base64"
	"os/exec"
	"strings"
	"time"
)

// IsAudioUnsupported reports whether the provider rejected the audio payload
// itself, as opposed to a transient failure.
func IsAudioUnsupported(err error) bool {
	if err == nil {
		return false
	}
	e := strings.ToLower(err.Error())
	return strings.Contains(e, "input audio") ||
		strings.Contains(e, "requires at least $0.50") ||
		strings.Contains(e, "audio is not supported")
}

// prepareAudioForChat turns a base64 audio payload into something OpenRouter's
// input_audio field accepts: wav or mp3. Voice notes arrive as ogg/opus, so
// they are transcoded with ffmpeg (present on the device) — 16 kHz mono wav is
// small and is what every audio-capable provider accepts.
//
// Returns ("", "") when the payload cannot be prepared; the caller then falls
// back to the image_url path.
func prepareAudioForChat(ctx context.Context, b64, mime string) (data, format string) {
	if b64 == "" {
		return "", ""
	}
	m := strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0]))

	switch m {
	case "audio/wav", "audio/x-wav", "audio/wave":
		return b64, "wav"
	case "audio/mpeg", "audio/mp3":
		if decoded, err := base64.StdEncoding.DecodeString(b64); err == nil {
			return base64.StdEncoding.EncodeToString(decoded), "mp3"
		}
		return "", ""
	}

	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) == 0 {
		return "", ""
	}

	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", ""
	}

	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cctx, ffmpeg,
		"-hide_banner", "-loglevel", "error",
		"-i", "pipe:0",
		"-vn", "-ac", "1", "-ar", "16000",
		"-f", "wav", "pipe:1")
	cmd.Stdin = bytes.NewReader(raw)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil || out.Len() == 0 {
		return "", ""
	}
	return base64.StdEncoding.EncodeToString(out.Bytes()), "wav"
}
