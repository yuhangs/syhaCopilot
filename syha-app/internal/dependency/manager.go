// Package dependency provides persistent tracking and auto-installation of
// system-level dependencies (Python packages, Node packages, system tools).
// It ensures each component is installed only once and tracks installation state
// in the SQLite database.
package dependency

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/syha/syha-app/internal/logging"
)

// Manager tracks and installs dependencies with persistence.
type Manager struct {
	mu              sync.RWMutex
	installed       map[string]bool // in-memory cache: pkgName -> installed
	packageWhitelist []string
	// checkFunc checks whether a package is already installed
	checkFunc func(pkgType, pkgName string) (bool, error)
	// installFunc installs a package
	installFunc func(pkgType, pkgName string) (string, error)
	// loadFunc loads installed packages from persistent storage
	loadFunc func() ([]string, error)
	// saveFunc saves an installed package to persistent storage
	saveFunc func(pkgType, pkgName string) error
	// env provides the base environment for subprocesses (PATH, proxy, mirrors)
	env []string
	// pipMirror is the pip index URL mirror (e.g. https://mirrors.tencent.com/pypi/simple/)
	pipMirror string
	// npmRegistry is the npm registry mirror (e.g. https://mirrors.tencent.com/npm/)
	npmRegistry string
}

// NewManager creates a dependency manager.
// env optionally provides proxy/mirror environment variables for pip/npm subprocesses.
func NewManager(
	whitelist []string,
	loadFn func() ([]string, error),
	saveFn func(pkgType, pkgName string) error,
	env []string,
) *Manager {
	m := &Manager{
		installed:        make(map[string]bool),
		packageWhitelist: whitelist,
		loadFunc:         loadFn,
		saveFunc:         saveFn,
		env:              env,
	}
	// Extract mirror URLs from env for pip -i / npm --registry flags
	for _, e := range env {
		if strings.HasPrefix(e, "PIP_INDEX_URL=") {
			m.pipMirror = strings.TrimPrefix(e, "PIP_INDEX_URL=")
		}
		if strings.HasPrefix(e, "npm_config_registry=") {
			m.npmRegistry = strings.TrimPrefix(e, "npm_config_registry=")
		}
	}
	m.checkFunc = m.buildCheckFunc()
	m.installFunc = m.buildInstallFunc()
	return m
}

// Init loads already-installed packages from persistent storage.
func (m *Manager) Init() error {
	if m.loadFunc == nil {
		return nil
	}
	pkgs, err := m.loadFunc()
	if err != nil {
		return fmt.Errorf("load installed packages: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range pkgs {
		m.installed[p] = true
	}
	logging.L().Info("dep_manager_init", "cached_packages", len(pkgs))
	return nil
}

// IsInstalled checks if a package is already installed (memory cache + DB).
func (m *Manager) IsInstalled(pkgType, pkgName string) bool {
	key := pkgType + ":" + strings.ToLower(strings.TrimSpace(pkgName))

	m.mu.RLock()
	if installed, ok := m.installed[key]; ok && installed {
		m.mu.RUnlock()
		return true
	}
	m.mu.RUnlock()

	// Double-check on disk
	if m.checkFunc != nil {
		ok, err := m.checkFunc(pkgType, pkgName)
		if err == nil && ok {
			m.mu.Lock()
			m.installed[key] = true
			m.mu.Unlock()
			return true
		}
	}

	return false
}

// Ensure checks and installs a package if needed. Returns (wasAlreadyInstalled, output, error).
func (m *Manager) Ensure(pkgType, pkgName string) (bool, string, error) {
	pkgName = strings.TrimSpace(pkgName)
	if pkgName == "" {
		return false, "", fmt.Errorf("empty package name")
	}

	// Security: check whitelist
	if !m.isWhitelisted(pkgName) {
		return false, "", fmt.Errorf("package '%s' is not in the whitelist; please ask the user to add it", pkgName)
	}

	if m.IsInstalled(pkgType, pkgName) {
		logging.L().Info("dep_already_installed", "type", pkgType, "package", pkgName)
		return true, fmt.Sprintf("Package '%s' is already installed.", pkgName), nil
	}

	logging.L().Info("dep_installing", "type", pkgType, "package", pkgName)

	if m.installFunc == nil {
		return false, "", fmt.Errorf("no install function configured")
	}

	output, err := m.installFunc(pkgType, pkgName)
	if err != nil {
		logging.L().Error("dep_install_failed", "type", pkgType, "package", pkgName, "error", err)
		return false, output, fmt.Errorf("install %s: %w", pkgName, err)
	}

	// Persist
	if m.saveFunc != nil {
		if err := m.saveFunc(pkgType, pkgName); err != nil {
			logging.L().Warn("dep_save_failed", "type", pkgType, "package", pkgName, "error", err)
		}
	}

	key := pkgType + ":" + strings.ToLower(pkgName)
	m.mu.Lock()
	m.installed[key] = true
	m.mu.Unlock()

	logging.L().Info("dep_installed", "type", pkgType, "package", pkgName)
	return false, fmt.Sprintf("Successfully installed '%s'.\n%s", pkgName, output), nil
}

// isWhitelisted checks if a package name is allowed.
func (m *Manager) isWhitelisted(pkgName string) bool {
	if len(m.packageWhitelist) == 0 {
		return true // no whitelist = allow all
	}
	lower := strings.ToLower(strings.TrimSpace(pkgName))
	for _, w := range m.packageWhitelist {
		if strings.ToLower(w) == lower {
			return true
		}
	}
	return false
}

// ---- Default check/install implementations ----

// baseEnv returns the minimal env required to find python/node on the system.
// Falls back to os.Environ() if no env was configured, so that pip/npm can
// find the tools in a wider PATH context.
func (m *Manager) baseEnv() []string {
	if len(m.env) > 0 {
		return m.env
	}
	// Fallback: inherit the full process environment so pip/npm are reachable.
	// This is safe because dep_install only runs whitelisted packages.
	return os.Environ()
}

// runCmd runs a command with the manager's environment and timeout, returning
// combined stdout+stderr and any error.
func (m *Manager) runCmd(timeoutSec int, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = m.baseEnv()

	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), err
	}
	return string(output), nil
}

