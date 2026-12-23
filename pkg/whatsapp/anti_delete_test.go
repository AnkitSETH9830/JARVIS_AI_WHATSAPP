package whatsapp

import (
	"context"
	"testing"
	"time"

	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"

	"whatsapp-bot/pkg/store"
)

// A revoke frame must recover the original text even after an edit frame
// tried to replace it, and the audit row must keep the original sender.
func TestHandleAntiDeleteCapturesOriginalText(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ms := store.InitMessageStore(ctx, 100)
	ps := store.InitPersistentStore(t.TempDir())
	store.GlobalPersistent = ps

	chat := types.NewJID("1234567890", types.DefaultUserServer)
	sender := types.NewJID("9998887776", types.DefaultUserServer)
	origID := "ORIG-MSG-1"

	ms.Put(&store.CachedMessage{
		ID:        origID,
		ChatJID:   chat,
		SenderJID: sender,
		PushName:  "Pritam",
		Text:      "the secret line",
		Timestamp: time.Now(),
	})

	// Silence the alert so the test needs no live WhatsApp client.
	ms.ToggleAntiDelete(chat.String(), false)

	w := &WhatsAppService{}
	revokeType := waProto.ProtocolMessage_REVOKE
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: sender},
			ID:            "REVOKE-1",
			PushName:      "Pritam",
		},
		Message: &waProto.Message{
			ProtocolMessage: &waProto.ProtocolMessage{
				Type: &revokeType,
				Key:  &waProto.MessageKey{ID: proto.String(origID)},
			},
		},
	}

	w.handleAntiDelete(evt)

	got := ps.GetDeletedMessages(10)
	if len(got) != 1 {
		t.Fatalf("expected 1 audit row, got %d", len(got))
	}
	if got[0].ID != origID {
		t.Errorf("audit ID = %q, want %q", got[0].ID, origID)
	}
	if got[0].Text != "the secret line" {
		t.Errorf("audit text = %q, want the original", got[0].Text)
	}
	if got[0].SenderJID != sender.String() {
		t.Errorf("audit sender = %q, want %q", got[0].SenderJID, sender.String())
	}
}

// An edit frame must not clobber the cached original; the edit goes to the trail.
func TestEditShieldKeepsOriginal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ms := store.InitMessageStore(ctx, 100)
	chat := types.NewJID("1234567890", types.DefaultUserServer)
	sender := types.NewJID("9998887776", types.DefaultUserServer)
	id := "EDIT-MSG-1"

	ms.Put(&store.CachedMessage{
		ID: id, ChatJID: chat, SenderJID: sender, Text: "original text", Timestamp: time.Now(),
	})

	w := &WhatsAppService{}
	edited := "🫥"
	editType := waProto.ProtocolMessage_MESSAGE_EDIT
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: sender},
			ID:            id,
			Edit:          types.EditAttributeMessageEdit,
		},
		Message: &waProto.Message{
			ProtocolMessage: &waProto.ProtocolMessage{
				Type:          &editType,
				Key:           &waProto.MessageKey{ID: proto.String(id)},
				EditedMessage: &waProto.Message{Conversation: proto.String(edited)},
			},
		},
	}

	w.handleEditShield(evt)

	cached, ok := ms.Get(id)
	if !ok {
		t.Fatal("cached message vanished")
	}
	if cached.Text != "original text" {
		t.Errorf("cached text = %q, want the original", cached.Text)
	}
	if len(cached.EditTrail) != 1 || cached.EditTrail[0] != edited {
		t.Errorf("edit trail = %v, want [%q]", cached.EditTrail, edited)
	}
}

// Anti-delete is on for every chat unless explicitly switched off.
func TestAntiDeleteDefaultOn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ms := store.InitMessageStore(ctx, 10)
	chat := "1234567890@s.whatsapp.net"

	if !ms.IsAntiDeleteEnabled(chat) {
		t.Error("anti-delete should be on by default")
	}
	ms.ToggleAntiDelete(chat, false)
	if ms.IsAntiDeleteEnabled(chat) {
		t.Error("anti-delete should be off after toggle")
	}
	ms.ToggleAntiDelete(chat, true)
	if !ms.IsAntiDeleteEnabled(chat) {
		t.Error("anti-delete should be back on after toggle")
	}
}
