package commands

import "testing"

func TestLocalCalc(t *testing.T) {
	cases := map[string]string{
		"1+1":             "2",
		"2*3+4":           "10",
		"(2+3)*4":         "20",
		"10/4":            "2.5",
		"2^10":            "1024",
		"-5 + 3":          "-2",
		"15% of 4500":     "675",
		"100 - 20% of 50": "90",
		"7 % 3":           "1",
		"1,000 + 500":     "1500",
	}
	for in, want := range cases {
		got, err := localCalc(in)
		if err != nil {
			t.Errorf("localCalc(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("localCalc(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := localCalc("1/0"); err == nil {
		t.Error("division by zero should error")
	}
	if _, err := localCalc("hello"); err == nil {
		t.Error("garbage should error")
	}
}

func TestLangCode(t *testing.T) {
	if langCode("Hindi") != "hi" || langCode("english") != "en" || langCode("es") != "es" {
		t.Error("language mapping broken")
	}
	if guessSource("नमस्ते") != "hi" {
		t.Error("devanagari should map to hi")
	}
	if guessSource("hello") != "en" {
		t.Error("ascii should map to en")
	}
}
