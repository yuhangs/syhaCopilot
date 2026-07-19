// Package proxy manages HTTP proxy configuration for HTTP clients and subprocesses.
// It provides proxy-aware http.Client instances and environment variable injection
// for subprocesses (code_exec, shell_exec, dep_install) that need to reach external networks.
//
// Security note: MCP client must NOT use proxy — it only connects to internal services.
package proxy

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syha/syha-app/internal/logging"
)

// utf8Transport wraps an http.Transport and fixes double-encoded UTF-8
// in response bodies. Some proxy servers corrupt the encoding by taking
// valid UTF-8 bytes and re-encoding them as Latin-1 → UTF-8, producing
// mojibake like 素材分析师 → ç´ æåæå¸
type utf8Transport struct {
	base http.RoundTripper
}

func (t *utf8Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Scheme 3: Set request headers to signal UTF-8 pass-through to the proxy.
	req.Header.Set("Accept-Charset", "utf-8")
	req.Header.Set("Accept", "application/json; charset=utf-8, text/event-stream; charset=utf-8, text/plain; charset=utf-8, */*; charset=utf-8")
	req.Header.Set("Cache-Control", "no-transform")

	resp, err := t.base.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil {
		return resp, err
	}

	// Read entire body into memory
	bodyBytes, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil || len(bodyBytes) == 0 {
		resp.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		return resp, err
	}

	// === DIAGNOSTIC: Log incoming response from proxy ===
	c2c3Count := countC2C3(bodyBytes)
	c2c3Density := float64(0)
	if len(bodyBytes) > 0 {
		c2c3Density = float64(c2c3Count*2) / float64(len(bodyBytes))
	}
	logging.L().Debug("proxy_response_received",
		"host", req.URL.Host,
		"path", req.URL.Path,
		"body_bytes", len(bodyBytes),
		"content_type", resp.Header.Get("Content-Type"),
		"content_encoding", resp.Header.Get("Content-Encoding"),
		"c2c3_prefix_count", c2c3Count,
		"c2c3_byte_density", fmt.Sprintf("%.4f", c2c3Density),
		"body_hex_preview", hexDump(bodyBytes, 200),
	)

	// Try to repair double-encoded UTF-8 at the byte level
	fixed := repairResponseBody(bodyBytes)
	if !bytes.Equal(fixed, bodyBytes) {
		logging.L().Info("proxy_mojibake_repaired",
			"host", req.URL.Host,
			"path", req.URL.Path,
			"original_bytes", len(bodyBytes),
			"repaired_bytes", len(fixed),
			"before_hex_preview", hexDump(bodyBytes, 120),
			"after_hex_preview", hexDump(fixed, 120),
			"before_text_preview", truncateBytesAsString(bodyBytes, 120),
			"after_text_preview", truncateBytesAsString(fixed, 120),
		)
		resp.Body = io.NopCloser(bytes.NewReader(fixed))
		resp.ContentLength = int64(len(fixed))
	} else {
		resp.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	}
	return resp, err
}

// countC2C3 counts the number of C2/C3 prefix bytes in the data.
func countC2C3(data []byte) int {
	c := 0
	for i := 0; i < len(data)-1; i++ {
		if data[i] == 0xC2 || data[i] == 0xC3 {
			c++
		}
	}
	return c
}

// hexDump returns a hex representation of up to maxLen bytes of data.
func hexDump(data []byte, maxLen int) string {
	if len(data) == 0 {
		return "(empty)"
	}
	if len(data) > maxLen {
		return hex.EncodeToString(data[:maxLen]) + "..."
	}
	return hex.EncodeToString(data)
}

// truncateBytesAsString truncates raw bytes and returns them as a string preview.
func truncateBytesAsString(data []byte, maxLen int) string {
	if len(data) == 0 {
		return "(empty)"
	}
	s := string(data)
	if len(s) > maxLen {
		return s[:maxLen] + "..."
	}
	return s
}

