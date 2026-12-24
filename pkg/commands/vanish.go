package commands

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/polymorfa/hypermeow"
	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types"
	"google.golang.org/protobuf/proto"

	"whatsapp-bot/pkg/store"
)

// -----------------------------------------------------------------------------
// Vanish suite — counter-anti-delete for your own messages.
//
// /vanish [text]   edit-to-decoy then revoke (or send → decoy → revoke)
// /ghost N <text>  send, wait N seconds, decoy, revoke
// /shred [n]       revoke your last N messages in this chat
//
// Why edit first: cache-style bots (PrismWA included) overwrite their cached
// copy when a MESSAGE_EDIT frame arrives and never parse edited content, so a
// later revoke logs "[Message deleted]" instead of the original text.
// -----------------------------------------------------------------------------

const vanishDecoy = "🫥"

func RegisterVanishCommands(r *CommandRegistry) {
	r.RegisterPrefix("/vanish", handleVanish)
	r.RegisterPrefix("!vanish", handleVanish)
	r.RegisterPrefix("/ghost", handleGhost)
	r.RegisterPrefix("!ghost", handleGhost)
	r.RegisterPrefix("/shred", handleShred)
	r.RegisterPrefix("!shred", handleShred)
}

func quotedTarget(c *CommandContext) (id string, sender types.JID, ok bool) {
	if c.RawMsg == nil || c.RawMsg.Message == nil {
		return "", types.EmptyJID, false
	}
	var ci *waProto.ContextInfo
	if ext := c.RawMsg.Message.GetExtendedTextMessage(); ext != nil {
		ci = ext.GetContextInfo()
	}
	if ci == nil {
		return "", types.EmptyJID, false
	}
	id = ci.GetStanzaID()
	if id == "" {
		return "", types.EmptyJID, false
	}
	sender = c.SenderJID
	if p := ci.GetParticipant(); p != "" {
		if j, err := types.ParseJID(p); err == nil {
			sender = j
		}
	}
	return id, sender, true
}

func selfJID(c *CommandContext) types.JID {
	if c.Client != nil && c.Client.Store != nil && c.Client.Store.ID != nil {
		return c.Client.Store.ID.ToNonAD()
	}
	return types.EmptyJID
}

func isOwnSender(c *CommandContext, sender types.JID) bool {
	me := selfJID(c)
	if me.IsEmpty() {
		return false
	}
	return sender.ToNonAD().String() == me.String() || sender.ToNonAD().User == me.User
}

func editToDecoy(cli *whatsmeow.Client, chat types.JID, id string) {
	if cli == nil || id == "" {
		return
	}
	edit := cli.BuildEdit(chat, id, &waProto.Message{Conversation: proto.String(vanishDecoy)})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = cli.SendMessage(ctx, chat, edit)
}

// recordSelfVanish writes an audit row for a message the bot itself revoked.
// The bot never receives its own revoke frame back, so without this the
// deleted-message log and /digest stay empty for self-vanished messages.
func recordSelfVanish(c *CommandContext, msgID, text string) {
	if store.GlobalPersistent == nil || msgID == "" {
		return
	}
	sender := c.SenderJID.String()
	if me := selfJID(c); !me.IsEmpty() {
		sender = me.String()
	}
	chatName := c.ChatJID.String()
	if store.GlobalStore != nil {
		if n := store.GlobalStore.GetContact(c.ChatJID.String()); n != "" {
			chatName = n
		}
	}
	store.GlobalPersistent.RecordDeleted(store.DeletedMessageAudit{
		ID:         msgID,
		ChatJID:    c.ChatJID.String(),
		ChatName:   chatName,
		SenderJID:  sender,
		SenderName: "You (vanished by PrismX)",
		PushName:   "You (vanished by PrismX)",
		Text:       text,
		DeletedAt:  time.Now(),
	})
}

// quotedText pulls the text of the message being replied to.
func quotedText(c *CommandContext) string {
	if c.RawMsg == nil || c.RawMsg.Message == nil {
		return ""
	}
	if ext := c.RawMsg.Message.GetExtendedTextMessage(); ext != nil {
		if q := ext.GetContextInfo().GetQuotedMessage(); q != nil {
			if t := q.GetConversation(); t != "" {
				return t
			}
			if t := q.GetExtendedTextMessage().GetText(); t != "" {
				return t
			}
			if q.GetImageMessage() != nil {
				return "[image]"
			}
			if q.GetVideoMessage() != nil {
				return "[video]"
			}
			if q.GetAudioMessage() != nil {
				return "[audio]"
			}
			if q.GetDocumentMessage() != nil {
				return "[document]"
			}
		}
	}
	return ""
}

func revokeMessage(cli *whatsmeow.Client, chat, sender types.JID, id string) {
	if cli == nil || id == "" {
		return
	}
	rev := cli.BuildRevoke(chat, sender, id)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = cli.SendMessage(ctx, chat, rev)
}

