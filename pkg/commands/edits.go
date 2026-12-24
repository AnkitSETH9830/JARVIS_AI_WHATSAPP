package commands

import (
	"fmt"
	"strings"

	"whatsapp-bot/pkg/store"
)

// -----------------------------------------------------------------------------
// /edited (/edits) — Inspect Before / After edited messages privately.
//
//   /edited          show edited messages for the target chat (or all if self)
//   /edited all      show recent edited messages across every chat/group
//   /edited clear    clear the stored edited-message log (owner only)
// -----------------------------------------------------------------------------

func RegisterEditCommands(r *CommandRegistry) {
	for _, p := range []string{"/edited", "!edited", "/edits", "!edits"} {
		r.RegisterPrefix(p, handleEditedLog)
	}
}

func formatEditedList(title string, items []store.EditedMessageAudit) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("✏️ *%s*\n\n", title))
	for i, it := range items {
		who := it.SenderName
		if who == "" {
			who = strings.Split(it.SenderJID, "@")[0]
		}
		chat := it.ChatName
		if chat == "" {
			chat = strings.Split(it.ChatJID, "@")[0]
		}
		before := it.BeforeText
		if before == "" {
			before = "[empty]"
		}
		after := it.AfterText
		if after == "" {
			after = "[empty]"
		}
		sb.WriteString(fmt.Sprintf("*#%d* • *%s* in *%s* `(%s)`\n", i+1, who, chat, it.EditedAt.Format("03:04 PM")))
		sb.WriteString(fmt.Sprintf("• *Before:* %s\n", before))
		sb.WriteString(fmt.Sprintf("• *After:* %s\n\n", after))
	}
	sb.WriteString("Use `/edited all` for all chats · `/edited clear` to wipe log.")
	return sb.String()
}

func handleEditedLog(c *CommandContext) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}

	fields := strings.Fields(strings.ToLower(strings.TrimSpace(c.RawText)))
	sub := ""
	if len(fields) > 1 {
		sub = fields[1]
	}

	if sub == "clear" || sub == "del" {
		store.ClearEditedMessages()
		return true, priv.ReplyText("🗑️ Cleared all stored edited-message records.")
	}

	target := priv.EffectiveTargetChat()
	showAll := sub == "all" || target.IsEmpty() || priv.IsSelfChat(target)

	var items []store.EditedMessageAudit
	title := "Edited Messages · All Chats"
	if showAll {
		items = store.GetEditedMessages(15)
	} else {
		items = store.GetEditedMessagesForChat(target.String(), 15)
		label := targetLabel(priv)
		if label == "" {
			label = target.User
		}
		title = "Edited Messages · " + label
	}

	if len(items) == 0 {
		msg := "📭 No edited messages captured yet."
		if !showAll {
			msg = "📭 No edited messages captured for this chat yet.\nTry `/edited all` to view edits across all chats."
		}
		return true, priv.ReplyQuickButtons("Edited Log", msg, "Private · Edit Shield ON", []QuickButton{
			{ID: interactiveIDPrefix + "cmd:edited_all", Title: "All Chats"},
			{ID: interactiveIDPrefix + "home", Title: "Main Menu"},
		}, msg)
	}

	text := formatEditedList(title, items)
	return true, priv.ReplyQuickButtons("Edited Log", text, "Private · Edit Shield ON", []QuickButton{
		{ID: interactiveIDPrefix + "cmd:edited_all", Title: "All Chats"},
		{ID: interactiveIDPrefix + "home", Title: "Main Menu"},
	}, text)
}
