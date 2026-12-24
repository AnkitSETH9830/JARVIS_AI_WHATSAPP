package whatsapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"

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
// kept verbatim, the edit trail is appended next to it, the before/after pair
// is persisted for `/edited`, and an instant private alert is delivered strictly
// to the owner's "Message yourself" chat (zero trace in the source chat).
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
		} else if img := edited.GetImageMessage(); img != nil {
			newText = img.GetCaption()
		} else if vid := edited.GetVideoMessage(); vid != nil {
			newText = vid.GetCaption()
		}
	}
	return id, newText
}

func formatPrivateEditAlert(chatName, senderName, senderUser, beforeText, afterText string, isGroup bool, editTrail []string) string {
	chatLabel := chatName
	if chatLabel == "" {
		chatLabel = senderName
	}
	who := senderName
	if senderUser != "" && senderName != "" && !strings.Contains(senderName, senderUser) {
		who = fmt.Sprintf("%s (+%s)", senderName, senderUser)
	} else if who == "" && senderUser != "" {
		who = "+" + senderUser
	}
	kind := "Chat"
	if isGroup {
		kind = "Group/Community"
	}
	var sb strings.Builder
	sb.WriteString("*[Message Edited]*\n")
	sb.WriteString(fmt.Sprintf("• %s: *%s*\n", kind, chatLabel))
	sb.WriteString(fmt.Sprintf("• Sender: *%s*\n", who))
	sb.WriteString(fmt.Sprintf("• Before:\n\"%s\"\n", beforeText))
	sb.WriteString(fmt.Sprintf("• After:\n\"%s\"", afterText))
	if len(editTrail) > 1 {
		sb.WriteString("\n• Full edit trail:")
		for i, ed := range editTrail {
			sb.WriteString(fmt.Sprintf("\n  %d) \"%s\"", i+1, ed))
		}
	}
	return sb.String()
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
	changed := newText != "" && newText != original.Text
	if changed {
		original.EditTrail = append(original.EditTrail, newText)
	}
	store.GlobalStore.Put(original)
	emitEventLog("INFO", fmt.Sprintf("[Edit-Shield] preserved original for msg %s", id))

	chatJID := original.ChatJID.String()
	senderName := original.PushName
	if senderName == "" {
		senderName = store.GlobalStore.GetContact(original.SenderJID.String())
	}
	if senderName == "" {
		senderName = original.SenderJID.User
	}

	chatName := store.GlobalStore.GetContact(chatJID)
	if chatName == "" && evt.Info.IsGroup && w.Client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if info, err := w.Client.GetGroupInfo(ctx, original.ChatJID); err == nil && info != nil && strings.TrimSpace(info.Name) != "" {
			chatName = strings.TrimSpace(info.Name)
			store.GlobalStore.SetContact(chatJID, chatName)
		}
		cancel()
	}
	if chatName == "" {
		chatName = strings.Split(chatJID, "@")[0]
	}

	editedAt := evt.Info.Timestamp
	if editedAt.IsZero() {
		editedAt = time.Now()
	}

	if changed {
		trailCopy := append([]string(nil), original.EditTrail...)
		store.RecordEdit(store.EditedMessageAudit{
			ID:         id,
			ChatJID:    chatJID,
			ChatName:   chatName,
			SenderJID:  original.SenderJID.String(),
			SenderName: senderName,
			BeforeText: original.Text,
			AfterText:  newText,
			EditTrail:  trailCopy,
			EditedAt:   editedAt,
		})
	}

	if store.GlobalPersistent != nil {
		summary := newText
		if len(summary) > 80 {
			summary = summary[:77] + "..."
		}
		_ = store.GlobalPersistent.SaveChatMessage(&store.ChatMessageRecord{
			ID:         id,
			ChatJID:    chatJID,
			SenderJID:  original.SenderJID.String(),
			SenderName: original.PushName,
			Text:       fmt.Sprintf("[edited] %s", strings.TrimSpace(summary)),
			IsFromMe:   evt.Info.IsFromMe,
			Timestamp:  editedAt,
		})
	}

	// Send instant private Before/After alert strictly to owner self-chat.
	// Skip own edits so /vanish decoy edits do not spam Message yourself.
	if changed && !evt.Info.IsFromMe && w.Client != nil && w.Client.Store != nil && store.GlobalStore.IsAntiDeleteEnabled(chatJID) {
		destChat := original.ChatJID
		if !w.Client.Store.LID.IsEmpty() {
			destChat = w.Client.Store.LID.ToNonAD()
		} else if w.Client.Store.ID != nil {
			destChat = w.Client.Store.ID.ToNonAD()
		} else {
			return
		}
		alert := formatPrivateEditAlert(chatName, senderName, original.SenderJID.User, original.Text, newText, evt.Info.IsGroup, original.EditTrail)
		_, _ = w.Client.SendMessage(context.Background(), destChat, &waProto.Message{
			Conversation: proto.String(alert),
		})
	}
}
