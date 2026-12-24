package commands

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types"
	"google.golang.org/protobuf/proto"

	"whatsapp-bot/pkg/store"
)

// -----------------------------------------------------------------------------
// /undo — Delete/revoke PrismX's own sent menu, status, digest & command
// replies (and clear the active menu session + bound target chat).
//
//   /undo            revoke tracked PrismX messages in self-chat (+ bound target)
//   /undo last [n]   revoke the last n PrismX messages (default 1)
//   /undo all        revoke every tracked PrismX message across self + target
//
// Strictly deletes ONLY the bot's own messages (never someone else's messages).
// -----------------------------------------------------------------------------

type trackedBotMsg struct {
	ChatJID types.JID
	MsgID   string
	At      time.Time
}

const maxTrackedBotMsgs = 200

var (
	undoMu         sync.Mutex
	trackedBotMsgs = make([]trackedBotMsg, 0, maxTrackedBotMsgs)
)

func recordBotSent(chat types.JID, msgID string) {
	if msgID == "" || chat.IsEmpty() {
		return
	}
	undoMu.Lock()
	defer undoMu.Unlock()
	for i := len(trackedBotMsgs) - 1; i >= 0; i-- {
		if trackedBotMsgs[i].MsgID == msgID {
			return
		}
	}
	trackedBotMsgs = append(trackedBotMsgs, trackedBotMsg{
		ChatJID: chat,
		MsgID:   msgID,
		At:      time.Now(),
	})
	if len(trackedBotMsgs) > maxTrackedBotMsgs {
		trackedBotMsgs = trackedBotMsgs[len(trackedBotMsgs)-maxTrackedBotMsgs:]
	}
}

func clearMenuSession(chat string) {
	menuMu.Lock()
	delete(menuSessions, chat)
	menuMu.Unlock()
}

func collectUndoTargets(selfChat, targetChat types.JID, maxCount int, allChats bool) []trackedBotMsg {
	seen := make(map[string]bool)
	out := make([]trackedBotMsg, 0, 32)

	add := func(chat types.JID, id string) {
		if id == "" || chat.IsEmpty() || seen[id] {
			return
		}
		if maxCount > 0 && len(out) >= maxCount {
			return
		}
		seen[id] = true
		out = append(out, trackedBotMsg{ChatJID: chat, MsgID: id})
	}

	inScope := func(chat types.JID) bool {
		if allChats {
			return true
		}
		if !selfChat.IsEmpty() && chat.ToNonAD().String() == selfChat.ToNonAD().String() {
			return true
		}
		if !targetChat.IsEmpty() && chat.ToNonAD().String() == targetChat.ToNonAD().String() {
			return true
		}
		return false
	}

	// 1. In-memory tracker (newest first) — captures all interactive cards & replies
	undoMu.Lock()
	for i := len(trackedBotMsgs) - 1; i >= 0; i-- {
		m := trackedBotMsgs[i]
		if inScope(m.ChatJID) {
			add(m.ChatJID, m.MsgID)
		}
	}
	undoMu.Unlock()

	// 2. Persistent SQLite bot messages (covers messages sent before a restart)
	if store.GlobalPersistent != nil && (maxCount <= 0 || len(out) < maxCount) {
		limit := 100
		if maxCount > 0 {
			limit = maxCount
		}
		for _, ch := range []types.JID{selfChat, targetChat} {
			if ch.IsEmpty() {
				continue
			}
			for _, id := range store.GlobalPersistent.GetBotMessagesForChat(ch.String(), limit) {
				add(ch, id)
			}
		}
	}

	return out
}

func pruneTrackedMsgs(revoked map[string]bool) {
	undoMu.Lock()
	kept := trackedBotMsgs[:0]
	for _, m := range trackedBotMsgs {
		if !revoked[m.MsgID] {
			kept = append(kept, m)
		}
	}
	trackedBotMsgs = kept
	undoMu.Unlock()
}

func RegisterUndoCommands(r *CommandRegistry) {
	for _, p := range []string{"/undo", "!undo", "/clear", "!clear"} {
		r.RegisterPrefix(p, handleUndo)
	}
}

func handleUndo(c *CommandContext) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}
	if priv.Client == nil {
		return true, nil
	}

	fields := strings.Fields(strings.ToLower(strings.TrimSpace(c.RawText)))
	maxCount := 100
	allChats := false
	if len(fields) >= 2 {
		switch fields[1] {
		case "last":
			maxCount = 1
			if len(fields) >= 3 {
				if n, err := strconv.Atoi(fields[2]); err == nil && n > 0 && n <= 100 {
					maxCount = n
				}
			}
		case "all":
			maxCount = 200
			allChats = true
		default:
			if n, err := strconv.Atoi(fields[1]); err == nil && n > 0 && n <= 100 {
				maxCount = n
			}
		}
	}

	selfChat := priv.ChatJID
	targetChat := priv.EffectiveTargetChat()
	targets := collectUndoTargets(selfChat, targetChat, maxCount, allChats)

	revokedIDs := make([]string, 0, len(targets))
	revokedSet := make(map[string]bool, len(targets))
	for _, m := range targets {
		rev := priv.Client.BuildRevoke(m.ChatJID, types.EmptyJID, m.MsgID)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err := priv.Client.SendMessage(ctx, m.ChatJID, rev)
		cancel()
		if err == nil {
			revokedIDs = append(revokedIDs, m.MsgID)
			revokedSet[m.MsgID] = true
		}
		time.Sleep(120 * time.Millisecond)
	}

	if len(revokedIDs) > 0 {
		pruneTrackedMsgs(revokedSet)
		if store.GlobalPersistent != nil {
			store.GlobalPersistent.RemoveChatMessages(revokedIDs)
		}
	}

	// Reset active menu session and clear bound target chat on full undo.
	if len(fields) < 2 || fields[1] != "last" {
		clearMenuSession(selfChat.String())
	}

	msg := fmt.Sprintf("🧹 Undid *%d* PrismX message(s) and cleared the menu session.", len(revokedIDs))
	if len(revokedIDs) == 0 {
		msg = "🧹 Nothing to undo — no recent PrismX messages found."
	}

	// Send brief confirmation privately and auto-delete it after 4s so self-chat stays clean.
	resp, err := priv.Client.SendMessage(context.Background(), selfChat, &waProto.Message{
		Conversation: proto.String(msg),
	})
	if err == nil && resp.ID != "" {
		cli := priv.Client
		id := resp.ID
		go func() {
			time.Sleep(4 * time.Second)
			rev := cli.BuildRevoke(selfChat, types.EmptyJID, id)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = cli.SendMessage(ctx, selfChat, rev)
		}()
	}
	return true, nil
}
