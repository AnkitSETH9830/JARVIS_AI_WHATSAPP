package whatsapp

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/polymorfa/hypermeow"
	"github.com/polymorfa/hypermeow/store/sqlstore"
	waLog "github.com/polymorfa/hypermeow/util/log"
	meowcallerLib "github.com/purpshell/meowcaller"
	"github.com/rs/zerolog"
)

type WhatsAppService struct {
	Client          *whatsmeow.Client
	CallerClient    *meowcallerLib.Client
	container       *sqlstore.Container
	qrCodeStr       string
	pairCode        string
	pairCodeAt      time.Time
	connectionState string
	startTime       time.Time
	isCatchingUp    bool
	mu              sync.RWMutex
}

var (
	GlobalWA        *WhatsAppService
	callerLogMu     sync.RWMutex
	onCallerLogFunc func(level, msg string)
	eventLogMu      sync.RWMutex
	onEventLogFunc  func(level, msg string)
)

// SetEventLogHandler registers a callback for WhatsApp lifecycle, command, and shield events.
func SetEventLogHandler(fn func(level, msg string)) {
	eventLogMu.Lock()
	defer eventLogMu.Unlock()
	onEventLogFunc = fn
}

func emitEventLog(level, msg string) {
	eventLogMu.RLock()
	fn := onEventLogFunc
	eventLogMu.RUnlock()
	if fn != nil {
		fn(level, msg)
	}
}

// SetCallerLogHandler registers a callback for low-level meowcaller VoIP events
func SetCallerLogHandler(fn func(level, msg string)) {
	callerLogMu.Lock()
	defer callerLogMu.Unlock()
	onCallerLogFunc = fn
}

type callerLogBridgeWriter struct{}

