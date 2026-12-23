package commands

import "testing"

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
