package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"whatsapp-bot/pkg/store"
)

// -----------------------------------------------------------------------------
// Operator ops: /panic purge and /digest.
// -----------------------------------------------------------------------------

func RegisterOpsCommands(r *CommandRegistry) {
	r.RegisterPrefix("/panic", handlePanicPurge)
	r.RegisterPrefix("!panic", handlePanicPurge)
	r.RegisterPrefix("/digest", handleDigest)
	r.RegisterPrefix("!digest", handleDigest)
}

// handlePanicPurge wipes the audit vault and every cached media file. Owner only.
func handlePanicPurge(c *CommandContext) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}

	removed := 0
	if store.GlobalPersistent != nil {
		store.GlobalPersistent.ClearAllAudit()
	}
	if entries, err := os.ReadDir(filepath.Join("data", "media")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				if os.Remove(filepath.Join("data", "media", e.Name())) == nil {
					removed++
				}
			}
		}
	}

	return true, priv.ReplyText(fmt.Sprintf("🧨 *Panic purge complete.*\nAudit vault cleared.\nMedia files removed: *%d*", removed))
}

// handleDigest summarizes the deleted-message log for the target chat, privately to owner.
func handleDigest(c *CommandContext) (bool, error) {
	if !c.IsSenderOwner() {
		return true, nil
	}
	priv, _ := preparePrivateContext(c)
	if store.GlobalPersistent == nil {
		return true, priv.ReplyText("No audit store available.")
	}

	targetChat := priv.EffectiveTargetChat().String()
	items := store.GlobalPersistent.GetDeletedMessagesForChat(targetChat, 200)
	if len(items) == 0 {
		label := "this chat"
		if tgt := targetLabel(priv); tgt != "" {
			label = tgt
		}
		return true, priv.ReplyText("📭 Nothing deleted in " + label + " yet.")
	}

	perSender := map[string]int{}
	mediaCount := 0
	for _, it := range items {
		name := it.SenderName
		if name == "" {
			name = it.PushName
		}
		if name == "" {
			name = strings.Split(it.SenderJID, "@")[0]
		}
		perSender[name]++
		if it.MediaType != "" {
			mediaCount++
		}
	}

	type kv struct {
		Name  string
		Count int
	}
	ranked := make([]kv, 0, len(perSender))
	for k, v := range perSender {
		ranked = append(ranked, kv{k, v})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Count == ranked[j].Count {
			return ranked[i].Name < ranked[j].Name
		}
		return ranked[i].Count > ranked[j].Count
	})

	digestLabel := "this chat"
	if tgt := targetLabel(priv); tgt != "" {
		digestLabel = tgt
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("📊 *Deleted-message digest · %s*\n\n", digestLabel))
	sb.WriteString(fmt.Sprintf("Total captured: *%d*\nMedia recovered: *%d*\n\n", len(items), mediaCount))
	sb.WriteString("*By sender:*\n")
	limit := len(ranked)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		sb.WriteString(fmt.Sprintf("• %s — %d\n", ranked[i].Name, ranked[i].Count))
	}

	sb.WriteString("\n*Latest:*\n")
	start := len(items) - 5
	if start < 0 {
		start = 0
	}
	for i := len(items) - 1; i >= start; i-- {
		it := items[i]
		snippet := strings.ReplaceAll(it.Text, "\n", " ")
		if len(snippet) > 50 {
			snippet = snippet[:47] + "..."
		}
		sb.WriteString(fmt.Sprintf("• `%s` %s\n", it.DeletedAt.Format("03:04 PM"), snippet))
	}
	return true, priv.ReplyText(sb.String())
}
