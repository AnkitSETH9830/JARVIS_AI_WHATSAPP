package whatsapp

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/polymorfa/hypermeow"
	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"

	"whatsapp-bot/pkg/commands"
	"whatsapp-bot/pkg/config"
	"whatsapp-bot/pkg/pool"
	"whatsapp-bot/pkg/store"
)

func truncateForLog(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 60 {
		return s[:57] + "..."
	}
	return s
}

func (w *WhatsAppService) RegisterEventHandler(registry *commands.CommandRegistry) {
	w.Client.AddEventHandler(func(rawEvt interface{}) {
		switch evt := rawEvt.(type) {
		case *events.Connected:
			w.SetConnectionState("open")
			emitEventLog("SUCCESS", "[WA] Connected and synchronized")
			fmt.Println("WhatsApp connected and synchronized.")

		case *events.Disconnected:
			// Rely on hypermeow's built-in auto-reconnect to avoid racing duplicate Connect() calls.
			w.SetConnectionState("disconnected")
			emitEventLog("WARN", "[WA] Disconnected — waiting for auto-reconnect")
			fmt.Println("Disconnected from WhatsApp. Waiting for auto-reconnect...")

		case *events.LoggedOut:
			w.SetConnectionState("logged_out")
			emitEventLog("ERROR", "[WA] Session logged out")
			fmt.Println("WhatsApp session logged out.")

		case *events.GroupInfo:
			if len(evt.Join) > 0 {
				joins := make([]string, len(evt.Join))
				for i, j := range evt.Join {
					joins[i] = j.String()
				}
				commands.TriggerGroupWelcome(w.Client, evt.JID, joins)
			}

		case *events.OfflineSyncPreview:
			w.SetCatchingUp(true)
			fmt.Printf("Syncing %d offline messages from WhatsApp...\n", evt.Messages)

		case *events.OfflineSyncCompleted:
			w.SetCatchingUp(false)
			fmt.Println("Offline sync completed. Live message processing active.")

		case *events.Message:
			w.handleIncomingMessage(evt, registry)
		}
	})
}

