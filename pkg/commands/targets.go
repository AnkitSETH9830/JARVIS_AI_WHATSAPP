package commands

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/polymorfa/hypermeow/types"

	"whatsapp-bot/pkg/store"
)

// -----------------------------------------------------------------------------
// /target (/chats) — Pick any chat, group, or community privately from
// "Message yourself" so you can inspect its deleted messages, digest, or
// anti-delete toggle without ever sending a message inside that chat.
// -----------------------------------------------------------------------------

type targetOption struct {
	JID  types.JID
	Name string
	Kind string // "Community", "Announce", "Group", "DM"
	Del  int
}

var (
	targetListMu sync.Mutex
	targetCache  = make(map[string][]targetOption)
)

func RegisterTargetCommands(r *CommandRegistry) {
	for _, p := range []string{"/target", "!target", "/chats", "!chats"} {
		r.RegisterPrefix(p, handleTargetPicker)
	}
}

func collectTargetOptions(c *CommandContext) []targetOption {
	seen := make(map[string]int)
	list := make([]targetOption, 0, 32)

	delCounts := map[string]int{}
	if store.GlobalPersistent != nil {
		for _, d := range store.GlobalPersistent.GetDeletedMessages(500) {
			delCounts[d.ChatJID]++
		}
	}

	add := func(j types.JID, name, kind string) {
		if j.IsEmpty() || c.IsSelfChat(j) {
			return
		}
		key := j.ToNonAD().String()
		if idx, exists := seen[key]; exists {
			if name != "" && (list[idx].Name == "" || list[idx].Name == j.User) {
				list[idx].Name = name
			}
			if kind != "" && list[idx].Kind == "DM" {
				list[idx].Kind = kind
			}
			return
		}
		if name == "" {
			if store.GlobalStore != nil {
				name = store.GlobalStore.GetContact(key)
			}
		}
		if name == "" {
			name = j.User
		}
		seen[key] = len(list)
		list = append(list, targetOption{
			JID:  j.ToNonAD(),
			Name: name,
			Kind: kind,
			Del:  delCounts[key],
		})
	}

	// 1. All joined groups & communities (works even where owner is NOT admin!)
	if c.Client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		groups, err := c.Client.GetJoinedGroups(ctx)
		cancel()
		if err == nil {
			for _, g := range groups {
				if g == nil {
					continue
				}
				kind := "Group"
				if g.IsParent {
					kind = "Community"
				} else if g.IsAnnounce {
					kind = "Announce"
				}
				name := strings.TrimSpace(g.Name)
				if name != "" && store.GlobalStore != nil {
					store.GlobalStore.SetContact(g.JID.String(), name)
				}
				add(g.JID, name, kind)
			}
		}
	}

	// 2. Known contacts & chats from deleted audit vault
	if store.GlobalPersistent != nil {
		for _, d := range store.GlobalPersistent.GetDeletedMessages(200) {
			if d.ChatJID == "" {
				continue
			}
			j, err := types.ParseJID(d.ChatJID)
			if err != nil {
				continue
			}
			kind := "DM"
			if j.Server == types.GroupServer {
				kind = "Group"
			}
			add(j, d.ChatName, kind)
		}
	}

	// Sort: chats with captured deleted messages first, then communities/groups, then alphabetical
	sort.Slice(list, func(i, j int) bool {
		if list[i].Del != list[j].Del {
			return list[i].Del > list[j].Del
		}
		if (list[i].Kind != "DM") != (list[j].Kind != "DM") {
			return list[i].Kind != "DM"
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	return list
}

func buildTargetUI(opts []targetOption) ([]ListSection, []QuickButton) {
	sections := make([]ListSection, 0, 2)
	groupRows := make([]ListRow, 0, len(opts))
	dmRows := make([]ListRow, 0, len(opts))

	for i, o := range opts {
		if i >= 60 {
			break
		}
		desc := o.Kind
		if o.Del > 0 {
			desc = fmt.Sprintf("%s · %d deleted captured", o.Kind, o.Del)
		} else {
			desc = fmt.Sprintf("%s · Hidden anti-delete ON", o.Kind)
		}
		row := ListRow{
			ID:          fmt.Sprintf("%stgt:%d", interactiveIDPrefix, i),
			Title:       clipText(o.Name, 24),
			Description: clipText(desc, 72),
		}
		if o.Kind == "DM" {
			dmRows = append(dmRows, row)
		} else {
			groupRows = append(groupRows, row)
		}
	}

	if len(groupRows) > 0 {
		sections = append(sections, ListSection{Title: "Groups & Communities", Rows: groupRows})
	}
	if len(dmRows) > 0 {
		sections = append(sections, ListSection{Title: "Recent DMs", Rows: dmRows})
	}
	sections = append(sections, ListSection{
		Title: "Reset",
		Rows: []ListRow{{
			ID:          interactiveIDPrefix + "tgt:self",
			Title:       "This Chat (Self)",
			Description: "Clear target chat binding",
		}},
	})

	btns := []QuickButton{
		{ID: interactiveIDPrefix + "tgt:self", Title: "Reset to Self"},
		{ID: interactiveIDPrefix + "home", Title: "Main Menu"},
	}
	return sections, btns
}

func handleTargetPicker(c *CommandContext) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}

	opts := collectTargetOptions(priv)
	targetListMu.Lock()
	targetCache[priv.ChatJID.String()] = opts
	targetListMu.Unlock()

	if len(opts) == 0 {
		return true, priv.ReplyText("No groups, communities, or chats found yet.")
	}

	// Optional inline filter/index: `/target 2`
	fields := strings.Fields(strings.TrimSpace(c.RawText))
	if len(fields) > 1 {
		if idx, err := strconv.Atoi(fields[1]); err == nil && idx >= 1 && idx <= len(opts) {
			return selectTargetOption(priv, opts[idx-1])
		}
		q := strings.ToLower(strings.Join(fields[1:], " "))
		for _, o := range opts {
			if strings.Contains(strings.ToLower(o.Name), q) {
				return selectTargetOption(priv, o)
			}
		}
	}

	secs, btns := buildTargetUI(opts)
	body := fmt.Sprintf(
		"Found *%d* chats/groups/communities.\nHidden anti-delete is *ON for all of them* — alerts arrive only here.\nTap *Chats* to pick one to inspect privately.",
		len(opts),
	)
	var fb strings.Builder
	fb.WriteString(body + "\n\n")
	for i, o := range opts {
		if i >= 20 {
			break
		}
		fb.WriteString(fmt.Sprintf("%d. %s (%s)\n", i+1, o.Name, o.Kind))
	}
	return true, priv.ReplyMixedMenu("Hidden Chat Monitor", body, "Zero messages sent to those chats", "Chats", secs, btns, fb.String())
}