// repairResponseBody detects and repairs double-encoded UTF-8 at the byte level.
//
// Double-encoding happens when a proxy server takes already-valid UTF-8 bytes,
// re-interprets each byte as a Latin-1 character, then re-encodes the result
// as UTF-8. For example:
//
//	"素材分析师" UTF-8 bytes: E7 B4 A0 E6 9D 90 E5 88 86 ...
//	Each byte → Latin-1 char → re-encode as UTF-8:
//	  E7 → U+00E7 (ç) → C3 A7
//	  B4 → U+00B4 (´)  → C2 B4
//	  A0 → U+00A0 (NBSP) → C2 A0
//	  etc.
//
// LLM JSON responses are mostly ASCII structure with small Chinese payloads.
// Even 5-10% C2/C3 density in the total byte stream strongly indicates
// double-encoding has occurred.
func repairResponseBody(data []byte) []byte {
	if len(data) < 6 {
		return data
	}

	// Count C2/C3 prefix density to detect double-encoding
	c2c3Count := countC2C3(data)
	density := float64(0)
	if len(data) > 0 {
		density = float64(c2c3Count*2) / float64(len(data))
	}

	// Try repair if C2/C3 density indicates double-encoding (>3%).
	if c2c3Count > 0 && density > 0.03 {
		logging.L().Debug("proxy_repair_attempt",
			"total_bytes", len(data),
			"c2c3_count", c2c3Count,
			"c2c3_density", fmt.Sprintf("%.4f", density),
		)
		decoded := reverseDoubleEncode(data)
		if !bytes.Equal(decoded, data) {
			logging.L().Info("proxy_repair_applied",
				"original_bytes", len(data),
				"decoded_bytes", len(decoded),
				"c2c3_density", fmt.Sprintf("%.4f", density),
				"original_hex_head", hexDump(data, 80),
				"decoded_hex_head", hexDump(decoded, 80),
			)
			return decoded
		}
	}
	return data
}

// reverseDoubleEncode reverses C2/C3 2-byte UTF-8 sequences back to single bytes,
// effectively undoing Latin-1 → UTF-8 re-encoding.
//
// Unlike the previous implementation, this version does NOT return nil when it
// encounters non-C2/C3 high bytes. Instead it passes them through unchanged and
// cleans up any residual invalid UTF-8 sequences with strings.ToValidUTF8.
// This handles the common case where a proxy double-encodes MOST of the response
// but leaves some bytes (JSON structure, ASCII, or pre-existing valid UTF-8)
// untouched — recovering the bulk of the text instead of failing entirely.
func reverseDoubleEncode(data []byte) []byte {
	decoded := make([]byte, 0, len(data))
	i := 0
	for i < len(data) {
		b := data[i]
		if b < 0x80 {
			// ASCII byte: pass through unchanged
			decoded = append(decoded, b)
			i++
		} else if (b == 0xC2 || b == 0xC3) && i+1 < len(data) {
			// 2-byte UTF-8 sequence C2/C3 xx — reverse double-encoding.
			// Original byte = ((b & 0x1F) << 6) | (data[i+1] & 0x3F)
			orig := ((b & 0x1F) << 6) | (data[i+1] & 0x3F)
			decoded = append(decoded, orig)
			i += 2
		} else {
			// Not a double-encoded pair (valid multi-byte UTF-8 start,
			// standalone continuation byte, or other): pass through as-is.
			decoded = append(decoded, b)
			i++
		}
	}

	// After reversal, some 3/4-byte CJK UTF-8 sequences may be broken at
	// boundaries (e.g. when a reversed E5 byte is followed by a reversed byte
	// that doesn't start with 0x10). Replace any residual invalid sequences
	// with U+FFFD replacement character so the result is always valid UTF-8.
	return []byte(strings.ToValidUTF8(string(decoded), string(utf8.RuneError)))
}

// Manager holds runtime proxy configuration and provides proxy-aware resources.
type Manager struct {
	cfg Config
}

// Config mirrors config.ProxyConfig at the proxy layer to avoid import cycles.
type Config struct {
	Enabled        bool
	URL            string
	Username       string
	Password       string
	NoProxy        string
	PipMirrorURL   string
	NpmRegistryURL string
}

// NewManager creates a proxy manager from the given config.
func NewManager(cfg Config) *Manager {
	return &Manager{cfg: cfg}
}

// IsEnabled returns true if the proxy is configured and enabled.
func (m *Manager) IsEnabled() bool {
	return m.cfg.Enabled && m.cfg.URL != ""
}

// ProxyURL returns the proxy URL string with embedded credentials for use
// by systems that accept proxy URL strings (e.g. Playwright Chromium context).
func (m *Manager) ProxyURL() (string, error) {
	u, err := m.proxyURL()
	if err != nil || u == nil {
		return "", err
	}
	return u.String(), nil
}

// NoProxy returns the NO_PROXY bypass list.
func (m *Manager) NoProxy() string {
	return m.cfg.NoProxy
}

