package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// EditedMessageAudit stores the original (before) and edited (after) text of a message.
type EditedMessageAudit struct {
	ID         string    `json:"id"`
	ChatJID    string    `json:"chatJid"`
	ChatName   string    `json:"chatName"`
	SenderJID  string    `json:"senderJid"`
	SenderName string    `json:"senderName"`
	BeforeText string    `json:"beforeText"`
	AfterText  string    `json:"afterText"`
	EditTrail  []string  `json:"editTrail,omitempty"`
	EditedAt   time.Time `json:"editedAt"`
}

const maxEditedRecords = 500

var (
	editMu      sync.RWMutex
	editLoaded  bool
	editRecords []EditedMessageAudit
	editFile    = filepath.Join("data", "edited_messages.json")
)

func ensureEditLoadedLocked() {
	if editLoaded {
		return
	}
	editLoaded = true
	if raw, err := os.ReadFile(editFile); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &editRecords)
	}
	if editRecords == nil {
		editRecords = make([]EditedMessageAudit, 0, 32)
	}
}

func saveEditRecordsLocked() {
	_ = os.MkdirAll(filepath.Dir(editFile), 0755)
	if raw, err := json.MarshalIndent(editRecords, "", "  "); err == nil {
		_ = os.WriteFile(editFile, raw, 0644)
	}
}

// RecordEdit appends a before/after edit record and persists it to disk.
func RecordEdit(rec EditedMessageAudit) {
	if rec.ID == "" {
		return
	}
	if rec.EditedAt.IsZero() {
		rec.EditedAt = time.Now()
	}
	editMu.Lock()
	defer editMu.Unlock()
	ensureEditLoadedLocked()
	editRecords = append(editRecords, rec)
	if len(editRecords) > maxEditedRecords {
		editRecords = editRecords[len(editRecords)-maxEditedRecords:]
	}
	saveEditRecordsLocked()
}

// GetEditedMessages returns the newest `limit` edit records across all chats.
func GetEditedMessages(limit int) []EditedMessageAudit {
	if limit <= 0 {
		limit = 20
	}
	editMu.Lock()
	defer editMu.Unlock()
	ensureEditLoadedLocked()
	if len(editRecords) == 0 {
		return []EditedMessageAudit{}
	}
	if limit > len(editRecords) {
		limit = len(editRecords)
	}
	out := make([]EditedMessageAudit, limit)
	for i := 0; i < limit; i++ {
		out[i] = editRecords[len(editRecords)-1-i]
	}
	return out
}

// GetEditedMessagesForChat returns the newest `limit` edit records for chatJID.
func GetEditedMessagesForChat(chatJID string, limit int) []EditedMessageAudit {
	if limit <= 0 {
		limit = 20
	}
	want := cleanJID(chatJID)
	editMu.Lock()
	defer editMu.Unlock()
	ensureEditLoadedLocked()
	out := make([]EditedMessageAudit, 0, limit)
	for i := len(editRecords) - 1; i >= 0 && len(out) < limit; i-- {
		if cleanJID(editRecords[i].ChatJID) == want {
			out = append(out, editRecords[i])
		}
	}
	return out
}

// ClearEditedMessages wipes all stored edit audit records.
func ClearEditedMessages() {
	editMu.Lock()
	defer editMu.Unlock()
	editLoaded = true
	editRecords = make([]EditedMessageAudit, 0)
	saveEditRecordsLocked()
}