func HandleTargetSelection(c *CommandContext, action string) (bool, error) {
	priv, ok := preparePrivateContext(c)
	if !ok {
		return true, nil
	}
	arg := strings.TrimPrefix(action, "tgt:")
	if arg == "self" {
		menuMu.Lock()
		if sess, exists := menuSessions[priv.ChatJID.String()]; exists {
			sess.TargetChatJID = types.EmptyJID
		}
		menuMu.Unlock()
		return true, priv.ReplyQuickButtons("Target Cleared", "Now targeting your own self-chat.", "Private · Only you see this", []QuickButton{
			{ID: interactiveIDPrefix + "cmd:target", Title: "Pick Chat / Group"},
			{ID: interactiveIDPrefix + "home", Title: "Main Menu"},
		}, "Target cleared.")
	}

	idx, err := strconv.Atoi(arg)
	if err != nil {
		return handleTargetPicker(priv)
	}
	targetListMu.Lock()
	opts := targetCache[priv.ChatJID.String()]
	targetListMu.Unlock()
	if idx < 0 || idx >= len(opts) {
		return handleTargetPicker(priv)
	}
	return selectTargetOption(priv, opts[idx])
}

func selectTargetOption(priv *CommandContext, opt targetOption) (bool, error) {
	touchMenuSession(priv.ChatJID.String(), opt.JID)
	priv.TargetChatJID = opt.JID
	body := fmt.Sprintf(
		"Now inspecting privately:\n*%s* (%s)\n\nNothing is ever sent to that chat.\nTap an action below:",
		opt.Name, opt.Kind,
	)
	btns := []QuickButton{
		{ID: interactiveIDPrefix + "cmd:deleted", Title: "Deleted Log"},
		{ID: interactiveIDPrefix + "cmd:digest", Title: "Digest"},
		{ID: interactiveIDPrefix + "cmd:target", Title: "Switch Chat"},
		{ID: interactiveIDPrefix + "home", Title: "Main Menu"},
	}
	return true, priv.ReplyQuickButtons("Target Selected", body, "Private · Hidden mode ON", btns, body)
}
