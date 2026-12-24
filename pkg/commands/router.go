package commands

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/polymorfa/hypermeow"
	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"

	"whatsapp-bot/pkg/config"
	"whatsapp-bot/pkg/store"
)

type CommandContext struct {
	Client        *whatsmeow.Client
	ChatJID       types.JID // Reply destination (redirected to owner self-chat for private control commands)
	TargetChatJID types.JID // Original chat being inspected/operated on (defaults to ChatJID)
	SenderJID     types.JID
	IsGroup       bool
	RawText       string
	MsgID         string
	RawMsg        *events.Message
	Ctx           context.Context
}

// EffectiveTargetChat returns the chat a command inspects or acts on.
// For redirected owner commands, this is Person B's chat while ChatJID is self-chat.
func (c *CommandContext) EffectiveTargetChat() types.JID {
	if !c.TargetChatJID.IsEmpty() {
		return c.TargetChatJID
	}
	return c.ChatJID
}

// SelfChatJID returns the owner's private "Message yourself" chat JID.
// Prefers LID on modern WhatsApp accounts so messages land in the exact same
// self-chat thread visible on Android.
func (c *CommandContext) SelfChatJID() types.JID {
	if c.Client == nil || c.Client.Store == nil {
		return types.EmptyJID
	}
	if !c.Client.Store.LID.IsEmpty() {
		return c.Client.Store.LID.ToNonAD()
	}
	if c.Client.Store.ID != nil {
		return c.Client.Store.ID.ToNonAD()
	}
	return types.EmptyJID
}

// IsSelfChat reports whether chat matches the owner's own phone JID or LID.
func (c *CommandContext) IsSelfChat(chat types.JID) bool {
	if c.Client == nil || c.Client.Store == nil || chat.IsEmpty() {
		return false
	}
	target := chat.ToNonAD()
	if !c.Client.Store.LID.IsEmpty() {
		lid := c.Client.Store.LID.ToNonAD()
		if target.String() == lid.String() || target.User == lid.User {
			return true
		}
	}
	if c.Client.Store.ID != nil {
		id := c.Client.Store.ID.ToNonAD()
		if target.String() == id.String() || target.User == id.User {
			return true
		}
	}
	return false
}

// PrivateOwnerContext returns a shallow copy of CommandContext that sends all
// replies strictly to the owner's private self-chat while keeping TargetChatJID
// bound to the original chat (Person B / group). Returns (ctx, redirected).
func (c *CommandContext) PrivateOwnerContext() (*CommandContext, bool) {
	target := c.EffectiveTargetChat()
	self := c.SelfChatJID()
	if self.IsEmpty() || c.IsSelfChat(c.ChatJID) {
		sub := *c
		sub.TargetChatJID = target
		return &sub, false
	}
	sub := *c
	sub.ChatJID = self
	sub.TargetChatJID = target
	sub.IsGroup = false
	sub.MsgID = ""
	sub.RawMsg = nil
	return &sub, true
}

// RevokeTrigger best-effort deletes the owner's command trigger message from a
// non-self chat so the other participant never sees `/start` or command text.
func (c *CommandContext) RevokeTrigger() {
	if c.Client == nil || c.MsgID == "" || c.IsSelfChat(c.ChatJID) {
		return
	}
	if c.RawMsg != nil && !c.RawMsg.Info.IsFromMe {
		return
	}
	rev := c.Client.BuildRevoke(c.ChatJID, types.EmptyJID, c.MsgID)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = c.Client.SendMessage(ctx, c.ChatJID, rev)
}

type CommandHandler func(c *CommandContext) (bool, error)

type RegistryEntry struct {
	Prefix  string
	Match   func(text string) bool
	Handler CommandHandler
}

type CommandRegistry struct {
	mu             sync.RWMutex
	prefixMap      map[string]CommandHandler
	customHandlers []RegistryEntry
	handlers       []RegistryEntry
}

var GlobalRegistry *CommandRegistry

func InitRegistry() *CommandRegistry {
	r := &CommandRegistry{
		prefixMap:      make(map[string]CommandHandler),
		customHandlers: make([]RegistryEntry, 0, 8),
		handlers:       make([]RegistryEntry, 0, 128),
	}
	GlobalRegistry = r
	return r
}

