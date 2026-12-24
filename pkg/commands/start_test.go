package commands

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"google.golang.org/protobuf/proto"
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

func TestMainInteractiveMenuSections(t *testing.T) {
	sections := buildMainMenuSections()
	if len(sections) != 1 {
		t.Fatalf("expected 1 main menu section, got %d", len(sections))
	}
	rows := sections[0].Rows
	if len(rows) != len(deckCategories)+2 {
		t.Fatalf("expected %d rows, got %d", len(deckCategories)+2, len(rows))
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if !IsInteractiveSelection(r.ID) {
			t.Errorf("row ID %q missing prefix", r.ID)
		}
		if seen[r.ID] {
			t.Errorf("duplicate row ID %q", r.ID)
		}
		seen[r.ID] = true
		if len(r.Title) == 0 || len(r.Title) > 24 {
			t.Errorf("row title %q exceeds WhatsApp 24-byte limit", r.Title)
		}
		if len(r.Description) > 72 {
			t.Errorf("row desc %q exceeds WhatsApp 72-byte limit", r.Description)
		}
	}
}

func TestCategoryInteractiveMenusAndQuickButtons(t *testing.T) {
	for _, cat := range deckCategories {
		sections := buildCategorySections(cat)
		if len(sections) != 1 || len(sections[0].Rows) < 2 {
			t.Fatalf("category %q missing rows: %+v", cat.Slug, sections)
		}
		btns := buildCategoryQuickButtons(cat)
		if len(btns) == 0 || len(btns) > 3 {
			t.Fatalf("category %q expected 1..3 quick buttons, got %d", cat.Slug, len(btns))
		}
		for _, b := range btns {
			if !IsInteractiveSelection(b.ID) || b.Title == "" || len(b.Title) > 20 {
				t.Errorf("invalid quick button for %q: %+v", cat.Slug, b)
			}
		}
	}
}

func TestAllFeaturesDropdownCoversEveryEntry(t *testing.T) {
	sections := buildAllFeaturesSections()
	if len(sections) != len(deckCategories) {
		t.Fatalf("expected %d sections, got %d", len(deckCategories), len(sections))
	}
	total := 0
	seen := map[string]bool{}
	for _, s := range sections {
		for _, r := range s.Rows {
			if !IsInteractiveSelection(r.ID) {
				t.Errorf("row ID %q missing prefix", r.ID)
			}
			if seen[r.ID] {
				t.Errorf("duplicate row ID %q", r.ID)
			}
			seen[r.ID] = true
			if len(r.Title) == 0 || len(r.Title) > 24 {
				t.Errorf("row title %q exceeds 24-byte limit", r.Title)
			}
			if len(r.Description) > 72 {
				t.Errorf("row desc %q exceeds 72-byte limit", r.Description)
			}
			total++
		}
	}
	if total != len(deckEntries) {
		t.Fatalf("dropdown contains %d entries, want all %d", total, len(deckEntries))
	}
}

func TestBuildNativeFlowInteractiveMsgStructure(t *testing.T) {
	params, _ := json.Marshal(map[string]string{"display_text": "Status", "id": "prismx:cmd:status"})
	msg := buildNativeFlowInteractiveMsg(
		"PrismX",
		"Choose an action",
		"PrismX Menu",
		[]*waProto.InteractiveMessage_NativeFlowMessage_NativeFlowButton{
			{Name: proto.String("quick_reply"), ButtonParamsJSON: proto.String(string(params))},
		},
		nil,
	)
	inner := msg.GetViewOnceMessage().GetMessage().GetInteractiveMessage()
	if inner == nil {
		t.Fatalf("expected ViewOnceMessage -> InteractiveMessage")
	}
	if inner.GetHeader().GetTitle() != "PrismX" || inner.GetBody().GetText() != "Choose an action" || inner.GetFooter().GetText() != "PrismX Menu" {
		t.Fatalf("unexpected header/body/footer: %+v", inner)
	}
	btns := inner.GetNativeFlowMessage().GetButtons()
	if len(btns) != 1 || btns[0].GetName() != "quick_reply" {
		t.Fatalf("unexpected native flow buttons: %+v", btns)
	}
}

func TestPrivateOwnerContextAndNonOwnerBlock(t *testing.T) {
	otherChat := types.NewJID("919999999999", types.DefaultUserServer)
	nonOwner := &CommandContext{
		ChatJID:   otherChat,
		SenderJID: otherChat,
		RawText:   "/start",
		RawMsg:    &events.Message{Message: &waProto.Message{}},
	}
	if priv, ok := preparePrivateContext(nonOwner); ok || priv != nil {
		t.Fatalf("expected non-owner /start to be blocked")
	}

	// Owner context with empty client still preserves TargetChatJID.
	ownerCtx := &CommandContext{
		ChatJID:   otherChat,
		SenderJID: otherChat,
		RawText:   "/start",
		RawMsg:    &events.Message{Message: &waProto.Message{}},
	}
	ownerCtx.RawMsg.Info.IsFromMe = true
	priv, ok := preparePrivateContext(ownerCtx)
	if !ok || priv == nil {
		t.Fatalf("expected owner /start to be allowed")
	}
	if priv.EffectiveTargetChat().String() != otherChat.String() {
		t.Fatalf("got target %s, want %s", priv.EffectiveTargetChat(), otherChat)
	}
}

func TestSessionTargetBinding(t *testing.T) {
	self := "100000000000001@lid"
	target := types.NewJID("918888888888", types.DefaultUserServer)
	touchMenuSession(self, target)
	defer func() {
		menuMu.Lock()
		delete(menuSessions, self)
		menuMu.Unlock()
	}()
	// Subsequent empty-target touch keeps bound target.
	touchMenuSession(self, types.EmptyJID)
	if got := getSessionTarget(self); got.String() != target.String() {
		t.Fatalf("got bound target %s, want %s", got, target)
	}
}