func (w *WhatsAppService) handleIncomingMessage(evt *events.Message, registry *commands.CommandRegistry) {
	// 1. Check for Revoke (Anti-Delete) FIRST before any IsFromMe filtering!
	if isRevokeMessage(evt) {
		w.handleAntiDelete(evt)
		return
	}

	// 1b. Edit shield: never let a MESSAGE_EDIT frame overwrite the cached original.
	if isEditMessage(evt) {
		w.handleEditShield(evt)
		return
	}

	chatJID := evt.Info.Chat
	senderJID := evt.Info.Sender
	msgID := evt.Info.ID
	isGroup := evt.Info.IsGroup
	pushName := evt.Info.PushName

	// Update contact cache
	if pushName != "" {
		store.GlobalStore.SetContact(senderJID.String(), pushName)
		if !isGroup {
			store.GlobalStore.SetContact(chatJID.String(), pushName)
		}
	}

	// 2. Ignore messages sent before bot started or delayed backlog messages.
	// Allow fresh explicit triggers (<= 90s old) arriving during a brief OfflineSync
	// reconnect so commands sent during a Wi-Fi/5G handoff still run.
	if !evt.Info.Timestamp.IsZero() {
		if evt.Info.Timestamp.Before(w.GetStartTime()) || time.Since(evt.Info.Timestamp) > 2*time.Minute {
			return
		}
	}
	if w.IsCatchingUp() {
		previewText, _ := extractMessageInfo(evt)
		freshTrigger := evt.Info.IsFromMe &&
			(strings.HasPrefix(previewText, "/") || strings.HasPrefix(previewText, "!") || commands.IsInteractiveSelection(previewText) ||
				(commands.IsMediaSearchReply(previewText) && commands.HasPendingMediaSearch(chatJID.String(), senderJID.String()))) &&
			!evt.Info.Timestamp.IsZero() && time.Since(evt.Info.Timestamp) <= 60*time.Second
		if !freshTrigger {
			return
		}
	}

	// 3. Muted users filter (auto-delete message and drop if user is muted in this group)
	altJID := ""
	if !evt.Info.SenderAlt.IsEmpty() {
		altJID = evt.Info.SenderAlt.String()
	}
	if isGroup && commands.IsUserMuted(chatJID.String(), senderJID.String(), altJID) {
		if w.Client != nil {
			revokeMsg := w.Client.BuildRevoke(chatJID, senderJID, msgID)
			_, _ = w.Client.SendMessage(context.Background(), chatJID, revokeMsg)
		}
		return
	}

	rawText, mediaType := extractMessageInfo(evt)
	lowerText := strings.ToLower(rawText)

	isTrigger := strings.HasPrefix(rawText, "!") ||
		strings.HasPrefix(rawText, "/") ||
		commands.IsInteractiveSelection(rawText) ||
		strings.HasPrefix(lowerText, "@prism") ||
		strings.HasPrefix(lowerText, "@bot") ||
		strings.Contains(lowerText, "@prism") ||
		strings.Contains(lowerText, "@bot")

	if w.Client != nil && w.Client.Store != nil && w.Client.Store.ID != nil {
		botUser := w.Client.Store.ID.ToNonAD().User
		if botUser != "" && (strings.HasPrefix(lowerText, "@"+botUser) || strings.Contains(lowerText, "@"+botUser)) {
			isTrigger = true
		}
	}

	// 4. Pre-cache media locally (for anti-delete & view-once recovery).
	// For incoming view-once photos/videos/audio from others, download once,
	// save locally, and silently forward a copy ONLY to owner's self-chat.
	voImg, voVid, voAud, isVO := unwrapViewOnce(evt.Message)
	if isVO && !evt.Info.IsFromMe {
		w.forwardViewOncePrivately(evt, msgID, voImg, voVid, voAud)
	} else if mediaType != "" {
		_ = w.saveMediaLocally(evt, msgID)
	}

	// 5. Cache message for Anti-Delete & View-Once interceptor
	cached := &store.CachedMessage{
		ID:        msgID,
		ChatJID:   chatJID,
		SenderJID: senderJID,
		PushName:  pushName,
		Text:      rawText,
		MediaType: mediaType,
		Timestamp: evt.Info.Timestamp,
		Raw:       evt,
	}
	store.GlobalStore.Put(cached)

	// Persist chat message for Persona style ("self") and message history across restarts
	if store.GlobalPersistent != nil && (rawText != "" || mediaType != "") {
		isBot := store.IsBotMessage(msgID)
		ts := evt.Info.Timestamp
		if ts.IsZero() {
			ts = time.Now()
		}
		_ = store.SaveChatMessage(&store.ChatMessageRecord{
			ID:         msgID,
			ChatJID:    chatJID.String(),
			SenderJID:  senderJID.String(),
			SenderName: pushName,
			Text:       rawText,
			IsFromMe:   evt.Info.IsFromMe,
			IsBot:      isBot,
			Timestamp:  ts,
		})
	}

	// A bare number is a valid trigger while a /start deck session is open.
	if !isTrigger && commands.IsMenuSelection(rawText) && commands.HasActiveMenuSession(chatJID.String()) {
		isTrigger = true
	}

	// "Play 1", "play 3", "video 2", or bare "1"-"5" are valid triggers during an active media search.
	if !isTrigger && commands.IsMediaSearchReply(rawText) && commands.HasPendingMediaSearch(chatJID.String(), senderJID.String()) {
		isTrigger = true
	}

	// Don't execute commands from self unless it's an explicit trigger
	if evt.Info.IsFromMe && !isTrigger {
		return
	}

	// 6. Track message activity stats
	commands.TrackMessageStats(chatJID.String(), senderJID.String())

	// 7. Drop silent processing if sleeping and not a wake command
	if store.GlobalStore.IsSleeping() {
		trimmed := strings.ToLower(strings.TrimSpace(rawText))
		if trimmed != "!wake" {
			return
		}
	} else {
		store.GlobalStore.TouchActivity()
	}

	// 7. Submit to Concurrent Worker Pool
	taskID := "msg-" + msgID + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	pool.GlobalPool.Submit(pool.Task{
		ID: taskID,
		Exec: func(ctx context.Context) error {
			cmdCtx := &commands.CommandContext{
				Client:    w.Client,
				ChatJID:   chatJID,
				SenderJID: senderJID,
				IsGroup:   isGroup,
				RawText:   rawText,
				MsgID:     msgID,
				RawMsg:    evt,
				Ctx:       ctx,
			}

			// Handle registered prefix commands
			handled, err := registry.Dispatch(cmdCtx)
			if handled {
				log.Printf("[CMD] chat=%s handled %q err=%v", chatJID.String(), truncateForLog(rawText), err)
				if err != nil {
					emitEventLog("ERROR", fmt.Sprintf("[CMD] %s failed: %v", truncateForLog(rawText), err))
					fmt.Printf("Command error [%s]: %v\n", rawText, err)
				}
				return err
			}

			// Route to AI conversation if explicitly tagged/mentioned, or if AutoReplyDMs is enabled for private chats
			if isBotMentioned(evt, w.Client, lowerText) || (!isGroup && config.AppConfig.AutoReplyDMs) {
				handled, err = commands.HandleAIChat(cmdCtx)
				if handled {
					return err
				}
			}

			// Auto-Reply triggers check
			if w.checkAutoReply(cmdCtx, rawText) {
				return nil
			}

			return nil
		},
	})
}

