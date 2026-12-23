package whatsapp

import (
	"fmt"
	"strings"

	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types/events"

	"whatsapp-bot/pkg/store"
)

// -----------------------------------------------------------------------------
// Edit shield.
//
// Upstream PrismWA treats a MESSAGE_EDIT protocol frame like any other incoming
// message: extractMessageInfo() returns "" for protocol frames and Put()
// overwrites the cached original with that empty text. An attacker can then
// edit a message to junk and delete it — the log shows "[Message deleted]".
//
// PrismX never lets an edit frame touch the original payload. The original is
// kept verbatim and the edit trail is appended next to it.
// -----------------------------------------------------------------------------

func isEditMessage(evt *events.Message) bool {
	if evt == nil || evt.Message == nil {
		return false
	}
	if pm := evt.Message.GetProtocolMessage(); pm != nil {
		if pm.GetType() == waProto.ProtocolMessage_MESSAGE_EDIT {
			return true
		}
	}
	if evt.Message.GetEditedMessage() != nil {
		return true
	}
	return false
}

func editFrameTarget(evt *events.Message) (id string, newText string) {
	if evt == nil || evt.Message == nil {
		return "", ""
	}

	pm := evt.Message.GetProtocolMessage()
	if pm == nil {
		if wrapped := evt.Message.GetEditedMessage(); wrapped != nil {
			if inner := wrapped.GetMessage(); inner != nil {
				pm = inner.GetProtocolMessage()
			}
		}
	}
	if pm == nil {
		return "", ""
	}

	id = pm.GetKey().GetID()
	if edited := pm.GetEditedMessage(); edited != nil {
		if edited.GetConversation() != "" {
			newText = edited.GetConversation()
		} else if ext := edited.GetExtendedTextMessage(); ext != nil {
			newText = ext.GetText()
		}
	}
	return id, newText
}

func (w *WhatsAppService) handleEditShield(evt *events.Message) {
	id, newText := editFrameTarget(evt)
	if id == "" {
		return
	}

	original, ok := store.GlobalStore.Get(id)
	if !ok || original == nil {
		// Nothing cached for this ID: do not create a phantom entry.
		return
	}

	// Preserve the original payload; only append the edit trail.
	if newText != "" && newText != original.Text {
		original.EditTrail = append(original.EditTrail, newText)
	}
	store.GlobalStore.Put(original)

	if store.GlobalPersistent != nil {
		summary := newText
		if len(summary) > 80 {
			summary = summary[:77] + "..."
		}
		_ = store.GlobalPersistent.SaveChatMessage(&store.ChatMessageRecord{
			ID:         id,
			ChatJID:    original.ChatJID.String(),
			SenderJID:  original.SenderJID.String(),
			SenderName: original.PushName,
			Text:       fmt.Sprintf("[edited] %s", strings.TrimSpace(summary)),
			IsFromMe:   false,
			Timestamp:  evt.Info.Timestamp,
		})
	}
}