// Username returns the proxy authentication username.
func (m *Manager) Username() string {
	return m.cfg.Username
}

// Password returns the proxy authentication password.
func (m *Manager) Password() string {
	return m.cfg.Password
}

// TestConnection verifies proxy connectivity by making a GET request
// to http://www.baidu.com through the configured proxy.
// Returns nil if the request succeeds (HTTP 2xx/3xx, excluding 407),
// the response body contains recognizable Baidu content,
// or an error describing the failure.
func (m *Manager) TestConnection() error {
	if !m.IsEnabled() {
		return fmt.Errorf("代理未启用或未配置")
	}

	proxyURL, _ := m.proxyURL()
	proxyURLStr := "(none)"
	hasAuth := false
	if proxyURL != nil {
		proxyURLStr = fmt.Sprintf("%s://%s:%s", proxyURL.Scheme, proxyURL.Hostname(), proxyURL.Port())
		if proxyURL.User != nil {
			hasAuth = proxyURL.User.Username() != ""
			proxyURLStr = fmt.Sprintf("%s://%s:***@%s:%s", proxyURL.Scheme, proxyURL.User.Username(), proxyURL.Hostname(), proxyURL.Port())
		}
	}

	logging.L().Info("proxy_test_start",
		"proxy_url", proxyURLStr,
		"has_auth", hasAuth,
		"username", m.cfg.Username,
		"password_len", len(m.cfg.Password),
		"target", "http://www.baidu.com",
	)

	client := m.HTTPClient()
	client.Timeout = 15 * time.Second

	req, _ := http.NewRequest("GET", "http://www.baidu.com", nil)
	resp, err := client.Do(req)
	if err != nil {
		logging.L().Error("proxy_test_failed", "error", err.Error())
		return fmt.Errorf("代理连接失败: %w", err)
	}
	defer resp.Body.Close()

	logging.L().Info("proxy_test_response",
		"status", resp.StatusCode,
		"status_text", resp.Status,
		"content_type", resp.Header.Get("Content-Type"),
		"content_length", resp.Header.Get("Content-Length"),
		"server", resp.Header.Get("Server"),
		"proxy_authenticate", resp.Header.Get("Proxy-Authenticate"),
		"www_authenticate", resp.Header.Get("WWW-Authenticate"),
	)

	// 407 is "Proxy Authentication Required" — treat as auth failure
	if resp.StatusCode == 407 {
		logging.L().Error("proxy_test_auth_required", "status", resp.StatusCode)
		return fmt.Errorf("代理认证失败，用户名或密码错误 (HTTP %d)", resp.StatusCode)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		logging.L().Error("proxy_test_bad_status", "status", resp.StatusCode)
		return fmt.Errorf("代理连接异常, HTTP状态码: %d", resp.StatusCode)
	}

	// Read response body (up to 8KB) to verify we actually reached Baidu
	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if readErr != nil {
		logging.L().Error("proxy_test_read_body_failed", "error", readErr.Error())
		return fmt.Errorf("无法读取代理响应内容: %w", readErr)
	}

	logging.L().Info("proxy_test_body",
		"body_len", len(bodyBytes),
		"body_preview", truncateBytesAsString(bodyBytes, 500),
		"body_hex_head", hexDump(bodyBytes, 100),
	)

	// Verify the response actually contains Baidu content markers
	baiduFound := containsBaiduMarker(bodyBytes)
	logging.L().Info("proxy_test_baidu_check",
		"found_baidu_marker", baiduFound,
		"contains_baidu_com", strings.Contains(string(bodyBytes), "baidu.com"),
		"contains_baidu_cn", strings.Contains(string(bodyBytes), "百度"),
		"contains_favicon", strings.Contains(string(bodyBytes), "//www.baidu.com/favicon.ico"),
	)

	if !baiduFound {
		logging.L().Error("proxy_test_not_baidu",
			"status", resp.StatusCode,
			"body_len", len(bodyBytes),
			"body_preview", truncateBytesAsString(bodyBytes, 200),
		)
		return fmt.Errorf("代理连通但未返回百度页面内容，响应可能来自代理错误页")
	}

	logging.L().Info("proxy_test_success", "status", resp.StatusCode, "body_len", len(bodyBytes))
	return nil
}