func (r *CommandRegistry) Register(matcher func(text string) bool, handler CommandHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := RegistryEntry{
		Prefix:  "",
		Match:   matcher,
		Handler: handler,
	}
	r.customHandlers = append(r.customHandlers, entry)
	r.handlers = append(r.handlers, entry)
}

func matchCommandToken(text, prefix string) bool {
	lowerText := strings.ToLower(strings.TrimSpace(text))
	lowerPrefix := strings.ToLower(strings.TrimSpace(prefix))

	if lowerText == lowerPrefix {
		return true
	}

	if strings.HasPrefix(lowerText, lowerPrefix) {
		remainder := lowerText[len(lowerPrefix):]
		if len(remainder) == 0 {
			return true
		}
		firstRune := rune(remainder[0])
		if firstRune == ' ' || firstRune == '\t' || firstRune == '\n' || firstRune == '\r' || firstRune == ':' || firstRune == '|' || firstRune == ',' || firstRune == '?' {
			return true
		}
	}
	return false
}

func (r *CommandRegistry) RegisterPrefix(prefix string, handler CommandHandler) {
	lowerPrefix := strings.ToLower(strings.TrimSpace(prefix))
	if lowerPrefix == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	entry := RegistryEntry{
		Prefix: lowerPrefix,
		Match: func(text string) bool {
			return matchCommandToken(text, lowerPrefix)
		},
		Handler: handler,
	}
	r.handlers = append(r.handlers, entry)

	// If prefix contains space or delimiter, place in custom fallback handlers
	if strings.ContainsAny(lowerPrefix, " \t\r\n:|?") {
		r.customHandlers = append(r.customHandlers, entry)
		return
	}

	// Single token prefix: direct O(1) map registration
	r.prefixMap[lowerPrefix] = handler
}

// isCommandDelimiter returns true if byte b terminates a command token
func isCommandDelimiter(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == ':' || b == '|' || b == ',' || b == '?'
}

func (r *CommandRegistry) Dispatch(c *CommandContext) (bool, error) {
	raw := c.RawText
	n := len(raw)
	if n == 0 {
		return false, nil
	}

	// 1. Skip leading whitespace with zero allocations
	start := 0
	for start < n && (raw[start] == ' ' || raw[start] == '\t' || raw[start] == '\n' || raw[start] == '\r') {
		start++
	}
	if start >= n {
		return false, nil
	}

	// 2. Scan command token up to first delimiter
	end := start
	for end < n && !isCommandDelimiter(raw[end]) {
		end++
	}
	token := raw[start:end]

	// 3. Fast O(1) map lookup
	lowerToken := strings.ToLower(token)
	r.mu.RLock()
	handler, found := r.prefixMap[lowerToken]
	r.mu.RUnlock()

	if found && handler != nil {
		handled, err := handler(c)
		if handled || err != nil {
			return handled, err
		}
	}

	// 4. Fallback to custom/multi-token handlers
	r.mu.RLock()
	customs := r.customHandlers
	r.mu.RUnlock()

	if len(customs) > 0 {
		text := strings.TrimSpace(raw)
		for _, entry := range customs {
			if entry.Match(text) {
				handled, err := entry.Handler(c)
				if handled || err != nil {
					return handled, err
				}
			}
		}
	}

	return false, nil
}

// SendTextWithResult is unchanged; ReplyText sends strictly to c.ChatJID.
func (c *CommandContext) ReplyText(text string) error {
	if c.Client == nil {
		return nil
	}
	var ctxInfo *waProto.ContextInfo
	if c.MsgID != "" && c.RawMsg != nil && c.RawMsg.Message != nil {
		ctxInfo = &waProto.ContextInfo{
			StanzaID:      proto.String(c.MsgID),
			QuotedMessage: c.RawMsg.Message,
		}
		if c.IsGroup {
			ctxInfo.Participant = proto.String(c.SenderJID.String())
		}
	}

	msg := &waProto.Message{
		ExtendedTextMessage: &waProto.ExtendedTextMessage{
			Text:        proto.String(text),
			ContextInfo: ctxInfo,
		},
	}
	resp, err := c.Client.SendMessage(c.Ctx, c.ChatJID, msg)
	if err != nil {
		return c.SendText(text)
	}
	if resp.ID != "" {
		recordBotSent(c.ChatJID, resp.ID)
		_ = store.RecordBotMessage(resp.ID, c.ChatJID.String(), text)
	}
	return nil
}

