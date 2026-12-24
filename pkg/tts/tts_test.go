package tts

import (
	"testing"
)

func TestGetAvailableVoices(t *testing.T) {
	voices := GetAvailableVoices()
	if len(voices) != 32 {
		t.Fatalf("expected 32 synced voices, got %d", len(voices))
	}
	for _, want := range []string{"sreyan", "zhongli", "mavuika", "trump", "modi"} {
		if _, ok := VoiceIDs[want]; !ok {
			t.Errorf("missing voice %q in VoiceIDs", want)
		}
	}
}

func TestSplitTTSChunks(t *testing.T) {
	long := "aniket really pulled up looking like a Walmart clearance barcode with -10,000 aura and zero rizz. Bro is so terminally cooked that even the random username generator had a skill issue trying to give him a personality. Delete this tragic NPC burner account and go touch grass."
	chunks := splitTTSChunks(long, 180)
	if len(chunks) < 2 {
		t.Fatalf("expected >=2 chunks, got %d", len(chunks))
	}
	for i, ch := range chunks {
		if len([]rune(ch)) > 180 {
			t.Errorf("chunk %d exceeds 180 runes (%d)", i, len([]rune(ch)))
		}
	}
}