// containsBaiduMarker checks whether the response body contains recognizable
// Baidu page markers (baidu.com domain, 百度 charset, or the Baidu favicon path).
func containsBaiduMarker(body []byte) bool {
	s := string(body)
	markers := []string{
		"baidu.com",
		"百度",
		"//www.baidu.com/favicon.ico",
	}
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// HTTPClient returns an *http.Client configured to use the proxy with authentication.
// Used by: LLM client (when UseProxy=true), HTTP tool.
func (m *Manager) HTTPClient() *http.Client {
	return &http.Client{
		Transport: m.HTTPTransport(),
	}
}

// HTTPTransport returns an *http.Transport configured with proxy settings,
// wrapped in a utf8Transport that enforces UTF-8 encoding on all requests.
func (m *Manager) HTTPTransport() http.RoundTripper {
	base := &http.Transport{
		Proxy: m.proxyFunc,
	}
	return &utf8Transport{base: base}
}

// proxyFunc is the http.Transport Proxy function that selects the proxy URL
// for a given request, respecting NO_PROXY exclusions.
func (m *Manager) proxyFunc(req *http.Request) (*url.URL, error) {
	if !m.IsEnabled() {
		return nil, nil
	}

	// Check NO_PROXY exclusion
	if m.shouldBypass(req.URL.Host) {
		return nil, nil
	}

	proxyURL, err := m.proxyURL()
	if err != nil {
		return nil, err
	}
	return proxyURL, nil
}

// shouldBypass checks if the given host should bypass the proxy based on NO_PROXY rules.
func (m *Manager) shouldBypass(host string) bool {
	if m.cfg.NoProxy == "" {
		return false
	}

	// Extract hostname without port
	hostname := host
	if h, _, err := net.SplitHostPort(hostname); err == nil {
		hostname = h
	}

	for _, pattern := range strings.Split(m.cfg.NoProxy, ",") {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}

		// Exact match
		if strings.EqualFold(hostname, pattern) {
			return true
		}

		// CIDR / subnet match
		if strings.Contains(pattern, "/") {
			if m.matchCIDR(hostname, pattern) {
				return true
			}
			continue
		}

		// Wildcard domain match: "*.internal.com" matches "foo.internal.com"
		if strings.HasPrefix(pattern, "*.") {
			suffix := pattern[1:] // ".internal.com"
			if strings.HasSuffix(strings.ToLower(hostname), strings.ToLower(suffix)) {
				return true
			}
		}

		// Suffix match
		if strings.HasSuffix(strings.ToLower(hostname), strings.ToLower(pattern)) {
			return true
		}
	}

	return false
}

// matchCIDR checks if a host IP falls within a CIDR notation (e.g. "10.0.0.0/8").
func (m *Manager) matchCIDR(hostname, cidr string) bool {
	ips, err := net.LookupIP(hostname)
	if err != nil {
		return false
	}
	_, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if ipnet.Contains(ip) {
			return true
		}
	}
	return false
}

// proxyURL constructs the proxy URL with embedded credentials.
func (m *Manager) proxyURL() (*url.URL, error) {
	rawURL := m.cfg.URL
	if m.cfg.Username != "" && m.cfg.Password != "" {
		// Embed BasicAuth into the URL for wider compatibility (env vars, certain clients)
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy URL: %w", err)
		}
		u.User = url.UserPassword(m.cfg.Username, m.cfg.Password)
		return u, nil
	}
	return url.Parse(rawURL)
}

// proxyURLForEnv returns the proxy URL in a format suitable for HTTP_PROXY/HTTPS_PROXY
// environment variables (http://user:pass@host:port).
func (m *Manager) proxyURLForEnv() (string, error) {
	if !m.IsEnabled() {
		return "", nil
	}
	u, err := url.Parse(m.cfg.URL)
	if err != nil {
		return "", fmt.Errorf("invalid proxy URL: %w", err)
	}
	if m.cfg.Username != "" && m.cfg.Password != "" {
		u.User = url.UserPassword(m.cfg.Username, m.cfg.Password)
	}
	return u.String(), nil
}

// SubprocessEnv returns environment variables to inject into subprocesses
// that need to access external networks (code_exec, shell_exec, dep_install).
// Returns both uppercase and lowercase variants for maximum tool compatibility.
func (m *Manager) SubprocessEnv() []string {
	envVars := m.subprocessProxyEnv()

	// Inject pip mirror URL if configured
	if m.cfg.PipMirrorURL != "" {
		envVars = append(envVars,
			"PIP_INDEX_URL="+m.cfg.PipMirrorURL,
		)
	}

	// Inject npm registry mirror if configured
	if m.cfg.NpmRegistryURL != "" {
		envVars = append(envVars,
			"npm_config_registry="+m.cfg.NpmRegistryURL,
		)
	}

	return envVars
}

