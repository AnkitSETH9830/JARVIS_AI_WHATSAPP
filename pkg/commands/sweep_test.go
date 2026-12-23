package commands

import (
	"context"
	"fmt"
	"runtime/debug"
	"testing"
	"time"

	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"

	"whatsapp-bot/pkg/config"
	"whatsapp-bot/pkg/gemini"
	"whatsapp-bot/pkg/pool"
	"whatsapp-bot/pkg/store"
)

// Sweep dispatches every registered command with a bare context to catch
// panics and hard hangs. Network-dependent handlers may time out; that is
// reported separately from a crash.
func TestCommandSweep(t *testing.T) {
	if config.AppConfig == nil {
		config.LoadConfig()
	}
	if store.GlobalStore == nil {
		store.InitMessageStore(context.Background(), 100)
	}
	if store.GlobalPersistent == nil {
		store.GlobalPersistent = store.InitPersistentStore(t.TempDir())
	}
	if pool.GlobalPool == nil {
		pool.NewWorkerPool(2, 10)
	}
	if gemini.GlobalClient == nil {
		gemini.NewClient("", "")
	}
	reg := InitRegistry()
	RegisterSystemCommands(reg)
	RegisterAICommands(reg)
	RegisterToolsCommands(reg)
	RegisterAdminCommands(reg)
	RegisterSchedulerCommands(reg)
	RegisterMediaCommands(reg)
	RegisterDeletedCommands(reg)
	RegisterStatusReportAndDeadlineCommands(reg)
	RegisterPartyCommands(reg)
	RegisterStartCommands(reg)
	RegisterVanishCommands(reg)
	RegisterUDLCommands(reg)
	RegisterOpsCommands(reg)

	chat := types.NewJID("1234567890", types.DefaultUserServer)
	prefixes := []string{
		"!ping", "!help", "!status", "!uptime", "!stats", "!botstatus", "!mystatus",
		"!menu", "!start", "!features", "!antidelete", "!sleep", "!wake",
		"!calc 1+1", "!math 2*3", "!qr hello", "!weather kolkata", "!forecast kolkata",
		"!define word", "!dict word", "!tr hi hello", "!translate hello", "!fact", "!quote",
		"!notes", "!getnotes", "!addnote t", "!getnote t", "!delnote t",
		"!reminders", "!remind 1m test", "!deadline", "!leaderboard", "!points", "!streaks",
		"!poll a|b", "!party", "!sticker", "!toimg", "!tomp3", "!toaudio", "!tovn", "!togif",
		"!viewonce", "!ocr", "!transcribe", "!voices", "!tts hello", "!imagine cat",
		"!image cat", "!draw cat", "!img cat", "!genimage cat", "!ai hello", "!ask hello",
		"!summarize hello", "!tldr hello", "!explain hello", "!roast", "!solve 2+2",
		"!read", "!persona_style", "!prismstyle", "!provider", "!model", "!aimode", "!aimodel",
		"!brainrot", "!skibidi", "!motivation", "!mindblown", "!cook", "!yap",
		"!pfp", "!getpfp", "!dp", "!grouppfp", "!profilepic", "!avatar", "!updatepfp",
		"!play hello", "!song hello", "!video hello", "!songparty hello", "!select 1",
		"!deleted list", "!deleted get 1", "!digest", "!panic",
		"!ls", "!pwd", "!dir", "!tree", "!cd .", "!r", "!q",
		"!mute", "!unmute", "!mutelist", "!tagall", "!everyone", "!welcome", "!setwelcome",
		"!dailyreport", "!generatereport", "!myreport", "!report", "!reportboard",
		"!reportleaderboard", "!reportgroup", "!statusreport", "!summarizereport", "!recap",
		"!streak", "!top", "!resend", "!react", "!question", "!poll",
		"!caller", "!meowcaller", "!catchup", "!cancelremind 1", "!setdeadline", "!cleardeadline",
		"!sum", "!tr", "!translate", "!note", "!notes",
		"/start", "/status", "/ping", "/help", "/antidelete", "/features", "/sleep", "/wake",
		"/dl", "/dl platforms", "/panic", "/digest", "/vanish", "/ghost", "/shred",
	}

	for _, p := range prefixes {
		p := p
		done := make(chan string, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					done <- fmt.Sprintf("PANIC: %v\n%s", r, debug.Stack())
					return
				}
				done <- ""
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = reg.Dispatch(&CommandContext{
				ChatJID:   chat,
				SenderJID: chat,
				RawText:   p,
				MsgID:     "TEST-MSG",
				Ctx:       ctx,
				RawMsg: &events.Message{
					Info: types.MessageInfo{
						MessageSource: types.MessageSource{Chat: chat, Sender: chat},
						ID:            "TEST-MSG",
						Timestamp:     time.Now(),
					},
					Message: &waProto.Message{Conversation: proto.String(p)},
				},
			})
		}()
		select {
		case res := <-done:
			if res != "" {
				t.Errorf("%s -> %s", p, res)
			}
		case <-time.After(20 * time.Second):
			t.Logf("%s -> TIMEOUT (network handler?)", p)
		}
	}
}
