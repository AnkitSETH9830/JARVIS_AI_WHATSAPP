package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsConnectionHealthy(t *testing.T) {
	for _, s := range []string{"open", "OPEN", "connected", " connected "} {
		if !isConnectionHealthy(s) {
			t.Errorf("expected %q to be healthy", s)
		}
	}
	for _, s := range []string{"", "disconnected", "connecting", "logged_out", "qr_pending"} {
		if isConnectionHealthy(s) {
			t.Errorf("expected %q not to be healthy", s)
		}
	}
}

func TestCountAntiDeleteMuted(t *testing.T) {
	m := map[string]bool{
		"a@s.whatsapp.net": true,
		"b@s.whatsapp.net": false,
		"c@g.us":           false,
	}
	if got := countAntiDeleteMuted(m); got != 2 {
		t.Fatalf("got %d, want 2", got)
	}
}

func TestLogBridgeWriterClassifiesLevels(t *testing.T) {
	logsMu.Lock()
	orig := recentLogs
	recentLogs = make([]LogEntry, 0, 16)
	logsMu.Unlock()
	defer func() {
		logsMu.Lock()
		recentLogs = orig
		logsMu.Unlock()
	}()

	bw := NewLogBridgeWriter()
	_, _ = bw.Write([]byte("2026/12/23 05:39:47 [CMD] chat=123 handled \"/start\" err=<nil>\n"))
	_, _ = bw.Write([]byte("2026/12/23 05:40:00 [WA] connection error: EOF\n"))
	_, _ = bw.Write([]byte("2026/12/23 05:40:01 05:54:21.365 [WhatsApp/Socket WARN] Error sending close to websocket: EOF\n"))

	logsMu.RLock()
	defer logsMu.RUnlock()
	if len(recentLogs) != 3 {
		t.Fatalf("expected 3 captured logs, got %d", len(recentLogs))
	}
	if recentLogs[0].Level != "CMD" {
		t.Errorf("expected CMD, got %s (%s)", recentLogs[0].Level, recentLogs[0].Message)
	}
	if recentLogs[1].Level != "ERROR" {
		t.Errorf("expected ERROR, got %s (%s)", recentLogs[1].Level, recentLogs[1].Message)
	}
	if recentLogs[2].Level != "WARN" {
		t.Errorf("expected WARN, got %s (%s)", recentLogs[2].Level, recentLogs[2].Message)
	}
}

func TestHandleCompanionLogsFilter(t *testing.T) {
	logsMu.Lock()
	orig := recentLogs
	recentLogs = []LogEntry{
		{Level: "INFO", Message: "boot complete"},
		{Level: "ERROR", Message: "socket failed EOF"},
		{Level: "CMD", Message: "handled /start"},
	}
	logsMu.Unlock()
	defer func() {
		logsMu.Lock()
		recentLogs = orig
		logsMu.Unlock()
	}()

	req := httptest.NewRequest(http.MethodGet, "/api/companion/logs?source=runtime&level=ERROR&q=socket", nil)
	rec := httptest.NewRecorder()
	handleCompanionLogs(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var payload struct {
		Count int `json:"count"`
		Lines []struct {
			Level   string `json:"level"`
			Message string `json:"message"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if payload.Count != 1 || payload.Lines[0].Level != "ERROR" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}