func (c *CommandContext) SendText(text string) error {
	if c.Client == nil {
		return nil
	}
	msg := &waProto.Message{
		Conversation: proto.String(text),
	}
	resp, err := c.Client.SendMessage(c.Ctx, c.ChatJID, msg)
	if err == nil && resp.ID != "" {
		recordBotSent(c.ChatJID, resp.ID)
		_ = store.RecordBotMessage(resp.ID, c.ChatJID.String(), text)
	}
	return err
}

func (c *CommandContext) ReplyTextWithMentions(text string, mentions []string) error {
	if c.Client == nil {
		return nil
	}
	var ctxInfo *waProto.ContextInfo
	if c.MsgID != "" && c.RawMsg != nil && c.RawMsg.Message != nil {
		ctxInfo = &waProto.ContextInfo{
			StanzaID:      proto.String(c.MsgID),
			QuotedMessage: c.RawMsg.Message,
			MentionedJID:  mentions,
		}
		if c.IsGroup {
			ctxInfo.Participant = proto.String(c.SenderJID.String())
		}
	} else if len(mentions) > 0 {
		ctxInfo = &waProto.ContextInfo{
			MentionedJID: mentions,
		}
	}

	msg := &waProto.Message{
		ExtendedTextMessage: &waProto.ExtendedTextMessage{
			Text:        proto.String(text),
			ContextInfo: ctxInfo,
		},
	}
	resp, err := c.Client.SendMessage(c.Ctx, c.ChatJID, msg)
	if err != nil {
		return c.SendText(text)
	}
	if resp.ID != "" {
		recordBotSent(c.ChatJID, resp.ID)
		_ = store.RecordBotMessage(resp.ID, c.ChatJID.String(), text)
	}
	return nil
}

func (c *CommandContext) IsSenderOwner() bool {
	if c.RawMsg != nil && c.RawMsg.Info.IsFromMe {
		return true
	}
	if config.AppConfig == nil {
		return false
	}
	return config.AppConfig.IsOwner(c.SenderJID.String())
}

func (c *CommandContext) IsSenderAdmin() bool {
	if c.IsSenderOwner() {
		return true
	}
	if !c.IsGroup || c.Client == nil {
		return false
	}
	groupInfo, err := c.Client.GetGroupInfo(c.Ctx, c.ChatJID)
	if err != nil {
		return false
	}
	senderClean := c.SenderJID.ToNonAD().String()
	senderUser := c.SenderJID.ToNonAD().User
	for _, p := range groupInfo.Participants {
		pClean := p.JID.ToNonAD().String()
		pUser := p.JID.ToNonAD().User
		if (pClean == senderClean || pUser == senderUser) && (p.IsAdmin || p.IsSuperAdmin) {
			return true
		}
	}
	return false
}

func (c *CommandContext) IsChatSleeping() bool {
	return store.GlobalStore.IsSleeping()
}

// React sends an emoji reaction to the current command message
func (c *CommandContext) React(emoji string) error {
	if c.Client == nil || c.MsgID == "" {
		return nil
	}
	targetSender := c.SenderJID
	if c.RawMsg != nil && c.RawMsg.Info.IsFromMe && c.Client.Store != nil && c.Client.Store.ID != nil {
		targetSender = c.Client.Store.ID.ToNonAD()
	} else if !c.IsGroup {
		targetSender = c.ChatJID
	}
	reactionMsg := c.Client.BuildReaction(c.ChatJID, targetSender, c.MsgID, emoji)
	_, err := c.Client.SendMessage(context.Background(), c.ChatJID, reactionMsg)
	return err
}

