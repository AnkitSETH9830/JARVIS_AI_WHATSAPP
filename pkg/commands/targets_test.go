package commands

import (
	"testing"

	"github.com/polymorfa/hypermeow/types"
)

func TestBuildTargetUI(t *testing.T) {
	opts := []targetOption{
		{JID: types.NewJID("120363001", types.GroupServer), Name: "Sample Community", Kind: "Community", Del: 3},
		{JID: types.NewJID("120363002", types.GroupServer), Name: "Notices", Kind: "Announce", Del: 1},
		{JID: types.NewJID("919999999999", types.DefaultUserServer), Name: "Alice Example", Kind: "DM", Del: 0},
	}
	secs, btns := buildTargetUI(opts)
	if len(secs) != 3 {
		t.Fatalf("expected 3 sections (groups, dms, reset), got %d", len(secs))
	}
	if len(secs[0].Rows) != 2 || len(secs[1].Rows) != 1 || len(secs[2].Rows) != 1 {
		t.Fatalf("unexpected section counts: %+v", secs)
	}
	for _, s := range secs {
		for _, r := range s.Rows {
			if !IsInteractiveSelection(r.ID) {
				t.Errorf("row ID %q missing prefix", r.ID)
			}
			if len(r.Title) > 24 || len(r.Description) > 72 {
				t.Errorf("row exceeds WhatsApp limits: %+v", r)
			}
		}
	}
	if len(btns) != 2 {
		t.Fatalf("expected 2 quick buttons, got %d", len(btns))
	}
}