// subprocessProxyEnv builds the proxy-specific portion of subprocess env vars.
func (m *Manager) subprocessProxyEnv() []string {
	if !m.IsEnabled() {
		return nil
	}

	proxyURL, err := m.proxyURLForEnv()
	if err != nil || proxyURL == "" {
		return nil
	}

	envVars := []string{
		"HTTP_PROXY=" + proxyURL,
		"HTTPS_PROXY=" + proxyURL,
		"http_proxy=" + proxyURL,
		"https_proxy=" + proxyURL,
	}

	if m.cfg.NoProxy != "" {
		envVars = append(envVars,
			"NO_PROXY="+m.cfg.NoProxy,
			"no_proxy="+m.cfg.NoProxy,
		)
	}

	// Also pass the encoded credentials as a separate env for tools that
	// need Proxy-Authorization header (Basic auth)
	if m.cfg.Username != "" && m.cfg.Password != "" {
		auth := base64.StdEncoding.EncodeToString(
			[]byte(m.cfg.Username + ":" + m.cfg.Password),
		)
		envVars = append(envVars, "SYHA_PROXY_AUTH=Basic "+auth)
	}

	return envVars
}

// PipMirrorURL returns the configured pip mirror URL, or empty string.
func (m *Manager) PipMirrorURL() string {
	return m.cfg.PipMirrorURL
}

// NpmRegistryURL returns the configured npm registry URL, or empty string.
func (m *Manager) NpmRegistryURL() string {
	return m.cfg.NpmRegistryURL
}

// DepEnv returns a clean set of environment variables for the dependency
// manager's install/check subprocesses: system PATH + proxy env + mirror env.
// This is separate from SubprocessEnv because dep install runs on the real
// system PATH and TEMP, not in a sandbox.
func (m *Manager) DepEnv() []string {
	return append(m.buildSystemEnv(), m.SubprocessEnv()...)
}

// buildSystemEnv returns the essential OS-level env vars needed by any
// subprocess (PATH, HOME, TEMP, etc.).
func (m *Manager) buildSystemEnv() []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"SystemRoot=" + os.Getenv("SystemRoot"),
	}
	if home := os.Getenv("HOME"); home != "" {
		env = append(env, "HOME="+home)
	}
	if up := os.Getenv("USERPROFILE"); up != "" {
		env = append(env, "USERPROFILE="+up)
	}
	if tmp := os.Getenv("TEMP"); tmp != "" {
		env = append(env, "TEMP="+tmp, "TMP="+tmp)
	}
	if user := os.Getenv("USER"); user != "" {
		env = append(env, "USER="+user)
	}
	env = append(env, "LANG=en_US.UTF-8")
	return env
}

// MaskedURL returns the proxy URL with password masked for logging.
func (m *Manager) MaskedURL() string {
	if m.cfg.URL == "" {
		return "(disabled)"
	}
	u, err := url.Parse(m.cfg.URL)
	if err != nil {
		return m.cfg.URL
	}
	if m.cfg.Username != "" {
		u.User = url.UserPassword(m.cfg.Username, "****")
	} else {
		u.User = url.User("****")
	}
	return u.String()
}

// BuildHTTPProxyEnv creates proxy environment variables from a raw proxy URL
// for use when proxy credentials are passed via environment rather than config.
// Used as a fallback when the proxy manager is not available.
func BuildHTTPProxyEnv(proxyURL string) []string {
	if proxyURL == "" {
		return nil
	}
	// Pass through system-level proxy env vars if available
	httpProxy := os.Getenv("HTTP_PROXY")
	httpsProxy := os.Getenv("HTTPS_PROXY")
	noProxy := os.Getenv("NO_PROXY")

	var env []string
	if httpProxy != "" {
		env = append(env, "HTTP_PROXY="+httpProxy, "http_proxy="+httpProxy)
	}
	if httpsProxy != "" {
		env = append(env, "HTTPS_PROXY="+httpsProxy, "https_proxy="+httpsProxy)
	} else if httpProxy != "" {
		env = append(env, "HTTPS_PROXY="+httpProxy, "https_proxy="+httpProxy)
	}
	if noProxy != "" {
		env = append(env, "NO_PROXY="+noProxy, "no_proxy="+noProxy)
	}
	return env
}
