package commands

import (
	"fmt"
	"strings"
	"testing"
)

func TestDeckEntriesComplete(t *testing.T) {
	if len(deckEntries) < 25 {
		t.Fatalf("expected at least 25 deck entries, got %d", len(deckEntries))
	}
	for i, e := range deckEntries {
		if e.Section == "" || e.Title == "" || e.Desc1 == "" || e.Desc2 == "" || e.Usage == "" {
			t.Errorf("entry %d incomplete: %+v", i+1, e)
		}
		if strings.Contains(e.Desc1, "\n") || strings.Contains(e.Desc2, "\n") {
			t.Errorf("entry %d description must stay single-line per line", i+1)
		}
	}
}

func TestRenderDeckListsEveryEntry(t *testing.T) {
	out := renderDeck()
	if !strings.Contains(out, "PRISMX") {
		t.Fatalf("deck header missing")
	}
	for i, e := range deckEntries {
		if !strings.Contains(out, fmt.Sprintf("*%d.* *%s*", i+1, e.Title)) {
			t.Errorf("entry %d (%s) missing from rendered deck", i+1, e.Title)
		}
	}
}

func TestIsNumericSelection(t *testing.T) {
	yes := []string{"1", " 12 ", "999"}
	no := []string{"", "0a", "abc", "12x", "1234", "-1"}
	for _, s := range yes {
		if !isNumericSelection(s) {
			t.Errorf("expected %q to be numeric", s)
		}
	}
	for _, s := range no {
		if isNumericSelection(s) {
			t.Errorf("expected %q not to be numeric", s)
		}
	}
}