var mediaDirOnce sync.Once

// unwrapViewOnce extracts media from ViewOnceMessage, ViewOnceMessageV2,
// ViewOnceMessageV2Extension (used for view-once voice notes), or direct
// ViewOnce: true flags on ImageMessage / VideoMessage / AudioMessage.
func unwrapViewOnce(msg *waProto.Message) (img *waProto.ImageMessage, vid *waProto.VideoMessage, aud *waProto.AudioMessage, isVO bool) {
	if msg == nil {
		return nil, nil, nil, false
	}
	checkInner := func(inner *waProto.Message) bool {
		if inner == nil {
			return false
		}
		i := inner.GetImageMessage()
		v := inner.GetVideoMessage()
		a := inner.GetAudioMessage()
		if i != nil || v != nil || a != nil {
			img, vid, aud = i, v, a
			return true
		}
		return false
	}
	if vo := msg.GetViewOnceMessage(); vo != nil && checkInner(vo.GetMessage()) {
		return img, vid, aud, true
	}
	if vo2 := msg.GetViewOnceMessageV2(); vo2 != nil && checkInner(vo2.GetMessage()) {
		return img, vid, aud, true
	}
	if voExt := msg.GetViewOnceMessageV2Extension(); voExt != nil && checkInner(voExt.GetMessage()) {
		return img, vid, aud, true
	}
	if i := msg.GetImageMessage(); i != nil && i.GetViewOnce() {
		return i, nil, nil, true
	}
	if v := msg.GetVideoMessage(); v != nil && v.GetViewOnce() {
		return nil, v, nil, true
	}
	if a := msg.GetAudioMessage(); a != nil && a.GetViewOnce() {
		return nil, nil, a, true
	}
	return nil, nil, nil, false
}

