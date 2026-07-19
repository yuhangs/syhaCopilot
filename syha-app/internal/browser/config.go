package browser

import (
	"time"
)

// Config holds browser automation configuration.
type Config struct {
	Enabled        bool `json:"enabled"`         // master switch
	Headless       bool `json:"headless"`        // run Chromium in headless mode
	TimeoutSeconds int  `json:"timeout_seconds"` // per-operation timeout

	// Browser window dimensions
	Width  int `json:"width"`
	Height int `json:"height"`

	// Login
	LoginTimeoutSeconds int `json:"login_timeout_seconds"` // max wait for user login

	// Stealth / anti-detection
	StealthMode bool `json:"stealth_mode"` // inject stealth scripts

	// Proxy — for accessing internal networks behind a corporate proxy
	ProxyURL      string `json:"proxy_url"`
	ProxyUsername string `json:"proxy_username"`
	ProxyPassword string `json:"proxy_password"`
	NoProxy       string `json:"no_proxy"`
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{
		Enabled:             true,
		Headless:            false,
		TimeoutSeconds:      30,
		Width:               1280,
		Height:              900,
		LoginTimeoutSeconds: 300, // 5 minutes
		StealthMode:         true,
	}
}

// TimeoutDuration returns the configured timeout as time.Duration.
func (c Config) TimeoutDuration() time.Duration {
	if c.TimeoutSeconds <= 0 {
		return 30 * time.Second
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}

// LoginTimeout returns the login timeout as time.Duration.
func (c Config) LoginTimeout() time.Duration {
	if c.LoginTimeoutSeconds <= 0 {
		return 300 * time.Second
	}
	return time.Duration(c.LoginTimeoutSeconds) * time.Second
}

// Status represents the current browser state for frontend polling.
type Status struct {
	Running   bool   `json:"running"`
	PageTitle string `json:"page_title"`
	PageURL   string `json:"page_url"`
	LoginURL  string `json:"login_url,omitempty"`
}