// ReactToQuoted sends an emoji reaction to the quoted message if present, or to the current message
func (c *CommandContext) ReactToQuoted(emoji string) error {
	if c.Client == nil || c.RawMsg == nil || c.RawMsg.Message == nil {
		return nil
	}
	var ctxInfo *waProto.ContextInfo
	if ext := c.RawMsg.Message.GetExtendedTextMessage(); ext != nil {
		ctxInfo = ext.GetContextInfo()
	}
	if ctxInfo != nil && ctxInfo.StanzaID != nil && *ctxInfo.StanzaID != "" {
		quotedSender := c.SenderJID
		if ctxInfo.Participant != nil && *ctxInfo.Participant != "" {
			if parsed, err := types.ParseJID(*ctxInfo.Participant); err == nil {
				quotedSender = parsed
			}
		}
		reactionMsg := c.Client.BuildReaction(c.ChatJID, quotedSender, *ctxInfo.StanzaID, emoji)
		_, err := c.Client.SendMessage(context.Background(), c.ChatJID, reactionMsg)
		return err
	}
	return c.React(emoji)
}

// -----------------------------------------------------------------------------
// Native WhatsApp Interactive Messages (HDFC-style buttons & single_select lists)
//
// hypermeow automatically attaches the `<biz><interactive type="native_flow">`
// stanza node when sending InteractiveMessage with NativeFlowMessage.
// -----------------------------------------------------------------------------