func (w *WhatsAppService) forwardViewOncePrivately(
	evt *events.Message,
	msgID string,
	img *waProto.ImageMessage,
	vid *waProto.VideoMessage,
	aud *waProto.AudioMessage,
) {
	if w.Client == nil || w.Client.Store == nil {
		return
	}
	destChat := evt.Info.Chat
	if !w.Client.Store.LID.IsEmpty() {
		destChat = w.Client.Store.LID.ToNonAD()
	} else if w.Client.Store.ID != nil {
		destChat = w.Client.Store.ID.ToNonAD()
	} else {
		return
	}

	var target whatsmeow.DownloadableMessage
	var ext, kind, caption string
	switch {
	case img != nil:
		target, ext, kind, caption = img, ".jpg", "Photo", img.GetCaption()
	case vid != nil:
		target, ext, kind, caption = vid, ".mp4", "Video", vid.GetCaption()
	case aud != nil:
		target, ext, kind = aud, extForAudioMime(aud.GetMimetype()), "Voice Note / Audio"
	default:
		return
	}

	chatJID := evt.Info.Chat.String()
	chatName := store.GlobalStore.GetContact(chatJID)
	senderName := evt.Info.PushName
	if senderName == "" {
		senderName = evt.Info.Sender.User
	}
	senderUser := evt.Info.Sender.User

	mediaDirOnce.Do(func() {
		_ = os.MkdirAll(filepath.Join("data", "media"), 0755)
	})
	destPath := filepath.Join("data", "media", "msg_"+msgID+ext)

	go func() {
		if evt.Info.IsGroup && (chatName == "" || chatName == chatJID) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if info, err := w.Client.GetGroupInfo(ctx, evt.Info.Chat); err == nil && info != nil && strings.TrimSpace(info.Name) != "" {
				chatName = strings.TrimSpace(info.Name)
				store.GlobalStore.SetContact(chatJID, chatName)
			}
			cancel()
		}
		if chatName == "" {
			chatName = strings.Split(chatJID, "@")[0]
		}

		dlCtx, dlCancel := context.WithTimeout(context.Background(), 30*time.Second)
		data, err := w.Client.Download(dlCtx, target)
		dlCancel()
		if err != nil || len(data) == 0 {
			emitEventLog("WARN", fmt.Sprintf("[View-Once] download failed for %s from %s: %v", kind, senderName, err))
			return
		}
		_ = os.WriteFile(destPath, data, 0644)

		label := fmt.Sprintf("*[View-Once Captured]*\n• Chat: *%s*\n• From: *%s* (+%s)\n• Type: *%s*", chatName, senderName, senderUser, kind)
		if caption != "" {
			label += "\n• Caption: " + caption
		}

		upCtx, upCancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer upCancel()

		switch {
		case img != nil:
			up, upErr := w.Client.Upload(upCtx, data, whatsmeow.MediaImage)
			if upErr != nil {
				return
			}
			mime := img.GetMimetype()
			if mime == "" {
				mime = "image/jpeg"
			}
			_, _ = w.Client.SendMessage(upCtx, destChat, &waProto.Message{
				ImageMessage: &waProto.ImageMessage{
					URL:           proto.String(up.URL),
					DirectPath:    proto.String(up.DirectPath),
					MediaKey:      up.MediaKey,
					Mimetype:      proto.String(mime),
					FileEncSHA256: up.FileEncSHA256,
					FileSHA256:    up.FileSHA256,
					FileLength:    proto.Uint64(uint64(len(data))),
					Caption:       proto.String(label),
				},
			})
		case vid != nil:
			up, upErr := w.Client.Upload(upCtx, data, whatsmeow.MediaVideo)
			if upErr != nil {
				return
			}
			mime := vid.GetMimetype()
			if mime == "" {
				mime = "video/mp4"
			}
			_, _ = w.Client.SendMessage(upCtx, destChat, &waProto.Message{
				VideoMessage: &waProto.VideoMessage{
					URL:           proto.String(up.URL),
					DirectPath:    proto.String(up.DirectPath),
					MediaKey:      up.MediaKey,
					Mimetype:      proto.String(mime),
					FileEncSHA256: up.FileEncSHA256,
					FileSHA256:    up.FileSHA256,
					FileLength:    proto.Uint64(uint64(len(data))),
					Caption:       proto.String(label),
				},
			})
		case aud != nil:
			_, _ = w.Client.SendMessage(upCtx, destChat, &waProto.Message{Conversation: proto.String(label)})
			up, upErr := w.Client.Upload(upCtx, data, whatsmeow.MediaAudio)
			if upErr != nil {
				return
			}
			mime := aud.GetMimetype()
			if mime == "" {
				mime = audioMimeForExt(ext)
			}
			audMsg := &waProto.AudioMessage{
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				Mimetype:      proto.String(mime),
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(uint64(len(data))),
				PTT:           proto.Bool(aud.GetPTT()),
			}
			if secs := aud.GetSeconds(); secs > 0 {
				audMsg.Seconds = proto.Uint32(secs)
			}
			_, _ = w.Client.SendMessage(upCtx, destChat, &waProto.Message{AudioMessage: audMsg})
		}
		emitEventLog("INFO", fmt.Sprintf("[View-Once] privately saved %s from %s in %s", kind, senderName, chatName))
	}()
}

