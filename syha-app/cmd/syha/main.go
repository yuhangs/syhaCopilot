// Package main provides an entry point for "go build" (without Wails CLI).
// This is used for production builds with Wails v2 build tags.
//
// Build command:
//
//	go build -tags "desktop,production" -ldflags "-s -w -H windowsgui" -o build/syha.exe ./cmd/syha
//
// Or use "wails build" which automatically handles build tags.
package main

import (
	"context"
	"embed"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"github.com/syha/syha-app/internal/api"
	"github.com/syha/syha-app/internal/config"
	"github.com/syha/syha-app/internal/db"
	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/util"
)

//go:embed frontend/dist
var assets embed.FS

func main() {
	// Determine application root directory — on macOS, if running inside a
	// .app bundle, this resolves to the .app's parent so that runtime dirs
	// (logs/, syha-data/, plugins/) live alongside the .app.
	appDir := util.AppRootDir()

	logDir := filepath.Join(appDir, "logs")
	os.MkdirAll(logDir, 0755)

	// Initialize structured logger — the single source of truth for all app logging.
	syhaLogger := logging.InitLogger(logDir)

	// Ensure data directories — syha-data lives beside the executable
	dataRoot := filepath.Join(appDir, "syha-data")
	dataDir := filepath.Join(dataRoot, "data")
	configDir := filepath.Join(dataRoot, "config")
	skillsDir := filepath.Join(dataRoot, "skills")
	agentsDir := filepath.Join(dataRoot, "agents")
	tmpDir := filepath.Join(dataRoot, "tmp")
	execDir := filepath.Join(tmpDir, "exec")
	for _, dir := range []string{dataDir, configDir, skillsDir, agentsDir, tmpDir, execDir} {
		os.MkdirAll(dir, 0755)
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

	// Load or create config
	cfgPath := filepath.Join(configDir, "settings.json")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		cfg = config.DefaultConfig()
		cfg.Save(cfgPath)
	}

	// Initialize database
	database, err := db.New(dataDir)
	if err != nil {
		log.Fatalf("Database init failed: %v", err)
	}

	// Create handler
	handler := api.NewHandler(database, cfg, dataRoot, logDir)

	syhaLogger.Info("starting syha (cmd/syha entry)")

	// Run Wails
	err = wails.Run(&options.App{
		Title:     "syha",
		Width:     1200,
		Height:    800,
		MinWidth:  800,
		MinHeight: 600,
		Frameless: true,
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
		},
		Mac: &mac.Options{
			TitleBar:             mac.TitleBarHiddenInset(),
			WebviewIsTransparent: false,
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup: handler.Startup,
		OnShutdown: func(ctx context.Context) {
			handler.Shutdown()
		},
		Bind: []interface{}{
			handler,
		},
	})
	if err != nil {
		log.Fatalf("Wails error: %v", err)
	}
}
