package main

//go:generate go run github.com/google/wire/cmd/wire

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/bepusdt"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/mihomo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/setup"
	"github.com/Wei-Shaw/sub2api/internal/web"

	"github.com/gin-gonic/gin"
)

//go:embed VERSION
var embeddedVersion string

// Build-time variables (can be set by ldflags)
var (
	Version   = ""
	Commit    = "unknown"
	Date      = "unknown"
	BuildType = "source" // "source" for manual builds, "release" for CI builds (set by ldflags)
)

func init() {
	// 如果 Version 已通过 ldflags 注入（例如 -X main.Version=...），则不要覆盖。
	if strings.TrimSpace(Version) != "" {
		return
	}

	// 默认从 embedded VERSION 文件读取版本号（编译期打包进二进制）。
	Version = strings.TrimSpace(embeddedVersion)
	if Version == "" {
		Version = "0.0.0-dev"
	}
}

// initLogger configures the default slog handler based on gin.Mode().
// In non-release mode, Debug level logs are enabled.
func main() {
	logger.InitBootstrap()
	defer logger.Sync()

	// Parse command line flags
	setupMode := flag.Bool("setup", false, "Run setup wizard in CLI mode")
	showVersion := flag.Bool("version", false, "Show version information")
	showLBCapabilities := flag.Bool("lb-capabilities", false, "Show supported traffic maintenance protocol without starting services")
	migrateMihomo := flag.String("migrate-mihomo", "", "Stage legacy Mihomo into the specified Sub2API data directory (root deployment only)")
	checkMihomo := flag.String("check-managed-mihomo", "", "Check managed Mihomo in the specified data directory")
	migrateOnly := flag.Bool("migrate-only", false, "Apply database migrations and exit")
	checkMigrations := flag.Bool("check-migrations", false, "Validate database migrations without writing and exit")
	flag.Parse()
	if *showLBCapabilities {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"maintenance_protocol": 1, "version": Version, "commit": Commit})
		return
	}
	if err := validateMigrationFlags(*migrateOnly, *checkMigrations, *setupMode, *showVersion, *migrateMihomo, *checkMihomo, flag.Args()); err != nil {
		log.Print(err)
		os.Exit(2)
	}
	if *migrateOnly || *checkMigrations {
		runMigrationCommand(*checkMigrations)
		return
	}
	if *checkMihomo != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := mihomo.CheckManaged(ctx, *checkMihomo); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *migrateMihomo != "" {
		if os.Geteuid() != 0 {
			log.Fatal("Mihomo migration requires root")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := mihomo.PrepareLegacy(ctx, *migrateMihomo, "/etc/mihomo-codex/config.yaml", "/var/lib/mihomo-codex/providers/airport.yaml", "/usr/local/bin/mihomo"); err != nil {
			log.Fatalf("Mihomo migration failed: %v", err)
		}
		log.Print("Mihomo migration staged; original configuration retained")
		return
	}

	if *showVersion {
		log.Printf("Sub2API %s (commit: %s, built: %s)\n", Version, Commit, Date)
		return
	}

	// A validate follower must never enter auto-setup (which applies migrations).
	migrationCfg, err := config.LoadForMigrations()
	if err != nil {
		log.Fatal(err)
	}

	// CLI setup mode
	if *setupMode {
		if migrationCfg.Database.MigrationMode == config.DatabaseMigrationModeValidate {
			log.Print("-setup cannot run with database.migration_mode=validate; run -migrate-only or select apply explicitly")
			os.Exit(2)
		}
		if err := setup.RunCLI(); err != nil {
			log.Fatalf("Setup failed: %v", err)
		}
		return
	}

	// Check if setup is needed
	if migrationCfg.Database.MigrationMode != config.DatabaseMigrationModeValidate && setup.NeedsSetup() {
		// Check if auto-setup is enabled (for Docker deployment)
		if setup.AutoSetupEnabled() {
			log.Println("Auto setup mode enabled...")
			if err := setup.AutoSetupFromEnv(); err != nil {
				log.Fatalf("Auto setup failed: %v", err)
			}
			// Continue to main server after auto-setup
		} else {
			log.Println("First run detected, starting setup wizard...")
			runSetupServer()
			return
		}
	}

	// Normal server mode
	runMainServer()
}

func runMigrationCommand(validateOnly bool) {
	cfg, err := config.LoadForMigrations()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := repository.RunConfiguredMigrations(ctx, cfg, validateOnly); err != nil {
		if validateOnly {
			log.Fatalf("Migration validation failed: %v", err)
		}
		log.Fatalf("Database migration failed: %v", err)
	}
	if validateOnly {
		log.Println("Database migrations are current")
		return
	}
	log.Println("Database migrations applied successfully")
}