func (w *WhatsAppService) saveMediaLocally(evt *events.Message, msgID string) string {
	if evt.Message == nil || w.Client == nil {
		return ""
	}

	var target whatsmeow.DownloadableMessage
	var ext string

	if voImg, voVid, voAud, isVO := unwrapViewOnce(evt.Message); isVO {
		if voImg != nil {
			target = voImg
			ext = ".jpg"
		} else if voVid != nil {
			target = voVid
			ext = ".mp4"
		} else if voAud != nil {
			target = voAud
			ext = extForAudioMime(voAud.GetMimetype())
		}
	} else if img := evt.Message.GetImageMessage(); img != nil {
		target = img
		ext = ".jpg"
	} else if vid := evt.Message.GetVideoMessage(); vid != nil {
		target = vid
		ext = ".mp4"
	} else if aud := evt.Message.GetAudioMessage(); aud != nil {
		target = aud
		ext = extForAudioMime(aud.GetMimetype())
	} else if stk := evt.Message.GetStickerMessage(); stk != nil {
		target = stk
		ext = ".webp"
	}

	if target == nil {
		return ""
	}

	mediaDirOnce.Do(func() {
		_ = os.MkdirAll(filepath.Join("data", "media"), 0755)
	})
	destPath := filepath.Join("data", "media", "msg_"+msgID+ext)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := w.Client.Download(ctx, target)
		if err == nil && len(data) > 0 {
			_ = os.WriteFile(destPath, data, 0644)
		}
	}()

	return destPath
}

func isBotMentioned(evt *events.Message, cli *whatsmeow.Client, lowerText string) bool {
	if evt.Message == nil {
		return false
	}

	var ctxInfo *waProto.ContextInfo
	if ext := evt.Message.GetExtendedTextMessage(); ext != nil {
		ctxInfo = ext.GetContextInfo()
	}

	botJID := ""
	botUser := ""
	if cli != nil && cli.Store != nil && cli.Store.ID != nil {
		botJID = cli.Store.ID.ToNonAD().String()
		botUser = cli.Store.ID.ToNonAD().User
	}

	if ctxInfo != nil && botJID != "" {
		for _, m := range ctxInfo.GetMentionedJID() {
			if m == botJID || strings.HasPrefix(m, botUser+"@") {
				return true
			}
		}
	}

	if lowerText == "" {
		text := extractMessageText(evt)
		lowerText = strings.ToLower(text)
	}

	if strings.Contains(lowerText, "@prism") || strings.Contains(lowerText, "@bot") {
		return true
	}
	if botUser != "" && strings.Contains(lowerText, "@"+botUser) {
		return true
	}

	return false
}

func formatPrivateAntiDeleteAlert(chatName, senderName, senderUser, text string, isGroup bool, editTrail []string) string {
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
	sb.WriteString("*[Deleted Message Intercepted]*\n")
	sb.WriteString(fmt.Sprintf("• %s: *%s*\n", kind, chatLabel))
	sb.WriteString(fmt.Sprintf("• Sender: *%s*\n", who))
	sb.WriteString(fmt.Sprintf("• Original:\n\"%s\"", text))
	if len(editTrail) > 0 {
		sb.WriteString("\n• Edit trail:")
		for i, ed := range editTrail {
			sb.WriteString(fmt.Sprintf("\n  %d) \"%s\"", i+1, ed))
		}
	}
	return sb.String()
}

