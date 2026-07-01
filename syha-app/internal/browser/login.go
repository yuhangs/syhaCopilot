package browser

import (
	"strings"
	"time"

	"github.com/playwright-community/playwright-go"
	"github.com/syha/syha-app/internal/logging"
)

// LoginState represents the current login detection state.
type LoginState string

const (
	LoginStateNone     LoginState = "none"
	LoginStateDetected LoginState = "detected"
	LoginStateWaiting  LoginState = "waiting_user"
	LoginStateComplete LoginState = "complete"
	LoginStateTimeout  LoginState = "timeout"
)

// detectLogin checks if the current page is a login page.
// It uses heuristics: URL patterns, password inputs, login button text.
func (m *BrowserManager) detectLogin(page playwright.Page, url string) {
	m.loginMu.Lock()
	// Reset previous state
	m.loginRequired = false
	m.loginURL = ""
	m.loginMu.Unlock()

	isLogin, confidence := isLoginPage(page, url)
	if !isLogin {
		return
	}

	logging.L().Info("browser_login_detected",
		"url", url,
		"confidence", confidence,
	)

	m.loginMu.Lock()
	m.loginRequired = true
	m.loginURL = url
	m.loginConfirm = make(chan bool, 1)
	m.loginMu.Unlock()

	// Notify the frontend via callback
	if m.OnLoginRequired != nil {
		m.OnLoginRequired(url)
	}
}

// isLoginPage checks if a page appears to be a login/sign-in page.
func isLoginPage(page playwright.Page, url string) (bool, string) {
	urlLower := strings.ToLower(url)
	reasons := []string{}

	// URL-based detection
	loginURLPatterns := []string{
		"/login", "/signin", "/sign_in", "/auth", "/account/login",
		"/sso", "/oauth", "/passport", "/user/login", "/member/login",
		"/accounts/signin", "/sign_in", "/logon",
	}
	for _, p := range loginURLPatterns {
		if strings.Contains(urlLower, p) {
			reasons = append(reasons, "login_url_pattern:"+p)
			break
		}
	}

	// Check for password input
	result, err := page.Evaluate(`() => {
		const passInputs = document.querySelectorAll('input[type="password"]');
		if (passInputs.length > 0) return true;
		// Also check for "password" named inputs
		const namedPass = document.querySelectorAll('input[name*="password"], input[name*="passwd"]');
		return namedPass.length > 0;
	}`)
	if err == nil {
		if hasPassword, ok := result.(bool); ok && hasPassword {
			reasons = append(reasons, "password_input_found")
		}
	}

	// Check for login buttons
	btnResult, err := page.Evaluate(`() => {
		const buttons = document.querySelectorAll('button, input[type="submit"], a');
		for (const btn of buttons) {
			const text = (btn.textContent || '').toLowerCase();
			if (/^(login|sign.?in|log.?in|登录|登入|立即登录|账号登录|快捷登录)$/i.test(text.trim())) {
				return true;
			}
		}
		return false;
	}`)
	if err == nil {
		if hasLoginBtn, ok := btnResult.(bool); ok && hasLoginBtn {
			reasons = append(reasons, "login_button_found")
		}
	}

	// Check for common login page title
	title, _ := page.Title()
	titleLower := strings.ToLower(title)
	loginTitles := []string{"登录", "login", "sign in", "signin", "log in"}
	for _, t := range loginTitles {
		if strings.Contains(titleLower, t) {
			reasons = append(reasons, "login_title:"+t)
			break
		}
	}

	if len(reasons) >= 2 {
		return true, strings.Join(reasons, ", ")
	}
	return false, ""
}

// IsLoginRequired returns whether a login page is currently detected.
func (m *BrowserManager) IsLoginRequired() bool {
	m.loginMu.Lock()
	defer m.loginMu.Unlock()
	return m.loginRequired
}

// GetLoginURL returns the URL of the detected login page.
func (m *BrowserManager) GetLoginURL() string {
	m.loginMu.Lock()
	defer m.loginMu.Unlock()
	return m.loginURL
}

// WaitForLogin blocks until the user confirms login complete or timeout.
// Returns nil if login confirmed, error if timeout or cancelled.
func (m *BrowserManager) WaitForLogin() error {
	m.loginMu.Lock()
	ch := m.loginConfirm
	timeout := m.cfg.LoginTimeout()
	m.loginMu.Unlock()

	if ch == nil {
		return nil // no login required
	}

	logging.L().Info("browser_login_waiting", "timeout_seconds", timeout.Seconds())

	select {
	case confirmed := <-ch:
		if confirmed {
			logging.L().Info("browser_login_confirmed_by_user")
			m.loginMu.Lock()
			m.loginRequired = false
			m.loginURL = ""
			m.loginMu.Unlock()
			return nil
		}
		return &LoginError{Message: "user cancelled login"}
	case <-time.After(timeout):
		logging.L().Warn("browser_login_timeout")
		m.loginMu.Lock()
		m.loginRequired = false
		m.loginURL = ""
		m.loginMu.Unlock()
		return &LoginError{Message: "login timed out"}
	}
}

// ConfirmLogin is called by the frontend when the user clicks "login complete".
func (m *BrowserManager) ConfirmLogin() {
	m.loginMu.Lock()
	defer m.loginMu.Unlock()

	// Always clear login state so the frontend sees immediate feedback.
	// This covers both cases:
	// 1) A tool call is blocked in WaitForLogin() — ch receives true and
	//    WaitForLogin clears loginRequired/loginURL there.
	// 2) No one is waiting (e.g., login detected by auto-detect on page
	//    navigation) — we must clear the state here so GetBrowserStatus
	//    stops reporting login_url.
	m.loginRequired = false
	m.loginURL = ""

	hadWaiter := m.loginConfirm != nil
	if m.loginConfirm != nil {
		select {
		case m.loginConfirm <- true:
		default:
		}
		m.loginConfirm = nil
	}

	logging.L().Info("browser_login_confirmed", "had_waiter", hadWaiter)
}

// CancelLogin is called when the user cancels the login process.
func (m *BrowserManager) CancelLogin() {
	m.loginMu.Lock()
	defer m.loginMu.Unlock()

	// Clear login state so frontend stops showing the login prompt.
	m.loginRequired = false
	m.loginURL = ""

	if m.loginConfirm != nil {
		select {
		case m.loginConfirm <- false:
		default:
		}
		m.loginConfirm = nil
	}
}

// ResetLoginState clears any pending login state without sending signals.
// Used during workspace reset to clean up login detection state.
func (m *BrowserManager) ResetLoginState() {
	m.loginMu.Lock()
	defer m.loginMu.Unlock()
	m.loginRequired = false
	m.loginURL = ""
	m.loginConfirm = nil
	logging.L().Info("browser_login_state_reset")
}

// LoginError is returned when the login process fails.
type LoginError struct {
	Message string
}

func (e *LoginError) Error() string {
	return "browser login: " + e.Message
}