func handleVanish(c *CommandContext) (bool, error) {
	if c.Client == nil {
		return true, nil
	}

	fields := strings.SplitN(strings.TrimSpace(c.RawText), " ", 2)
	arg := ""
	if len(fields) > 1 {
		arg = strings.TrimSpace(fields[1])
	}

	// Fresh message: /vanish <text> → send, decoy, revoke.
	if arg != "" {
		cli := c.Client
		chat := c.ChatJID
		go func() {
			resp, err := cli.SendMessage(context.Background(), chat, &waProto.Message{Conversation: proto.String(arg)})
			if err != nil || resp.ID == "" {
				return
			}
			time.Sleep(700 * time.Millisecond)
			editToDecoy(cli, chat, resp.ID)
			time.Sleep(400 * time.Millisecond)
			revokeMessage(cli, chat, types.EmptyJID, resp.ID)
			recordSelfVanish(c, resp.ID, arg)
		}()
		_ = c.React("🫥")
		return true, nil
	}

	id, sender, ok := quotedTarget(c)
	if !ok {
		return true, c.ReplyText("*Vanish*\nReply to one of your messages with `/vanish`,\nor run `/vanish <text>` to send-and-vanish.")
	}

	if isOwnSender(c, sender) {
		orig := quotedText(c)
		editToDecoy(c.Client, c.ChatJID, id)
		time.Sleep(400 * time.Millisecond)
		revokeMessage(c.Client, c.ChatJID, types.EmptyJID, id)
		recordSelfVanish(c, id, orig)
		_ = c.React("🫥")
		return true, nil
	}

	if c.IsSenderOwner() {
		revokeMessage(c.Client, c.ChatJID, sender, id)
		_ = c.React("🫥")
		return true, nil
	}

	return true, c.ReplyText("Only your own messages can be vanished.")
}

func handleGhost(c *CommandContext) (bool, error) {
	if c.Client == nil {
		return true, nil
	}

	fields := strings.SplitN(strings.TrimSpace(c.RawText), " ", 3)
	secs := 10
	text := ""

	if len(fields) >= 3 {
		if n, err := strconv.Atoi(fields[1]); err == nil && n > 0 {
			secs = n
			text = strings.TrimSpace(fields[2])
		}
	}
	if text == "" && len(fields) == 2 {
		text = strings.TrimSpace(fields[1])
	}
	if text == "" {
		return true, c.ReplyText("*Ghost*\nUsage: `/ghost <seconds> <text>`\nExample: `/ghost 15 this disappears in 15 seconds`")
	}
	if secs > 3600 {
		secs = 3600
	}

	cli := c.Client
	chat := c.ChatJID
	go func() {
		resp, err := cli.SendMessage(context.Background(), chat, &waProto.Message{Conversation: proto.String(text)})
		if err != nil || resp.ID == "" {
			return
		}
		time.Sleep(time.Duration(secs) * time.Second)
		editToDecoy(cli, chat, resp.ID)
		time.Sleep(400 * time.Millisecond)
		revokeMessage(cli, chat, types.EmptyJID, resp.ID)
		recordSelfVanish(c, resp.ID, text)
	}()

	_ = c.React("⏱️")
	return true, nil
}

func handleShred(c *CommandContext) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}
	if priv.Client == nil || store.GlobalPersistent == nil {
		return true, nil
	}

	targetChat := priv.EffectiveTargetChat()
	fields := strings.Fields(strings.TrimSpace(c.RawText))
	n := 5
	if len(fields) > 1 {
		if v, err := strconv.Atoi(fields[1]); err == nil && v > 0 {
			n = v
		}
	}
	if n > 50 {
		n = 50
	}

	records := store.GlobalPersistent.GetRecentChatHistoryPersistent(targetChat.String(), 200, c.MsgID)
	count := 0
	for i := len(records) - 1; i >= 0 && count < n; i-- {
		rec := records[i]
		if rec == nil || !rec.IsFromMe || rec.ID == "" || rec.ID == c.MsgID {
			continue
		}
		// Edit-to-decoy before revoking so stock PrismWA's anti-delete cache is overwritten.
		editToDecoy(priv.Client, targetChat, rec.ID)
		time.Sleep(200 * time.Millisecond)
		revokeMessage(priv.Client, targetChat, types.EmptyJID, rec.ID)
		recordSelfVanish(&CommandContext{Client: priv.Client, ChatJID: targetChat, SenderJID: priv.SenderJID}, rec.ID, rec.Text)
		count++
		time.Sleep(250 * time.Millisecond)
	}

	return true, priv.ReplyText(fmt.Sprintf("🗑️ Shredded *%d* of your recent messages (decoy-edited first).", count))
}