func (w *WhatsAppService) handleAntiDelete(evt *events.Message) {
	protoMsg := evt.Message.GetProtocolMessage()
	if protoMsg == nil {
		return
	}

	deletedKey := protoMsg.GetKey()
	if deletedKey == nil || deletedKey.GetID() == "" {
		return
	}

	targetID := deletedKey.GetID()
	originalMsg, found := store.GlobalStore.Get(targetID)
	chatJID := evt.Info.Chat.String()

	senderJID := evt.Info.Sender.String()
	senderName := evt.Info.PushName
	if senderName == "" {
		senderName = store.GlobalStore.GetContact(senderJID)
	}
	if senderName == "" {
		senderName = strings.Split(senderJID, "@")[0]
	}

	chatName := store.GlobalStore.GetContact(chatJID)
	if chatName == "" && evt.Info.IsGroup && w.Client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if info, err := w.Client.GetGroupInfo(ctx, evt.Info.Chat); err == nil && info != nil && strings.TrimSpace(info.Name) != "" {
			chatName = strings.TrimSpace(info.Name)
			store.GlobalStore.SetContact(chatJID, chatName)
		}
		cancel()
	}
	if chatName == "" {
		chatName = strings.Split(chatJID, "@")[0]
	}

	localFilePath := ""
	// Check if pre-cached media exists on disk
	for _, ext := range []string{".jpg", ".mp4", ".ogg", ".opus", ".m4a", ".mp3", ".webp"} {
		checkPath := filepath.Join("data", "media", fmt.Sprintf("msg_%s%s", targetID, ext))
		if _, err := os.Stat(checkPath); err == nil {
			localFilePath = checkPath
			break
		}
	}

	audit := store.DeletedMessageAudit{
		ID:            targetID,
		ChatJID:       chatJID,
		ChatName:      chatName,
		SenderJID:     senderJID,
		SenderName:    senderName,
		PushName:      evt.Info.PushName,
		Text:          "[Message deleted]",
		LocalFilePath: localFilePath,
		DeletedAt:     time.Now(),
	}

	var editTrail []string
	senderUser := evt.Info.Sender.User
	if found {
		audit.SenderJID = originalMsg.SenderJID.String()
		senderUser = originalMsg.SenderJID.User
		if originalMsg.PushName != "" {
			audit.PushName = originalMsg.PushName
			audit.SenderName = originalMsg.PushName
		}
		if originalMsg.Text != "" {
			audit.Text = originalMsg.Text
		}
		if originalMsg.MediaType != "" {
			audit.MediaType = originalMsg.MediaType
		}
		editTrail = originalMsg.EditTrail
	}

	if store.GlobalPersistent != nil {
		store.GlobalPersistent.RecordDeleted(audit)
	}
	emitEventLog("WARN", fmt.Sprintf("[Anti-Delete] captured delete in %s from %s", chatName, audit.SenderName))

	// Hidden mode: deliver anti-delete alerts and recovered media ONLY to the
	// owner's private "Message yourself" chat. Works even in announcement-only
	// communities and groups where the owner is not an admin, with zero leakage.
	if store.GlobalStore.IsAntiDeleteEnabled(chatJID) && found {
		destChat := evt.Info.Chat
		if w.Client != nil && w.Client.Store != nil {
			if !w.Client.Store.LID.IsEmpty() {
				destChat = w.Client.Store.LID.ToNonAD()
			} else if w.Client.Store.ID != nil {
				destChat = w.Client.Store.ID.ToNonAD()
			}
		}

		alert := formatPrivateAntiDeleteAlert(chatName, audit.SenderName, senderUser, audit.Text, evt.Info.IsGroup, editTrail)
		cmdCtx := &commands.CommandContext{
			Client:  w.Client,
			ChatJID: destChat,
			Ctx:     context.Background(),
		}
		_ = cmdCtx.SendText(alert)

		// If media file was recovered, upload and resend privately to owner self-chat
		if localFilePath != "" {
			mediaCaption := fmt.Sprintf("*[Recovered Deleted Media]*\n• Chat: %s\n• From: %s", chatName, audit.SenderName)
			go func() {
				data, err := os.ReadFile(localFilePath)
				if err != nil || len(data) == 0 {
					return
				}
				ext := strings.ToLower(filepath.Ext(localFilePath))
				switch ext {
				case ".jpg", ".jpeg", ".png":
					if up, upErr := w.Client.Upload(context.Background(), data, whatsmeow.MediaImage); upErr == nil {
						imgMsg := &waProto.Message{
							ImageMessage: &waProto.ImageMessage{
								URL:           proto.String(up.URL),
								DirectPath:    proto.String(up.DirectPath),
								MediaKey:      up.MediaKey,
								Mimetype:      proto.String("image/jpeg"),
								FileEncSHA256: up.FileEncSHA256,
								FileSHA256:    up.FileSHA256,
								FileLength:    proto.Uint64(uint64(len(data))),
								Caption:       proto.String(mediaCaption),
							},
						}
						_, _ = w.Client.SendMessage(context.Background(), destChat, imgMsg)
					}
				case ".mp4":
					if up, upErr := w.Client.Upload(context.Background(), data, whatsmeow.MediaVideo); upErr == nil {
						vidMsg := &waProto.Message{
							VideoMessage: &waProto.VideoMessage{
								URL:           proto.String(up.URL),
								DirectPath:    proto.String(up.DirectPath),
								MediaKey:      up.MediaKey,
								Mimetype:      proto.String("video/mp4"),
								FileEncSHA256: up.FileEncSHA256,
								FileSHA256:    up.FileSHA256,
								FileLength:    proto.Uint64(uint64(len(data))),
								Caption:       proto.String(mediaCaption),
							},
						}
						_, _ = w.Client.SendMessage(context.Background(), destChat, vidMsg)
					}
				case ".mp3", ".ogg", ".opus", ".m4a":
					if up, upErr := w.Client.Upload(context.Background(), data, whatsmeow.MediaAudio); upErr == nil {
						audMsg := &waProto.Message{
							AudioMessage: &waProto.AudioMessage{
								URL:           proto.String(up.URL),
								DirectPath:    proto.String(up.DirectPath),
								MediaKey:      up.MediaKey,
								Mimetype:      proto.String(audioMimeForExt(ext)),
								FileEncSHA256: up.FileEncSHA256,
								FileSHA256:    up.FileSHA256,
								FileLength:    proto.Uint64(uint64(len(data))),
							},
						}
						_, _ = w.Client.SendMessage(context.Background(), destChat, audMsg)
					}
				case ".webp":
					if up, upErr := w.Client.Upload(context.Background(), data, whatsmeow.MediaImage); upErr == nil {
						stkMsg := &waProto.Message{
							StickerMessage: &waProto.StickerMessage{
								URL:           proto.String(up.URL),
								DirectPath:    proto.String(up.DirectPath),
								MediaKey:      up.MediaKey,
								Mimetype:      proto.String("image/webp"),
								FileEncSHA256: up.FileEncSHA256,
								FileSHA256:    up.FileSHA256,
								FileLength:    proto.Uint64(uint64(len(data))),
							},
						}
						_, _ = w.Client.SendMessage(context.Background(), destChat, stkMsg)
					}
				}
			}()
		}
	}
}