func runSetupServer() {
	r := gin.New()
	r.Use(middleware.Recovery())
	r.Use(middleware.CORS(config.CORSConfig{}))
	r.Use(middleware.SecurityHeaders(config.CSPConfig{Enabled: true, Policy: config.DefaultCSPPolicy}, nil))

	// Register setup routes
	setup.RegisterRoutes(r)

	// Serve embedded frontend if available
	if web.HasEmbeddedFrontend() {
		r.Use(web.ServeEmbeddedFrontend())
	}

	// Get server address from config.yaml or environment variables (SERVER_HOST, SERVER_PORT)
	// This allows users to run setup on a different address if needed
	addr := config.GetServerAddress()
	log.Printf("Setup wizard available at http://%s", addr)
	log.Println("Complete the setup wizard to configure Sub2API")

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)

	server := &http.Server{
		Addr:              addr,
		Handler:           server.SetupHandler(r),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
		Protocols:         protocols,
	}

	termination, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := serveUntilStop(termination, server.ListenAndServe, sysutil.RestartRequests()); err != nil {
		log.Fatalf("Failed to start setup server: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("Setup server shutdown: %v", err)
	}
}

// The setup wizard and admin updater ask the supervisor to restart us.
// Use the same shutdown path as SIGTERM so defers and billing cleanup run.
func serveUntilStop(termination context.Context, serve func() error, restart <-chan struct{}) error {
	stopped := make(chan error, 1)
	go func() { stopped <- serve() }()
	select {
	case <-termination.Done():
	case <-restart:
	case err := <-stopped:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	return nil
}

func runMainServer() {
	bepusdt.SetDataDir(setup.GetDataDir())
	defer bepusdt.Stop()
	cfg, err := config.LoadForBootstrap()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}
	if err := logger.Init(logger.OptionsFromRuntimeConfig(cfg.Log, cfg.Runtime)); err != nil {
		log.Fatalf("Failed to initialize logger: %v", err)
	}
	if cfg.RunMode == config.RunModeSimple {
		log.Println("⚠️  WARNING: Running in SIMPLE mode - billing and quota checks are DISABLED")
	}

	buildInfo := handler.BuildInfo{
		Version:   Version,
		BuildType: BuildType,
	}

	app, err := initializeApplication(buildInfo)
	if err != nil {
		log.Fatalf("Failed to initialize application: %v", err)
	}
	// A second signal during shutdown should not interrupt billing cleanup.
	termination, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	defer app.Cleanup()
	if err := bepusdt.Resume(); err != nil {
		log.Printf("Built-in BEpusdt unavailable: %v", err)
	}
	if app.PluginManager != nil {
		if err := app.PluginManager.Start(context.Background()); err != nil {
			log.Printf("Plugin manager started in degraded state: %v", err)
		}
	}
	if app.PromptAudit != nil {
		if err := app.PromptAudit.Start(context.Background()); err != nil {
			// Startup continues so unrelated APIs stay up. Fail-closed (unavailable)
			// applies only when a persisted blocking policy was observed; without
			// blocking intent, Prompt Audit stays ModeOff so the gateway remains
			// usable and administrators can still disable the feature (#4560).
			log.Printf("Prompt Audit started in degraded state: %v", err)
		}
	}

	trafficCtx, stopTrafficControl := context.WithCancel(context.Background())
	defer stopTrafficControl()
	app.Lifecycle.WatchTrafficControl(trafficCtx, setup.GetDataDir())

	log.Printf("Server started on %s", app.Server.Addr)
	if err := serveUntilStop(termination, app.Server.ListenAndServe, sysutil.RestartRequests()); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}

	log.Println("Shutting down server...")

	app.Lifecycle.BeginDrain()
	if delay := time.Duration(cfg.Server.ShutdownDrainDelay) * time.Second; delay > 0 {
		time.Sleep(delay)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout())
	defer cancel()

	if err := app.Server.Shutdown(ctx); err != nil {
		log.Printf("Server forced to shutdown: %v", err)
	}

	if err := app.Lifecycle.Wait(ctx); err != nil {
		log.Printf("Active request drain deadline reached: %v", err)
	}
	if err := app.Server.Close(); err != nil {
		log.Printf("Closing server connections: %v", err)
	}
	log.Println("Server exited")
	mihomo.CloseAll()
}