// buildCheckFunc returns a check function that uses the manager's environment.
func (m *Manager) buildCheckFunc() func(pkgType, pkgName string) (bool, error) {
	return func(pkgType, pkgName string) (bool, error) {
		pkgName = strings.TrimSpace(pkgName)
		switch pkgType {
		case "python", "pip":
			output, err := m.runCmd(30, "python", "-c",
				fmt.Sprintf("import importlib; importlib.import_module('%s'); print('OK')", pkgName))
			if err != nil {
				return false, nil
			}
			return strings.Contains(output, "OK"), nil
		case "node", "npm":
			output, err := m.runCmd(10, "node", "-e",
				fmt.Sprintf("try{require('%s');console.log('OK')}catch(e){console.log('NOT_FOUND')}", pkgName))
			if err != nil {
				return false, nil
			}
			return strings.Contains(output, "OK"), nil
		default:
			return false, nil
		}
	}
}

// buildInstallFunc returns an install function that uses the manager's env
// and mirror configuration.
func (m *Manager) buildInstallFunc() func(pkgType, pkgName string) (string, error) {
	return func(pkgType, pkgName string) (string, error) {
		pkgName = strings.TrimSpace(pkgName)

		switch pkgType {
		case "python", "pip":
			args := []string{"-m", "pip", "install", "--quiet"}
			// Prefer configured mirror over default PyPI for faster downloads
			if m.pipMirror != "" {
				args = append(args, "-i", m.pipMirror)
				args = append(args, "--trusted-host", extractHost(m.pipMirror))
			}
			args = append(args, pkgName)
			return m.runCmd(120, "python", args...)

		case "node", "npm":
			args := []string{"install", "-g"}
			// npm respects npm_config_registry env var, which is already in baseEnv()
			// Also pass --registry as a CLI flag for extra safety
			if m.npmRegistry != "" {
				args = append(args, "--registry", m.npmRegistry)
			}
			args = append(args, pkgName)
			return m.runCmd(120, "npm", args...)

		default:
			return "", fmt.Errorf("unsupported package type: %s", pkgType)
		}
	}
}

// extractHost extracts the hostname from a URL for use with --trusted-host.
func extractHost(rawURL string) string {
	// Strip scheme
	s := rawURL
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	// Strip path
	if idx := strings.Index(s, "/"); idx >= 0 {
		s = s[:idx]
	}
	// Strip port
	if idx := strings.Index(s, ":"); idx >= 0 {
		s = s[:idx]
	}
	return s
}
