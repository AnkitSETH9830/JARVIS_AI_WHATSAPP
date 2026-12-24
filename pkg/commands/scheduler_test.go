package commands

import "testing"

func TestReminderShortID(t *testing.T) {
	if got := reminderShortID("123"); got != "123" {
		t.Fatalf("expected short id unchanged, got %q", got)
	}
	a := reminderShortID("1798080000111111")
	b := reminderShortID("1798080000222222")
	if a == b {
		t.Fatalf("expected distinct short IDs for same-second UnixNano timestamps, both got %q", a)
	}
	if a != "111111" || b != "222222" {
		t.Fatalf("unexpected suffix short IDs: %q, %q", a, b)
	}
}