func (w *callerLogBridgeWriter) Write(p []byte) (n int, err error) {
	if len(p) == 0 {
		return 0, nil
	}
	var entry struct {
		Level   string `json:"level"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(p, &entry); err == nil && entry.Message != "" {
		lvl := strings.ToUpper(entry.Level)
		if lvl == "TRACE" || lvl == "DEBUG" {
			return len(p), nil
		}
		if lvl == "" {
			lvl = "INFO"
		}
		log.Printf("[VoIP-Core] %s: %s", lvl, entry.Message)

		callerLogMu.RLock()
		fn := onCallerLogFunc
		callerLogMu.RUnlock()
		if fn != nil {
			fn(lvl, "[VoIP-Core] "+entry.Message)
		}
	}
	return len(p), nil
}

func NewWhatsAppService(dbPath string) (*WhatsAppService, error) {
	if dbPath == "" {
		dbPath = filepath.Join("data", "prismbot.db")
	}

	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, err
	}

	dbLog := waLog.Stdout("Database", "WARN", true)
	dbURI := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)", dbPath)

	log.Println("[WA] Opening SQLite container...")
	ctx := context.Background()
	container, err := sqlstore.New(ctx, "sqlite", dbURI, dbLog)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize sqlite container: %w", err)
	}

	log.Println("[WA] Getting first device...")
	deviceStore, err := container.GetFirstDevice(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get device store: %w", err)
	}

	log.Println("[WA] Creating whatsmeow client...")
	clientLog := waLog.Stdout("WhatsApp", "WARN", true)
	client := whatsmeow.NewClient(deviceStore, clientLog)

	log.Println("[WA] Creating meowcaller client...")
	bridge := &callerLogBridgeWriter{}
	callerLog := zerolog.New(bridge).Level(zerolog.InfoLevel).With().Timestamp().Str("subsystem", "meowcaller").Logger()
	callerClient := meowcallerLib.NewClient(client, meowcallerLib.WithLogger(callerLog))
	log.Println("[WA] meowcaller client created successfully")

	service := &WhatsAppService{
		Client:          client,
		CallerClient:    callerClient,
		container:       container,
		connectionState: "disconnected",
		startTime:       time.Now(),
		isCatchingUp:    false,
	}
	GlobalWA = service
	return service, nil
}

func (w *WhatsAppService) Start(ctx context.Context) error {
	w.mu.Lock()
	w.connectionState = "connecting"
	w.mu.Unlock()

	log.Printf("[WA] Checking device registration: Store.ID = %v", w.Client.Store.ID)
	if w.Client.Store.ID == nil {
		go w.runPairingLoop(ctx)
	} else {
		if err := w.Client.Connect(); err != nil {
			return fmt.Errorf("failed to connect: %w", err)
		}
		w.mu.Lock()
		w.connectionState = "open"
		w.mu.Unlock()
		fmt.Println("WhatsApp connected to existing session.")
	}

	return nil
}

// runPairingLoop keeps a fresh QR / pairing code alive until a session links.
func (w *WhatsAppService) runPairingLoop(ctx context.Context) {
	phone := strings.TrimSpace(os.Getenv("PAIR_PHONE"))
	for {
		if ctx.Err() != nil {
			return
		}
		if w.Client.Store.ID != nil {
			w.SetConnectionState("open")
			return
		}

		qrChan, err := w.Client.GetQRChannel(ctx)
		if err != nil {
			log.Printf("[WA] GetQRChannel failed: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}
		log.Println("[WA] Connecting for QR / pairing code...")
		if err := w.Client.Connect(); err != nil {
			log.Printf("[WA] Connect failed: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}

		var pairMu sync.Mutex
		lastPairRequest := time.Time{}
		requestPair := func() {
			pairMu.Lock()
			if time.Since(lastPairRequest) < 60*time.Second {
				pairMu.Unlock()
				return
			}
			lastPairRequest = time.Now()
			pairMu.Unlock()
			go w.requestPairCode(phone)
		}

		for evt := range qrChan {
			if evt.Event == "code" {
				w.mu.Lock()
				w.qrCodeStr = evt.Code
				if !w.pairCodeAt.IsZero() && time.Since(w.pairCodeAt) > 140*time.Second {
					w.pairCode = ""
					w.pairCodeAt = time.Time{}
				}
				havePair := w.pairCode != ""
				if !havePair {
					w.connectionState = "qr_pending"
				}
				w.mu.Unlock()

				if phone != "" && !havePair {
					requestPair()
				}
			} else if evt.Event == "success" {
				w.mu.Lock()
				w.qrCodeStr = ""
				w.pairCode = ""
				w.pairCodeAt = time.Time{}
				w.connectionState = "open"
				w.mu.Unlock()
				fmt.Println("WhatsApp authentication successful.")
				return
			}
		}

		// Channel closed: code expired. Refresh.
		w.mu.Lock()
		w.pairCode = ""
		w.pairCodeAt = time.Time{}
		w.qrCodeStr = ""
		w.connectionState = "pairing_expired"
		w.mu.Unlock()
		w.Client.Disconnect()
		time.Sleep(3 * time.Second)
	}
}

// requestPairCode asks WhatsApp for an 8-character phone-linking code.
func (w *WhatsAppService) requestPairCode(phone string) {
	time.Sleep(1200 * time.Millisecond)
	code, err := w.Client.PairPhone(context.Background(), phone, false, whatsmeow.PairClientChrome, "Chrome (Linux)")
	if err != nil {
		log.Printf("[WA] PairPhone failed: %v", err)
		return
	}
	w.mu.Lock()
	w.pairCode = code
	w.pairCodeAt = time.Now()
	w.connectionState = "pair_code_pending"
	w.mu.Unlock()
	emitEventLog("INFO", "[WA] New pairing code generated")
	fmt.Println("WhatsApp pairing code:", code)
}

// GetPairCode returns the active phone-linking code (empty if none).
func (w *WhatsAppService) GetPairCode() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.pairCode != "" && !w.pairCodeAt.IsZero() && time.Since(w.pairCodeAt) > 155*time.Second {
		return ""
	}
	return w.pairCode
}

func (w *WhatsAppService) GetQRCode() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.qrCodeStr
}

func (w *WhatsAppService) GetConnectionState() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.connectionState
}

func (w *WhatsAppService) SetConnectionState(state string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.connectionState = state
}

func (w *WhatsAppService) Disconnect() {
	if w.Client != nil {
		w.Client.Disconnect()
	}
}

func (w *WhatsAppService) GetStartTime() time.Time {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.startTime
}

func (w *WhatsAppService) IsCatchingUp() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.isCatchingUp
}

func (w *WhatsAppService) SetCatchingUp(catchingUp bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.isCatchingUp = catchingUp
}