func (w *WhatsAppService) checkAutoReply(c *commands.CommandContext, text string) bool {
	if text == "" || store.GlobalPersistent == nil {
		return false
	}
	resp, matched := store.GlobalPersistent.MatchAutoReply(text)
	if matched {
		_ = c.ReplyText(resp)
		return true
	}
	return false
}

func extForAudioMime(mime string) string {
	m := strings.ToLower(mime)
	switch {
	case strings.Contains(m, "ogg") || strings.Contains(m, "opus"):
		return ".ogg"
	case strings.Contains(m, "mp4") || strings.Contains(m, "m4a") || strings.Contains(m, "aac"):
		return ".m4a"
	default:
		return ".mp3"
	}
}

func audioMimeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".ogg", ".opus":
		return "audio/ogg; codecs=opus"
	case ".m4a", ".mp4":
		return "audio/mp4"
	default:
		return "audio/mpeg"
	}
}

func extractInteractiveSelectionID(msg *waProto.Message) string {
	if msg == nil {
		return ""
	}
	if resp := msg.GetInteractiveResponseMessage(); resp != nil {
		if nf := resp.GetNativeFlowResponseMessage(); nf != nil && nf.GetParamsJSON() != "" {
			var parsed struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(nf.GetParamsJSON()), &parsed); err == nil && parsed.ID != "" {
				return strings.TrimSpace(parsed.ID)
			}
		}
		if body := resp.GetBody(); body != nil && body.GetText() != "" {
			return strings.TrimSpace(body.GetText())
		}
	}
	if lr := msg.GetListResponseMessage(); lr != nil {
		if rowID := lr.GetSingleSelectReply().GetSelectedRowID(); rowID != "" {
			return strings.TrimSpace(rowID)
		}
		if title := lr.GetTitle(); title != "" {
			return strings.TrimSpace(title)
		}
	}
	if br := msg.GetButtonsResponseMessage(); br != nil {
		if id := br.GetSelectedButtonID(); id != "" {
			return strings.TrimSpace(id)
		}
		if text := br.GetSelectedDisplayText(); text != "" {
			return strings.TrimSpace(text)
		}
	}
	if tr := msg.GetTemplateButtonReplyMessage(); tr != nil {
		if id := tr.GetSelectedID(); id != "" {
			return strings.TrimSpace(id)
		}
		if text := tr.GetSelectedDisplayText(); text != "" {
			return strings.TrimSpace(text)
		}
	}
	return ""
}

