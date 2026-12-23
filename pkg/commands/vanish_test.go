package commands

import (
	"testing"

	"github.com/polymorfa/hypermeow/types"

	"whatsapp-bot/pkg/store"
)

// A message the bot revokes itself never echoes back as a revoke frame, so
// the vanish suite records its own audit row. Without it /digest and
// !deleted list stay empty for self-vanished messages.
func TestSelfVanishIsAudited(t *testing.T) {
	store.GlobalPersistent = store.InitPersistentStore(t.TempDir())

	chat := types.NewJID("100000000000001", types.DefaultUserServer)
	c := &CommandContext{ChatJID: chat, SenderJID: chat}

	recordSelfVanish(c, "MSG-1", "secret line")
	recordSelfVanish(c, "MSG-2", "")

	items := store.GlobalPersistent.GetDeletedMessagesForChat(chat.String(), 10)
	if len(items) != 2 {
		t.Fatalf("expected 2 audit rows, got %d", len(items))
	}
	if items[0].Text != "secret line" {
		t.Errorf("text not preserved: %q", items[0].Text)
	}
	if items[0].SenderName == "" {
		t.Error("sender label missing")
	}
	if items[0].ID == "" || items[0].ChatJID != chat.String() {
		t.Errorf("row incomplete: %+v", items[0])
	}
	if items[1].ID != "MSG-2" {
		t.Errorf("second row not recorded: %+v", items[1])
	}

	// Empty id must be a no-op, never a blank row.
	recordSelfVanish(c, "", "orphan")
	if got := len(store.GlobalPersistent.GetDeletedMessagesForChat(chat.String(), 10)); got != 2 {
		t.Errorf("empty id wrote a row: now %d", got)
	}
}
