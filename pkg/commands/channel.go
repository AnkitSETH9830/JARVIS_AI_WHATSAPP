package commands

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var channelInviteRE = regexp.MustCompile(`(?i)(?:whatsapp\.com/channel/)?([A-Za-z0-9_-]{10,64})`)

// ExtractChannelInviteCode pulls the invite key from a channel link or bare code.
func ExtractChannelInviteCode(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimRight(s, "/")
	if i := strings.LastIndex(strings.ToLower(s), "whatsapp.com/channel/"); i >= 0 {
		rest := s[i+len("whatsapp.com/channel/"):]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			rest = rest[:slash]
		}
		return strings.TrimSpace(rest)
	}
	if m := channelInviteRE.FindStringSubmatch(s); len(m) >= 2 {
		return m[1]
	}
	return ""
}

func RegisterChannelCommands(r *CommandRegistry) {
	r.RegisterPrefix("/channel", handleFollowChannel)
	r.RegisterPrefix("!channel", handleFollowChannel)
	r.RegisterPrefix("/follow", handleFollowChannel)
}

func handleFollowChannel(c *CommandContext) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}
	parts := strings.Fields(strings.TrimSpace(c.RawText))
	if len(parts) < 2 {
		return true, priv.ReplyText("📢 *Follow WhatsApp Channel*\nUsage: `/channel <whatsapp.com/channel/...>`")
	}
	if c.Client == nil || !c.Client.IsConnected() {
		return true, priv.ReplyText("WhatsApp client is not connected.")
	}
	key := ExtractChannelInviteCode(parts[1])
	if key == "" {
		return true, priv.ReplyText("⚠️ Could not parse a channel invite code from that link.")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	info, err := c.Client.GetNewsletterInfoWithInvite(ctx, key)
	if err != nil {
		return true, priv.ReplyText(fmt.Sprintf("❌ Could not load channel info:\n`%v`", err))
	}
	if err := c.Client.FollowNewsletter(ctx, info.ID); err != nil {
		return true, priv.ReplyText(fmt.Sprintf("⚠️ Found *%s* (`%d` followers), but WhatsApp refused to follow:\n`%v`",
			info.ThreadMeta.Name.Text, info.ThreadMeta.SubscriberCount, err))
	}
	return true, priv.ReplyText(fmt.Sprintf("✅ *Followed Channel!*\n• Name: *%s*\n• Followers: `%d`\n• State: `%s`\n• JID: `%s`",
		info.ThreadMeta.Name.Text, info.ThreadMeta.SubscriberCount, info.State.Type, info.ID.String()))
}
