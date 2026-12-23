package health

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Beat is the heartbeat payload the watchdog and the companion app read.
type Beat struct {
	PID          int       `json:"pid"`
	Time         time.Time `json:"time"`
	UptimeSecs   int64     `json:"uptimeSecs"`
	GoVersion    string    `json:"goVersion"`
	NumGoroutine int       `json:"numGoroutine"`
	MemAllocMB   float64   `json:"memAllocMB"`
}

var started = time.Now()

// Uptime is the process uptime.
func Uptime() time.Duration { return time.Since(started) }

// Start writes data/heartbeat.json every interval. Call the returned func to stop.
func Start(dir string, interval time.Duration) (stop func()) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	if dir == "" {
		dir = "data"
	}

	stopCh := make(chan struct{})
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		write := func() {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			b := Beat{
				PID:          os.Getpid(),
				Time:         time.Now(),
				UptimeSecs:   int64(Uptime().Seconds()),
				GoVersion:    runtime.Version(),
				NumGoroutine: runtime.NumGoroutine(),
				MemAllocMB:   float64(m.Alloc) / (1024 * 1024),
			}
			data, err := json.Marshal(b)
			if err != nil {
				return
			}
			_ = os.MkdirAll(dir, 0755)
			tmp := filepath.Join(dir, "heartbeat.json.tmp")
			dst := filepath.Join(dir, "heartbeat.json")
			if os.WriteFile(tmp, data, 0644) == nil {
				_ = os.Rename(tmp, dst)
			}
		}

		write()
		for {
			select {
			case <-ticker.C:
				write()
			case <-stopCh:
				return
			}
		}
	}()

	return func() { close(stopCh) }
}
