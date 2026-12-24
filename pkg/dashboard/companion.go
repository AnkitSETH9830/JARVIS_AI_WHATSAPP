package dashboard

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"whatsapp-bot/pkg/health"
	"whatsapp-bot/pkg/pool"
	"whatsapp-bot/pkg/store"
	"whatsapp-bot/pkg/whatsapp"
)

//go:embed companion/index.html
var companionHTML []byte

var ansiEscapeRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// handleCompanionPage serves the standalone Companion UI.
func handleCompanionPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(companionHTML)
}

func isConnectionHealthy(state string) bool {
	s := strings.ToLower(strings.TrimSpace(state))
	return s == "open" || s == "connected"
}

func countAntiDeleteMuted(m map[string]bool) int {
	muted := 0
	for _, enabled := range m {
		if !enabled {
			muted++
		}
	}
	return muted
}

// readLogTail reads up to maxLines non-empty lines from path (newest first), stripping ANSI codes.
func readLogTail(path string, maxLines int) []string {
	f, err := os.Open(path)
	if err != nil {
		return []string{}
	}
	defer f.Close()

	lines := make([]string, 0, maxLines)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		line := strings.TrimSpace(ansiEscapeRE.ReplaceAllString(sc.Text(), ""))
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	out := make([]string, len(lines))
	for i := range lines {
		out[i] = lines[len(lines)-1-i]
	}
	return out
}

// handleCompanionLogs returns filtered log lines from memory, data/prismx.log, or data/watchdog.log.
func handleCompanionLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	source := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("source")))
	if source == "" {
		source = "runtime"
	}
	levelFilter := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))
	if levelFilter == "" {
		levelFilter = "ALL"
	}
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	limit := 150
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if v, err := strconv.Atoi(lStr); err == nil && v > 0 && v <= 500 {
			limit = v
		}
	}

	type lineItem struct {
		Timestamp string `json:"timestamp"`
		Level     string `json:"level"`
		Message   string `json:"message"`
		Source    string `json:"source"`
	}

	out := make([]lineItem, 0, limit)
	matchesFilter := func(lvl, msg string) bool {
		if levelFilter != "ALL" && lvl != levelFilter {
			return false
		}
		if query != "" && !strings.Contains(strings.ToLower(msg), query) {
			return false
		}
		return true
	}

	scanLimit := limit
	if levelFilter != "ALL" || query != "" {
		scanLimit = 1000
	}

	switch source {
	case "watchdog":
		for _, line := range readLogTail(filepath.Join("data", "watchdog.log"), scanLimit) {
			if len(out) >= limit {
				break
			}
			lvl := "INFO"
			if strings.Contains(line, "exit code=") && !strings.Contains(line, "exit code=0") {
				lvl = "ERROR"
			} else if strings.Contains(line, "exit code=0") {
				lvl = "WARN"
			}
			if matchesFilter(lvl, line) {
				out = append(out, lineItem{Level: lvl, Message: line, Source: "watchdog"})
			}
		}

	case "file":
		for _, line := range readLogTail(filepath.Join("data", "prismx.log"), scanLimit) {
			if len(out) >= limit {
				break
			}
			lvl := classifyLogLevel(line)
			if matchesFilter(lvl, line) {
				out = append(out, lineItem{Level: lvl, Message: line, Source: "prismx.log"})
			}
		}

	default:
		logsMu.RLock()
		for i := len(recentLogs) - 1; i >= 0 && len(out) < limit; i-- {
			l := recentLogs[i]
			lvl := strings.ToUpper(l.Level)
			if matchesFilter(lvl, l.Message) {
				out = append(out, lineItem{
					Timestamp: l.Timestamp.Format(time.RFC3339),
					Level:     lvl,
					Message:   l.Message,
					Source:    "live",
				})
			}
		}
		logsMu.RUnlock()
		// Supplement with tailed file logs when live buffer is sparse (e.g. just restarted).
		if len(out) < 20 && query == "" && levelFilter == "ALL" {
			seen := make(map[string]bool, len(out))
			for _, it := range out {
				seen[it.Message] = true
			}
			for _, line := range readLogTail(filepath.Join("data", "prismx.log"), limit) {
				if len(out) >= limit {
					break
				}
				if seen[line] {
					continue
				}
				out = append(out, lineItem{
					Level:   classifyLogLevel(line),
					Message: line,
					Source:  "prismx.log",
				})
			}
		}
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"source": source,
		"level":  levelFilter,
		"count":  len(out),
		"lines":  out,
	})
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
		"connectionState":     connState,
		"online":              isConnectionHealthy(connState),
		"qrCode":              qr,
		"pairCode":            pairCode,
		"user":                user,
		"antiDeleteDefaultOn": true,
	}
	if store.GlobalStore != nil {
		bot["isSleeping"] = store.GlobalStore.IsSleeping()
		bot["cachedMessages"] = store.GlobalStore.Count()
		bot["antiDeleteChats"] = store.GlobalStore.AntiDeleteCount()
		bot["antiDeleteMutedChats"] = countAntiDeleteMuted(store.GlobalStore.GetAllAntiDeleteChats())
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
		for _, e := range entries {
			if !e.IsDir() {
				mediaFiles++
			}
		}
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

	// Watchdog summary
	watchdogTail := readLogTail(filepath.Join("data", "watchdog.log"), 20)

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

	// Live log (newest first) + error count
	logsMu.RLock()
	logsOut := make([]LogEntry, 0, 80)
	errorCount := 0
	warnCount := 0
	for i := len(recentLogs) - 1; i >= 0; i-- {
		lvl := strings.ToUpper(recentLogs[i].Level)
		if lvl == "ERROR" {
			errorCount++
		} else if lvl == "WARN" {
			warnCount++
		}
		if len(logsOut) < 80 {
			logsOut = append(logsOut, recentLogs[i])
		}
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
		"watchdog":  watchdogTail,
		"deleted":   deletedOut,
		"logs":      logsOut,
		"logStats": map[string]int{
			"errors": errorCount,
			"warns":  warnCount,
			"total":  len(logsOut),
		},
	}
	_ = json.NewEncoder(w).Encode(resp)
}