// ListRow represents a single selectable option inside a WhatsApp list picker sheet.
type ListRow struct {
	Header      string `json:"header,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	ID          string `json:"id"`
}

// ListSection groups rows inside a WhatsApp `single_select` bottom sheet.
type ListSection struct {
	Title string    `json:"title"`
	Rows  []ListRow `json:"rows"`
}

// QuickButton represents a native WhatsApp `quick_reply` action button.
type QuickButton struct {
	ID    string
	Title string
}

func (c *CommandContext) quotedContextInfo() *waProto.ContextInfo {
	if c.MsgID == "" || c.RawMsg == nil || c.RawMsg.Message == nil {
		return nil
	}
	ci := &waProto.ContextInfo{
		StanzaID:      proto.String(c.MsgID),
		QuotedMessage: c.RawMsg.Message,
	}
	if c.IsGroup {
		ci.Participant = proto.String(c.SenderJID.String())
	}
	return ci
}

func buildNativeFlowInteractiveMsg(
	title, body, footer string,
	buttons []*waProto.InteractiveMessage_NativeFlowMessage_NativeFlowButton,
	ctxInfo *waProto.ContextInfo,
) *waProto.Message {
	interactive := &waProto.InteractiveMessage{
		Body: &waProto.InteractiveMessage_Body{
			Text: proto.String(body),
		},
		InteractiveMessage: &waProto.InteractiveMessage_NativeFlowMessage_{
			NativeFlowMessage: &waProto.InteractiveMessage_NativeFlowMessage{
				Buttons: buttons,
			},
		},
		ContextInfo: ctxInfo,
	}
	if title != "" {
		interactive.Header = &waProto.InteractiveMessage_Header{
			Title:              proto.String(title),
			HasMediaAttachment: proto.Bool(false),
		}
	}
	if footer != "" {
		interactive.Footer = &waProto.InteractiveMessage_Footer{
			Text: proto.String(footer),
		}
	}

	return &waProto.Message{
		ViewOnceMessage: &waProto.FutureProofMessage{
			Message: &waProto.Message{
				MessageContextInfo: &waProto.MessageContextInfo{
					DeviceListMetadataVersion: proto.Int32(2),
				},
				InteractiveMessage: interactive,
			},
		},
	}
}

func (c *CommandContext) sendInteractiveMsg(msg *waProto.Message, recordText, fallbackText string) error {
	if c.Client == nil {
		return nil
	}
	ctx := c.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := c.Client.SendMessage(ctx, c.ChatJID, msg)
	if err != nil {
		if fallbackText != "" {
			return c.ReplyText(fallbackText)
		}
		return err
	}
	if resp.ID != "" {
		recordBotSent(c.ChatJID, resp.ID)
		if recordText != "" {
			_ = store.RecordBotMessage(resp.ID, c.ChatJID.String(), recordText)
		}
	}
	return nil
}

// ReplyMixedMenu sends a native WhatsApp HDFC-style card combining a `single_select`
// Menu button (opens the radio-button bottom sheet) with one or more `quick_reply`
// buttons (curved reply-arrow rows).
//
// IMPORTANT: WhatsApp Android silently drops standalone `single_select` messages
// (hypermeow emits native_flow name="single_select"), whereas combining
// `single_select` + `quick_reply` emits native_flow name="mixed", which renders
// natively on Android WhatsApp (verified live on SM-S936B / Android 17).
func (c *CommandContext) ReplyMixedMenu(title, body, footer, buttonTitle string, sections []ListSection, quickButtons []QuickButton, fallbackText string) error {
	if buttonTitle == "" {
		buttonTitle = "Menu"
	}
	payload := struct {
		Title    string        `json:"title"`
		Sections []ListSection `json:"sections"`
	}{
		Title:    buttonTitle,
		Sections: sections,
	}
	paramsBytes, err := json.Marshal(payload)
	if err != nil {
		if fallbackText != "" {
			return c.ReplyText(fallbackText)
		}
		return err
	}

	nfButtons := make([]*waProto.InteractiveMessage_NativeFlowMessage_NativeFlowButton, 0, 1+len(quickButtons))
	nfButtons = append(nfButtons, &waProto.InteractiveMessage_NativeFlowMessage_NativeFlowButton{
		Name:             proto.String("single_select"),
		ButtonParamsJSON: proto.String(string(paramsBytes)),
	})

	// Guarantee at least one quick_reply so hypermeow emits native_flow name="mixed".
	if len(quickButtons) == 0 {
		quickButtons = []QuickButton{{ID: interactiveIDPrefix + "home", Title: "Main Menu"}}
	}
	for _, b := range quickButtons {
		raw, err := json.Marshal(struct {
			DisplayText string `json:"display_text"`
			ID          string `json:"id"`
		}{
			DisplayText: b.Title,
			ID:          b.ID,
		})
		if err != nil {
			continue
		}
		nfButtons = append(nfButtons, &waProto.InteractiveMessage_NativeFlowMessage_NativeFlowButton{
			Name:             proto.String("quick_reply"),
			ButtonParamsJSON: proto.String(string(raw)),
		})
	}

	msg := buildNativeFlowInteractiveMsg(title, body, footer, nfButtons, nil)
	return c.sendInteractiveMsg(msg, body, fallbackText)
}

// ReplySingleSelectList delegates to ReplyMixedMenu with a safe default quick_reply
// button so WhatsApp Android always renders the native list picker.
func (c *CommandContext) ReplySingleSelectList(title, body, footer, buttonTitle string, sections []ListSection, fallbackText string) error {
	return c.ReplyMixedMenu(title, body, footer, buttonTitle, sections, nil, fallbackText)
}

// ReplyQuickButtons sends a native WhatsApp HDFC-style card with `quick_reply`
// buttons (curved reply-arrow rows). Verified live with 7+ stacked buttons.
func (c *CommandContext) ReplyQuickButtons(title, body, footer string, buttons []QuickButton, fallbackText string) error {
	if len(buttons) == 0 {
		if fallbackText != "" {
			return c.ReplyText(fallbackText)
		}
		return nil
	}
	nfButtons := make([]*waProto.InteractiveMessage_NativeFlowMessage_NativeFlowButton, 0, len(buttons))
	for _, b := range buttons {
		raw, err := json.Marshal(struct {
			DisplayText string `json:"display_text"`
			ID          string `json:"id"`
		}{
			DisplayText: b.Title,
			ID:          b.ID,
		})
		if err != nil {
			continue
		}
		nfButtons = append(nfButtons, &waProto.InteractiveMessage_NativeFlowMessage_NativeFlowButton{
			Name:             proto.String("quick_reply"),
			ButtonParamsJSON: proto.String(string(raw)),
		})
	}
	if len(nfButtons) == 0 {
		if fallbackText != "" {
			return c.ReplyText(fallbackText)
		}
		return nil
	}
	msg := buildNativeFlowInteractiveMsg(title, body, footer, nfButtons, nil)
	return c.sendInteractiveMsg(msg, body, fallbackText)
}
