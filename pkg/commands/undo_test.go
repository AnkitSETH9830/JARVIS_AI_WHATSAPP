package commands

import (
	"testing"

	"github.com/polymorfa/hypermeow/types"
)

func TestUndoTrackerAndCollectScope(t *testing.T) {
	undoMu.Lock()
	orig := trackedBotMsgs
	trackedBotMsgs = make([]trackedBotMsg, 0, 16)
	undoMu.Unlock()
	defer func() {
		undoMu.Lock()
		trackedBotMsgs = orig
		undoMu.Unlock()
	}()

	self := types.NewJID("100000000000001", types.HiddenUserServer)
	target := types.NewJID("919999999999", types.DefaultUserServer)
	other := types.NewJID("918888888888", types.DefaultUserServer)

	recordBotSent(self, "M1")
	recordBotSent(target, "M2")
	recordBotSent(other, "M3")
	recordBotSent(self, "M1") // duplicate ignored

	scoped := collectUndoTargets(self, target, 10, false)
	if len(scoped) != 2 {
		t.Fatalf("expected 2 scoped targets (self + target), got %d: %+v", len(scoped), scoped)
	}
	if scoped[0].MsgID != "M2" || scoped[1].MsgID != "M1" {
		t.Fatalf("expected newest-first [M2, M1], got %+v", scoped)
	}

	all := collectUndoTargets(self, target, 10, true)
	if len(all) != 3 {
		t.Fatalf("expected 3 targets with allChats=true, got %d", len(all))
	}

	pruneTrackedMsgs(map[string]bool{"M2": true})
	after := collectUndoTargets(self, target, 10, true)
	if len(after) != 2 {
		t.Fatalf("expected 2 remaining after prune, got %d", len(after))
	}
}
