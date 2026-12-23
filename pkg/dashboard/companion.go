package dashboard

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"whatsapp-bot/pkg/health"
	"whatsapp-bot/pkg/pool"
	"whatsapp-bot/pkg/store"
	"whatsapp-bot/pkg/whatsapp"
)

//go:embed companion/index.html
var companionHTML []byte

// handleCompanionPage serves the standalone Companion UI.
func handleCompanionPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(companionHTML)
}

// handleCompanionOverview returns the single JSON payload the Companion app polls.
func handleCompanionOverview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	connState := "disconnected"
	qr := ""
	pairCode := ""
	var user interface{}
	var lastActivity string
	if whatsapp.GlobalWA != nil {
		connState = whatsapp.GlobalWA.GetConnectionState()
		qr = whatsapp.GlobalWA.GetQRCode()
		pairCode = whatsapp.GlobalWA.GetPairCode()
		if whatsapp.GlobalWA.Client != nil && whatsapp.GlobalWA.Client.Store.ID != nil {
			id := whatsapp.GlobalWA.Client.Store.ID.String()
			user = map[string]string{
				"id":    id,
				"phone": strings.Split(id, "@")[0],
			}
		}
	}

	bot := map[string]interface{}{
		"connectionState": connState,
		"qrCode":          qr,
		"pairCode":        pairCode,
		"user":            user,
	}
	if store.GlobalStore != nil {
		bot["isSleeping"] = store.GlobalStore.IsSleeping()
		bot["cachedMessages"] = store.GlobalStore.Count()
		bot["antiDeleteChats"] = store.GlobalStore.AntiDeleteCount()
		bot["featureChats"] = store.GlobalStore.FeatureCount()
		bot["contacts"] = store.GlobalStore.ContactsCount()
		lastActivity = store.GlobalStore.LastActivity().Format(time.RFC3339)
		bot["lastActivity"] = lastActivity
	}
	if pool.GlobalPool != nil {
		bot["activeWorkers"] = pool.GlobalPool.ActiveWorkers()
		bot["totalProcessed"] = pool.GlobalPool.TotalProcessed()
	}

	// Storage
	mediaFiles := 0
	if entries, err := os.ReadDir(filepath.Join("data", "media")); err == nil {
		mediaFiles = len(entries)
	}
	deletedCount := 0
	if store.GlobalPersistent != nil {
		deletedCount = len(store.GlobalPersistent.GetDeletedMessages(1000))
	}

	// Heartbeat
	var beat interface{}
	if raw, err := os.ReadFile(filepath.Join("data", "heartbeat.json")); err == nil {
		var b health.Beat
		if json.Unmarshal(raw, &b) == nil {
			beat = b
		}
	}

	// Deleted audit history (newest first, capped)
	deletedOut := make([]map[string]interface{}, 0, 40)
	if store.GlobalPersistent != nil {
		items := store.GlobalPersistent.GetDeletedMessages(40)
		for i := len(items) - 1; i >= 0; i-- {
			it := items[i]
			name := it.SenderName
			if name == "" {
				name = it.PushName
			}
			if name == "" {
				name = strings.Split(it.SenderJID, "@")[0]
			}
			chat := it.ChatName
			if chat == "" {
				chat = strings.Split(it.ChatJID, "@")[0]
			}
			deletedOut = append(deletedOut, map[string]interface{}{
				"id":        it.ID,
				"chat":      chat,
				"sender":    name,
				"text":      it.Text,
				"mediaType": it.MediaType,
				"hasMedia":  it.LocalFilePath != "",
				"deletedAt": it.DeletedAt.Format(time.RFC3339),
			})
		}
	}

	// Live log (newest first)
	logsMu.RLock()
	logsOut := make([]LogEntry, 0, 50)
	for i := len(recentLogs) - 1; i >= 0 && len(logsOut) < 50; i-- {
		logsOut = append(logsOut, recentLogs[i])
	}
	logsMu.RUnlock()

	resp := map[string]interface{}{
		"time":       time.Now().Format(time.RFC3339),
		"uptimeSecs": int64(time.Since(startEpoch).Seconds()),
		"process": map[string]interface{}{
			"pid":        os.Getpid(),
			"uptimeSecs": int64(health.Uptime().Seconds()),
		},
		"server": map[string]interface{}{
			"go":         runtime.Version(),
			"os":         runtime.GOOS,
			"arch":       runtime.GOARCH,
			"goroutines": runtime.NumGoroutine(),
			"memAllocMB": float64(m.Alloc) / (1024 * 1024),
			"memSysMB":   float64(m.Sys) / (1024 * 1024),
			"heapMB":     float64(m.HeapAlloc) / (1024 * 1024),
			"cpus":       runtime.NumCPU(),
		},
		"bot": bot,
		"storage": map[string]interface{}{
			"mediaFiles":     mediaFiles,
			"deletedRecords": deletedCount,
		},
		"heartbeat": beat,
		"deleted":   deletedOut,
		"logs":      logsOut,
	}
	_ = json.NewEncoder(w).Encode(resp)
}
