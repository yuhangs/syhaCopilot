// Package main is the entry point for the syha Wails v2 desktop application.
// This file is placed at the project root so that Wails CLI can find Go source
// files. The actual application logic is in the internal packages.
//
// Architecture: langchaingo as the AI engine framework + Wails v2 JS Bridge for
// frontend-backend communication. No HTTP ports, no B/S or C/S architecture.
package main

import (
	"context"
	"embed"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"github.com/syha/syha-app/internal/api"
	"github.com/syha/syha-app/internal/config"
	"github.com/syha/syha-app/internal/db"
	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/util"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// 🔍 浏览器启动延迟埋点：记录进程启动时间
	appStartTime := time.Now()

	// ----------------------------------------------------------
	// Stage 0: Resolve application root directory for cross-platform
	// consistency. On macOS, if running inside a .app bundle, this
	// resolves to the .app's parent so that logs/, syha-data/, and
	// plugins/ live alongside the .app rather than inside it.
	// ----------------------------------------------------------
	appDir := util.AppRootDir()

	logDir := filepath.Join(appDir, "logs")
	if err := os.MkdirAll(logDir, 0755); err != nil {
		log.Printf("[SYHA-WARN] Cannot create log directory: %v", err)
	}

	// Structured JSON logger — the single source of truth for all app logging.
	syhaLogger := logging.InitLogger(logDir)
	syhaLogger.Info("syha starting", "app_dir", appDir, "log_dir", logDir)

	// ----------------------------------------------------------
	// Stage 1: Determine data & config directories
	// syha-data lives in the same directory as the executable,
	// following LangChain's convention of local workspace data.
	// ----------------------------------------------------------
	dataRoot := filepath.Join(appDir, "syha-data")
	dataDir := filepath.Join(dataRoot, "data")
	configDir := filepath.Join(dataRoot, "config")
	skillsDir := filepath.Join(dataRoot, "skills")
	agentsDir := filepath.Join(dataRoot, "agents")
	// Temporary/intermediate files (code execution, LLM scratch, etc.) live under tmp/
	tmpDir := filepath.Join(dataRoot, "tmp")
	execDir := filepath.Join(tmpDir, "exec")

	syhaLogger.Info("data directories configured",
		"data_root", dataRoot,
		"app_dir", appDir,
	)

	// Ensure directories exist
	for _, dir := range []string{dataDir, configDir, skillsDir, agentsDir, tmpDir, execDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			syhaLogger.Warn("cannot create directory", "path", dir, "error", err)
		}
	}

	// Configure Playwright to use bundled runtime dependencies from plugins/ directory.
	// This avoids downloading ~290MB (driver + Chromium) on first run, making the app
	// truly portable / "plug and play".
	pluginsDir := filepath.Join(appDir, "plugins")
	if info, err := os.Stat(pluginsDir); err == nil && info.IsDir() {
		// Use bundled Chromium browser binaries
		os.Setenv("PLAYWRIGHT_BROWSERS_PATH", pluginsDir)
		// Use bundled Playwright driver (Node.js + JS CLI) under plugins/driver/
		driverDir := filepath.Join(pluginsDir, "driver")
		os.Setenv("PLAYWRIGHT_DRIVER_PATH", driverDir)
		syhaLogger.Info("playwright runtime configured",
			"browsers_path", pluginsDir,
			"driver_path", driverDir,
		)
	} else {
		syhaLogger.Info("playwright plugins not found, will use default cache",
			"checked_path", pluginsDir,
		)
	}

	// ----------------------------------------------------------
	// Stage 2: Load configuration
	// ----------------------------------------------------------
	cfgPath := filepath.Join(configDir, "settings.json")
	syhaLogger.Info("loading configuration", "path", cfgPath)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		syhaLogger.Warn("failed to load config, using defaults", "error", err)
		cfg = config.DefaultConfig()
		// Save default config so user can edit it
		if err := cfg.Save(cfgPath); err != nil {
			syhaLogger.Warn("failed to save default config", "error", err)
		}
	}
	syhaLogger.Info("configuration loaded",
		"active_model_id", cfg.ActiveModelID,
		"models_count", len(cfg.Models),
		"provider", cfg.GetActiveModel().Provider,
		"model", cfg.GetActiveModel().Model,
	)

	// ----------------------------------------------------------
	// Stage 3: Initialize database
	// ----------------------------------------------------------
	syhaLogger.Info("initializing database")
	database, err := db.New(dataDir)
	if err != nil {
		syhaLogger.Error("database initialization failed", "error", err)
		os.Exit(1)
	}
	syhaLogger.Info("database initialized")

	// ----------------------------------------------------------
	// Stage 4: Create API handler (wires all subsystems)
	// ----------------------------------------------------------
	syhaLogger.Info("creating API handler")
	handler := api.NewHandler(database, cfg, dataRoot, logDir)
	syhaLogger.Info("API handler created")

	// ----------------------------------------------------------
	// Stage 5: Run Wails application
	// ----------------------------------------------------------
	stage4CompleteTime := time.Now()
	syhaLogger.Info("starting Wails runtime",
		"elapsed_since_process_start_ms", stage4CompleteTime.Sub(appStartTime).Milliseconds(),
	)
	err = wails.Run(&options.App{
		Title:        "私有化Agent",
		Width:        1200,
		Height:       800,
		MinWidth:     800,
		MinHeight:    600,
		Frameless:    false,
		DisableResize: false,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup: handler.Startup,
		OnShutdown: func(ctx context.Context) {
			syhaLogger.Info("application shutting down")
			handler.Shutdown()
		},
		Bind: []interface{}{
			handler,
		},
	})
	if err != nil {
		syhaLogger.Error("Wails application error", "error", err)
		os.Exit(1)
	}
	syhaLogger.Info("application exited normally")
}
