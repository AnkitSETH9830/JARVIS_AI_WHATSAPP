package main

import (
	_ "whatsapp-bot/pkg/envfix"

	"context"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	whatsmeow "github.com/polymorfa/hypermeow"
	hmstore "github.com/polymorfa/hypermeow/store"

	"whatsapp-bot/pkg/commands"
	"whatsapp-bot/pkg/config"
	"whatsapp-bot/pkg/dashboard"
	"whatsapp-bot/pkg/gemini"
	"whatsapp-bot/pkg/health"
	"whatsapp-bot/pkg/meowcaller"
	"whatsapp-bot/pkg/pool"
	"whatsapp-bot/pkg/scheduler"
	"whatsapp-bot/pkg/store"
	"whatsapp-bot/pkg/whatsapp"
)

// fixDNS pins the pure-Go resolver to redundant public resolvers. On Android the
// CGO-free binary has no /etc/resolv.conf and falls back to 127.0.0.1:53.
// Rotating across multiple DNS servers prevents Wi-Fi handoffs that block or
// drop UDP to 8.8.8.8:53 from stalling reconnects.
func fixDNS() {
	servers := []string{"8.8.8.8:53", "1.1.1.1:53", "8.8.4.4:53", "9.9.9.9:53"}
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			var lastErr error
			for _, srv := range servers {
				d := net.Dialer{Timeout: 2500 * time.Millisecond}
				conn, err := d.DialContext(ctx, "udp", srv)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}

func refreshWAWebVersion() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	v, err := whatsmeow.GetLatestVersion(ctx, nil)
	if err != nil || v == nil {
		log.Printf("[WA] version refresh failed: %v", err)
		return
	}
	hmstore.SetWAVersion(*v)
	log.Printf("[WA] client version -> %s", v.String())
}

func main() {
	log.SetOutput(io.MultiWriter(os.Stderr, dashboard.NewLogBridgeWriter()))
	fixDNS()
	refreshWAWebVersion()
	log.Println("starting PrismX (PrismWA fork)")

	cfg := config.LoadConfig()
	stopHeartbeat := health.Start("data", 10*time.Second)
	defer stopHeartbeat()

	rootCtx, rootCancel := context.WithCancel(context.Background())
	defer rootCancel()

	msgStore := store.InitMessageStore(rootCtx, cfg.MaxCacheMessages)
	_ = store.InitPersistentStore("data")
	_ = store.InitReportsStore("data")

	aiClient := gemini.NewClient(cfg.GeminiAPIKey, cfg.GeminiModel)
	aiClient.SetThinkingLevel(cfg.ThinkingLevel)
	aiClient.ConfigureOpenRouter(cfg.OpenRouterAPIKey, cfg.OpenRouterModel, cfg.OpenRouterURL)
	aiClient.ConfigureGroq(cfg.GroqAPIKey, cfg.GroqModel, cfg.GroqURL)
	if err := aiClient.SetProvider(cfg.AIProvider); err != nil {
		log.Printf("AI Provider initialization note: %v (active provider: %s)", err, aiClient.GetProvider())
	} else {
		log.Printf("AI Provider initialized: %s (model: %s)", aiClient.GetProvider(), aiClient.GetActiveModel())
	}
	if cfg.GeminiAPIKey == "" && cfg.OpenRouterAPIKey == "" && cfg.GroqAPIKey == "" {
		log.Println("warning: No AI API keys configured in .env (GEMINI_API_KEY, OPENROUTER_API_KEY, or GROQ_API_KEY)")
	}

	workerPool := pool.NewWorkerPool(cfg.WorkerPoolSize, 1000)

	// Command Registrations
	registry := commands.InitRegistry()
	commands.RegisterSystemCommands(registry)
	commands.RegisterAICommands(registry)
	commands.RegisterToolsCommands(registry)
	commands.RegisterAdminCommands(registry)
	commands.RegisterSchedulerCommands(registry)
	commands.RegisterMediaCommands(registry)
	commands.RegisterDeletedCommands(registry)
	commands.RegisterStatusReportAndDeadlineCommands(registry)
	commands.RegisterPartyCommands(registry)
	commands.RegisterStartCommands(registry)
	commands.RegisterVanishCommands(registry)
	commands.RegisterUDLCommands(registry)
	commands.RegisterOpsCommands(registry)
	commands.RegisterUndoCommands(registry)
	commands.RegisterTargetCommands(registry)
	commands.RegisterEditCommands(registry)
	commands.RegisterChannelCommands(registry)

	if err := dashboard.StartDashboardServer(cfg.DashboardPort); err != nil {
		log.Printf("dashboard server failed to start: %v", err)
	}

	log.Println("Initializing WhatsApp service...")
	whatsapp.SetCallerLogHandler(dashboard.LogEvent)
	whatsapp.SetEventLogHandler(dashboard.LogEvent)
	waService, err := whatsapp.NewWhatsAppService("data/prismbot.db")
	if err != nil {
		log.Fatalf("failed to initialize WhatsApp service: %v", err)
	}
	log.Println("WhatsApp service created successfully")

	meowcaller.GlobalManager.Init(waService.CallerClient, waService.Client)
	meowcaller.GlobalManager.SetLogHandler(dashboard.LogEvent)

	waService.RegisterEventHandler(registry)

	log.Println("Starting WhatsApp connection...")
	if err := waService.Start(rootCtx); err != nil {
		log.Fatalf("failed to start WhatsApp connection: %v", err)
	}
	log.Println("WhatsApp Start completed successfully")

	// Restore active reminder timers
	commands.RestoreReminders(waService.Client)

	// Start daily midnight cron for status reports and PFP countdown updates
	scheduler.StartDailyMidnightCron(waService.Client)

	dashboard.LogEvent("INFO", "PrismBot started successfully with all commands")

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	<-sigChan
	log.Println("termination signal received, stopping...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()

	rootCancel()
	waService.Disconnect()
	workerPool.Shutdown()
	msgStore.Close()
	_ = dashboard.StopDashboardServer(shutdownCtx)

	log.Println("shutdown complete")
}
