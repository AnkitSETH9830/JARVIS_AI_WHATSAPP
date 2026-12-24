package commands

import (
	"strings"
	"testing"
	"time"

	"whatsapp-bot/pkg/store"
)

func TestFormatEditedList(t *testing.T) {
	items := []store.EditedMessageAudit{
		{
			ID:         "E1",
			ChatJID:    "120363001@g.us",
			ChatName:   "Study Group",
			SenderJID:  "919876543210@s.whatsapp.net",
			SenderName: "Rahul",
			BeforeText: "exam postponed",
			AfterText:  "exam tomorrow",
			EditedAt:   time.Now(),
		},
	}
	out := formatEditedList("Edited Messages · Study Group", items)
	for _, want := range []string{"Edited Messages · Study Group", "Rahul", "Study Group", "*Before:* exam postponed", "*After:* exam tomorrow"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output:\n%s", want, out)
		}
	}
}