func extractMessageInfo(evt *events.Message) (text string, mediaType string) {
	if evt.Message == nil {
		return "", ""
	}
	if id := extractInteractiveSelectionID(evt.Message); id != "" {
		return id, ""
	}
	if evt.Message.Conversation != nil {
		return *evt.Message.Conversation, ""
	}
	if evt.Message.ExtendedTextMessage != nil && evt.Message.ExtendedTextMessage.Text != nil {
		return *evt.Message.ExtendedTextMessage.Text, ""
	}
	if img := evt.Message.GetImageMessage(); img != nil {
		caption := img.GetCaption()
		if caption == "" {
			return "[Photo]", "image"
		}
		return caption, "image"
	}
	if vid := evt.Message.GetVideoMessage(); vid != nil {
		caption := vid.GetCaption()
		if caption == "" {
			return "[Video]", "video"
		}
		return caption, "video"
	}
	if aud := evt.Message.GetAudioMessage(); aud != nil {
		if aud.GetPTT() {
			return "[Voice Note]", "audio"
		}
		return "[Audio]", "audio"
	}
	if stk := evt.Message.GetStickerMessage(); stk != nil {
		return "[Sticker]", "sticker"
	}
	if doc := evt.Message.GetDocumentMessage(); doc != nil {
		fn := doc.GetFileName()
		if fn == "" {
			fn = "Document"
		}
		return fmt.Sprintf("[Document: %s]", fn), "document"
	}
	if voImg, voVid, voAud, isVO := unwrapViewOnce(evt.Message); isVO {
		if voImg != nil {
			caption := voImg.GetCaption()
			if caption == "" {
				return "[View-Once Photo]", "image"
			}
			return fmt.Sprintf("[View-Once Photo] %s", caption), "image"
		}
		if voVid != nil {
			caption := voVid.GetCaption()
			if caption == "" {
				return "[View-Once Video]", "video"
			}
			return fmt.Sprintf("[View-Once Video] %s", caption), "video"
		}
		if voAud != nil {
			return "[View-Once Audio]", "audio"
		}
	}
	return "", ""
}

func extractMessageText(evt *events.Message) string {
	text, _ := extractMessageInfo(evt)
	return text
}

func isRevokeMessage(evt *events.Message) bool {
	if evt.Message == nil {
		return false
	}
	protoMsg := evt.Message.GetProtocolMessage()
	if protoMsg != nil && protoMsg.GetType() == waProto.ProtocolMessage_REVOKE {
		return true
	}
	return false
}
