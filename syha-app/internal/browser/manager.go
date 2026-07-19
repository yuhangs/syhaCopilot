package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/playwright-community/playwright-go"
	"github.com/syha/syha-app/internal/logging"
)

// BrowserManager manages the Playwright Chromium browser lifecycle.
type BrowserManager struct {
	cfg Config

	mu      sync.RWMutex
	running bool
	pw      *playwright.Playwright
	browser playwright.Browser

	// Browser context with persistent storage for cookies/storage state
	context playwright.BrowserContext

	// Login state
	loginMu       sync.Mutex
	loginRequired bool
	loginURL      string
	loginConfirm  chan bool // channel to unblock waiting tool calls

	// OnLoginRequired is an optional callback invoked when a login page is detected.
	// The handler sets this to emit Wails events to the frontend.
	OnLoginRequired func(url string)

	// OnStatusChange is an optional callback invoked during browser launch at key
	// milestones (e.g. "initializing Playwright", "launching Chromium").
	// The handler sets this to emit real-time status events to the frontend so users
	// see feedback like "浏览器正在读取配置信息..." instead of a frozen UI.
	OnStatusChange func(phase string, message string)

	// Page management
	pageMu sync.RWMutex
	pages  map[string]playwright.Page // url → page

	// activePage 跟踪当前用户可见/操作的目标页。
	// SwitchTab 会更新此字段，GetActivePage 优先返回它。
	// 解决 BringToFront() 不改变 context.Pages() 顺序导致
	// 所有读内容操作都指向错误页面的问题。
	activePage   playwright.Page
	activePageMu sync.RWMutex

	// Snapshot cache — 避免重复从 Chromium 抓取页面数据
	snapMu    sync.RWMutex
	snapCache snapshotCache
}

// New creates a new BrowserManager.
func New(cfg Config) *BrowserManager {
	return &BrowserManager{
		cfg:    cfg,
		pages:  make(map[string]playwright.Page),
		running: false,
	}
}

// IsEnabled returns whether the browser feature is enabled in config.
func (m *BrowserManager) IsEnabled() bool {
	return m.cfg.Enabled
}

// IsHeadless returns whether the browser is configured to run headless.
func (m *BrowserManager) IsHeadless() bool {
	return m.cfg.Headless
}

// IsRunning returns whether the browser is currently running.
func (m *BrowserManager) IsRunning() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.running
}

// LaunchVisible starts the Chromium browser in visible (non-headless) mode,
// regardless of the config setting. This ensures the user can see and interact
// with the browser window directly.
func (m *BrowserManager) LaunchVisible() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		return nil
	}

	if !m.cfg.Enabled {
		return fmt.Errorf("browser feature is disabled in configuration")
	}

	// Force visible mode
	logging.L().Info("browser_launch_visible_start")
	return m.launchInternal(false) // force headless = false
}

// Launch starts the Chromium browser using the configured headless setting.
func (m *BrowserManager) Launch() error {
	t0 := time.Now()
	logging.L().Info("perf_browser_Launch_enter",
		"timestamp_unix_ms", t0.UnixMilli(),
	)
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		logging.L().Info("perf_browser_Launch_already_running",
			"elapsed_since_enter_us", time.Since(t0).Microseconds(),
		)
		return nil
	}

	if !m.cfg.Enabled {
		return fmt.Errorf("browser feature is disabled in configuration")
	}

	logging.L().Info("browser_launch_start",
		"headless", m.cfg.Headless,
		"elapsed_since_enter_us", time.Since(t0).Microseconds(),
	)
	return m.launchInternal(m.cfg.Headless)
}

// launchInternal performs the actual Chromium launch with the given headless setting.
// Emits OnStatusChange callbacks at key milestones so the frontend can show
// real-time progress instead of a frozen UI.
func (m *BrowserManager) launchInternal(headless bool) error {
	t0 := time.Now()
	logging.L().Info("perf_browser_launchInternal_start",
		"headless", headless,
		"timestamp_unix_ms", t0.UnixMilli(),
	)

	emit := func(phase, msg string) {
		if m.OnStatusChange != nil {
			elapsed := time.Since(t0).Milliseconds()
			logging.L().Info("perf_browser_emit_status",
				"phase", phase,
				"message", msg,
				"elapsed_ms", elapsed,
			)
			m.OnStatusChange(phase, msg)
		}
	}

	// Step 1: Start Playwright driver
	emit("browser_starting", "浏览器正在读取配置信息...")
	t1 := time.Now()
	pw, err := playwright.Run()
	dur1 := time.Since(t1).Milliseconds()
	logging.L().Info("perf_browser_step_playwright_run",
		"elapsed_ms", dur1,
		"total_elapsed_ms", time.Since(t0).Milliseconds(),
	)
	if err != nil {
		emit("browser_error", fmt.Sprintf("Playwright 驱动启动失败: %v", err))
		return fmt.Errorf("start playwright: %w", err)
	}
	emit("browser_starting", "Playwright 驱动已就绪，正在查找 Chromium 运行时...")

	// Step 2: Find Chromium executable (installed by playwright CLI)
	t2 := time.Now()
	chromiumPath := pw.Chromium.ExecutablePath()
	dur2 := time.Since(t2).Milliseconds()
	logging.L().Info("perf_browser_step_executable_path",
		"elapsed_ms", dur2,
		"chromium_path", chromiumPath,
		"total_elapsed_ms", time.Since(t0).Milliseconds(),
	)
	emit("browser_starting", "正在启动 Chromium 浏览器...")

	// Launch Chromium
	// NOTE: Proxy is intentionally NOT injected via --proxy-server or context
	// options. The browser uses the system network directly. If proxy is needed,
	// the user should configure it manually in Chromium's settings.
	launchOpts := playwright.BrowserTypeLaunchOptions{
		Headless: playwright.Bool(headless),
		Args: []string{
			"--disable-blink-features=AutomationControlled",
			"--disable-features=IsolateOrigins,site-per-process",
			"--no-sandbox",
			"--disable-setuid-sandbox",
		},
	}
	if chromiumPath != "" {
		launchOpts.ExecutablePath = playwright.String(chromiumPath)
	}

	t3 := time.Now()
	browser, err := pw.Chromium.Launch(launchOpts)
	dur3 := time.Since(t3).Milliseconds()
	logging.L().Info("perf_browser_step_chromium_launch",
		"elapsed_ms", dur3,
		"total_elapsed_ms", time.Since(t0).Milliseconds(),
	)
	if err != nil {
		pw.Stop()
		emit("browser_error", fmt.Sprintf("Chromium 启动失败: %v", err))
		return fmt.Errorf("launch chromium: %w", err)
	}
	emit("browser_starting", "Chromium 已启动，正在创建浏览器上下文...")

	// Create a persistent context (saves login info between sessions)
	// Note: persistent context uses a user data directory for storage
	contextOpts := playwright.BrowserNewContextOptions{
		Viewport: &playwright.Size{
			Width:  m.cfg.Width,
			Height: m.cfg.Height,
		},
		Locale:            playwright.String("zh-CN"),
		AcceptDownloads:   playwright.Bool(true),
		IgnoreHttpsErrors: playwright.Bool(true),
	}

	// Apply proxy at the context level with authentication support.
	// Unlike --proxy-server arg, this allows Playwright to handle proxy auth
	// (Basic) transparently for all requests made by this context.
	if m.cfg.ProxyURL != "" {
		contextOpts.Proxy = &playwright.Proxy{
			Server: m.cfg.ProxyURL,
		}
		if m.cfg.ProxyUsername != "" {
			contextOpts.Proxy.Username = playwright.String(m.cfg.ProxyUsername)
			contextOpts.Proxy.Password = playwright.String(m.cfg.ProxyPassword)
		}
		if m.cfg.NoProxy != "" {
			contextOpts.Proxy.Bypass = playwright.String(m.cfg.NoProxy)
		}
		logging.L().Info("browser_context_proxy_configured",
			"has_auth", m.cfg.ProxyUsername != "",
			"no_proxy", m.cfg.NoProxy,
		)
	}

	t4 := time.Now()
	browserCtx, err := browser.NewContext(contextOpts)
	dur4 := time.Since(t4).Milliseconds()
	logging.L().Info("perf_browser_step_new_context",
		"elapsed_ms", dur4,
		"total_elapsed_ms", time.Since(t0).Milliseconds(),
	)
	if err != nil {
		// Fallback: use default context
		browserCtx = browser.Contexts()[0]
		if browserCtx == nil {
			browser.Close()
			pw.Stop()
			emit("browser_error", fmt.Sprintf("创建浏览器上下文失败: %v", err))
			return fmt.Errorf("create browser context: %w", err)
		}
	}

	m.pw = pw
	m.browser = browser
	m.context = browserCtx
	m.running = true

	totalDur := time.Since(t0).Milliseconds()
	logging.L().Info("perf_browser_launchInternal_complete",
		"step1_playwright_run_ms", dur1,
		"step2_executable_path_ms", dur2,
		"step3_chromium_launch_ms", dur3,
		"step4_new_context_ms", dur4,
		"total_ms", totalDur,
	)
	emit("browser_ready", "浏览器已就绪")
	logging.L().Info("browser_launched",
		"headless", headless,
		"chromium", chromiumPath,
		"total_launch_ms", totalDur,
	)
	return nil
}

// Shutdown closes the browser and cleans up.
func (m *BrowserManager) Shutdown() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.running {
		return
	}

	logging.L().Info("browser_shutdown_start")

	if m.browser != nil {
		m.browser.Close()
		m.browser = nil
	}
	if m.pw != nil {
		m.pw.Stop()
		m.pw = nil
	}

	m.running = false
	m.pages = make(map[string]playwright.Page)

	// 清理快照缓存
	m.snapMu.Lock()
	m.snapCache = snapshotCache{}
	m.snapMu.Unlock()

	logging.L().Info("browser_shutdown_complete")
}

// Navigate navigates to the given URL and returns the active page.
// It detects login forms automatically.
func (m *BrowserManager) Navigate(url string) (playwright.Page, error) {
	if !m.IsRunning() {
		return nil, fmt.Errorf("browser is not running")
	}

	logging.L().Info("browser_navigate", "url", url)

	page, err := m.context.NewPage()
	if err != nil {
		return nil, fmt.Errorf("create page: %w", err)
	}

	if _, err := page.Goto(url, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateNetworkidle,
		Timeout:   playwright.Float(float64(m.cfg.TimeoutDuration().Milliseconds())),
	}); err != nil {
		page.Close()
		return nil, fmt.Errorf("navigate to %s: %w", url, err)
	}

	m.cachePage(url, page)

	// 导航到新页面后，更新 activePage
	m.activePageMu.Lock()
	m.activePage = page
	m.activePageMu.Unlock()

	// Auto-detect login pages
	m.detectLogin(page, url)

	// 导航后使快照缓存失效
	m.InvalidateSnapshot()

	return page, nil
}

// GetActivePage returns the currently active / frontmost page.
// It prefers the page explicitly set by SwitchTab/Navigate over
// the last page in context.Pages(), because BringToFront() does
// not change the internal page order.
func (m *BrowserManager) GetActivePage() (playwright.Page, error) {
	if !m.IsRunning() {
		return nil, fmt.Errorf("browser is not running")
	}

	// 优先使用显式设置的活动页
	m.activePageMu.RLock()
	if m.activePage != nil && !m.activePage.IsClosed() {
		page := m.activePage
		m.activePageMu.RUnlock()
		return page, nil
	}
	m.activePageMu.RUnlock()

	// 回退到最后一页（兼容未设置 activePage 的场景）
	pages := m.context.Pages()
	if len(pages) == 0 {
		return nil, fmt.Errorf("no pages open")
	}
	return pages[len(pages)-1], nil
}

// GetOrCreatePage returns an existing page or creates a new one.
func (m *BrowserManager) GetOrCreatePage() (playwright.Page, error) {
	if !m.IsRunning() {
		return nil, fmt.Errorf("browser is not running")
	}

	pages := m.context.Pages()
	if len(pages) > 0 {
		return pages[len(pages)-1], nil
	}

	return m.context.NewPage()
}

// Screenshot takes a screenshot of the current page.
func (m *BrowserManager) Screenshot() (string, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return "", err
	}

	opts := playwright.PageScreenshotOptions{
		Type:     playwright.ScreenshotTypePng,
		FullPage: playwright.Bool(false),
	}

	data, err := page.Screenshot(opts)
	if err != nil {
		return "", fmt.Errorf("screenshot: %w", err)
	}

	return base64.StdEncoding.EncodeToString(data), nil
}

// GetRenderedHTML returns the rendered DOM HTML source — what the user actually
// sees in the browser after JavaScript execution. This gives the LLM full
// structural context (element hierarchy, attributes, text content) to understand
// the page and plan interactions.
//
// The returned HTML is cleaned: script/style/svg/iframe tags are removed,
// event handlers are stripped, excessive whitespace is compressed, and the
// result is truncated to ~30KB to fit LLM context windows.
func (m *BrowserManager) GetRenderedHTML() (string, string, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return "", "", err
	}

	title, err := page.Title()
	if err != nil {
		title = ""
	}

	// Extract the fully rendered DOM after JS execution.
	// This is the HTML the user sees — NOT the initial source from the server.
	raw, err := page.Evaluate(`() => {
		const clone = document.documentElement.cloneNode(true);

		// Remove non-semantic / heavy elements that add no value for LLM
		const remove = 'script, style, noscript, svg, iframe, template, link[rel*="stylesheet"], meta, base, [aria-hidden="true"], [hidden]';
		clone.querySelectorAll(remove).forEach(el => el.remove());

		// Clean <head> — keep only <title>
		const head = clone.querySelector('head');
		if (head) {
			const t = head.querySelector('title');
			head.innerHTML = t ? t.outerHTML : '';
		}

		// Collect & remove comment nodes safely
		const walker = document.createTreeWalker(clone, 128 /* NodeFilter.SHOW_COMMENT */);
		const comments = [];
		while (walker.nextNode()) comments.push(walker.currentNode);
		comments.forEach(c => c.remove());

		return clone.outerHTML;
	}`)
	if err != nil {
		return title, "", fmt.Errorf("extract rendered HTML: %w", err)
	}

	html := sanitizeRenderedHTML(raw.(string), 30000)

	return title, html, nil
}

// GetTextContent returns the page's plain text content (innerText).
// This is a lighter alternative to GetRenderedHTML when only text is needed.
func (m *BrowserManager) GetTextContent() (string, string, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return "", "", err
	}

	title, err := page.Title()
	if err != nil {
		title = ""
	}

	text, err := page.Evaluate(`() => {
		const clone = document.body.cloneNode(true);
		clone.querySelectorAll('script, style, noscript, [aria-hidden="true"]').forEach(e => e.remove());
		return clone.innerText || clone.textContent || '';
	}`)
	if err != nil {
		return title, "", fmt.Errorf("extract text content: %w", err)
	}

	content := text.(string)
	lines := strings.Split(content, "\n")
	var trimmed []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			trimmed = append(trimmed, line)
		}
	}

	return title, strings.Join(trimmed, "\n"), nil
}

// sanitizeRenderedHTML cleans and compresses rendered DOM HTML for LLM consumption.
// It strips inline event handlers, verbose style attributes, long data-*
// attributes, compresses whitespace, and truncates to maxBytes.
func sanitizeRenderedHTML(html string, maxBytes int) string {
	// 1. Strip inline event handlers (onclick, onload, onerror, etc.)
	reEvent := regexp.MustCompile(`\s+on\w+\s*=\s*"[^"]*"`)
	html = reEvent.ReplaceAllString(html, "")
	reEventSQ := regexp.MustCompile(`\s+on\w+\s*=\s*'[^']*'`)
	html = reEventSQ.ReplaceAllString(html, "")

	// 2. Strip excessively long inline styles
	reLongStyle := regexp.MustCompile(`\s+style\s*=\s*"[^"]{100,}"`)
	html = reLongStyle.ReplaceAllString(html, "")

	// 3. Strip very long data-* attribute values
	reLongData := regexp.MustCompile(`\s+data-\w+\s*=\s*"[^"]{80,}"`)
	html = reLongData.ReplaceAllString(html, "")

	// 4. Compress whitespace to reduce token count
	html = regexp.MustCompile(`[ \t]{2,}`).ReplaceAllString(html, " ")
	html = regexp.MustCompile(`>\s+<`).ReplaceAllString(html, "><")
	html = regexp.MustCompile(`\n{2,}`).ReplaceAllString(html, "\n")

	// 5. Trim leading/trailing whitespace on each line
	lines := strings.Split(html, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	html = strings.Join(lines, "\n")

	// 6. Truncate if too large, with a note for the LLM
	if len(html) > maxBytes {
		truncatedKB := maxBytes / 1024
		html = html[:maxBytes] +
			"\n\n<!-- [HTML truncated at " + strconv.Itoa(truncatedKB) +
			"KB. Use browser_get_content with format=text for a summary, " +
			"or browser_get_elements for interactive element details, " +
			"or browser_scroll to view different parts of the page.] -->"
	}

	return html
}

// GetInteractiveElements returns a list of clickable/form elements on the page.
// This helps the LLM understand what elements are available for interaction.
func (m *BrowserManager) GetInteractiveElements() (string, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return "", err
	}

	result, err := page.Evaluate(`() => {
		const elements = [];
		const selectors = 'a, button, input, select, textarea, [onclick], [role="button"], [role="link"], [role="checkbox"], [role="radio"], [role="combobox"], [role="option"], [role="tab"], [role="menuitem"], [role="textbox"]';
		document.querySelectorAll(selectors).forEach((el, i) => {
			if (i > 150) return; // max 150 elements
			const rect = el.getBoundingClientRect();
			if (rect.width === 0 || rect.height === 0) return; // invisible
			const tag = el.tagName.toLowerCase();
			const type = el.type || '';
			const id = el.id || '';
			const name = el.name || '';
			const text = (el.innerText || el.value || el.placeholder || el.getAttribute('aria-label') || '').trim().substring(0, 100);
			const href = el.href || '';
			const ariaLabel = el.getAttribute('aria-label') || '';
			const placeholder = el.placeholder || '';
			const role = el.getAttribute('role') || '';
			const disabled = el.disabled || false;
			const checked = el.checked !== undefined ? el.checked : null;

			// Build a stable selector
			let bestSelector = '';
			if (id) {
				bestSelector = '#' + id;
			} else if (name) {
				bestSelector = tag + '[name="' + name + '"]';
			} else if (ariaLabel) {
				bestSelector = tag + '[aria-label="' + ariaLabel + '"]';
			} else if (el.className && typeof el.className === 'string') {
				const cls = el.className.trim().split(/\s+/)[0];
				if (cls) bestSelector = tag + '.' + cls;
			}
			if (!bestSelector) bestSelector = tag;

			// For <select>, extract option list
			let options = null;
			if (tag === 'select') {
				options = [];
				el.querySelectorAll('option').forEach(opt => {
					options.push({
						value: opt.value || '',
						label: (opt.innerText || opt.value || '').trim().substring(0, 60)
					});
				});
			}

			elements.push({
				index: i,
				tag: tag,
				type: type,
				id: id,
				name: name,
				text: text,
				href: href,
				selector: bestSelector,
				aria_label: ariaLabel,
				placeholder: placeholder,
				role: role,
				disabled: disabled,
				checked: checked,
				options: options,
				visible: true
			});
		});
		return JSON.stringify(elements);
	}`)
	if err != nil {
		return "", fmt.Errorf("get interactive elements: %w", err)
	}

	return result.(string), nil
}

// Click clicks an element matching the given selector.
func (m *BrowserManager) Click(selector string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_click", "selector", selector)

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		Timeout: playwright.Float(timeout),
	})
	if err != nil {
		return fmt.Errorf("wait for element %s: %w", selector, err)
	}

	return page.Click(selector, playwright.PageClickOptions{
		Timeout: playwright.Float(timeout),
	})
}

// Type types text into an input element.
func (m *BrowserManager) Type(selector, text string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_type", "selector", selector, "text_len", len(text))

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		Timeout: playwright.Float(timeout),
	})
	if err != nil {
		return fmt.Errorf("wait for element %s: %w", selector, err)
	}

	// Clear existing content and fill
	if err := page.Fill(selector, text, playwright.PageFillOptions{
		Timeout: playwright.Float(timeout),
	}); err != nil {
		return fmt.Errorf("fill element %s: %w", selector, err)
	}

	return nil
}

// UploadFile sets files on a <input type="file"> element using Playwright's
// SetInputFiles, which is the correct API for file uploads. This is the browser
// equivalent of clicking "Choose File" and selecting a file from disk.
//
// Important: browser_type CANNOT handle file inputs (Playwright rejects Fill()
// on input[type=file]). Use this method instead.
func (m *BrowserManager) UploadFile(selector, filePath string) error {
	t0 := time.Now()
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	// 🔍 埋点：记录上传前的页面状态
	preURL := page.URL()
	preTitle, _ := page.Title()
	logging.L().Info("perf_upload_enter",
		"raw_selector", selector,
		"raw_file_path", filePath,
		"page_url_before", preURL,
		"page_title_before", preTitle,
		"timestamp_unix_ms", t0.UnixMilli(),
	)

	// Resolve the actual file path: the LLM may pass paths with invalid
	// Windows filename characters (e.g. literal " from JSON escaping),
	// or paths that don't exactly match what's on disk.
	tResolve := time.Now()
	resolvedPath, err := resolveUploadFilePath(filePath)
	durResolve := time.Since(tResolve).Milliseconds()
	if err != nil {
		logging.L().Error("perf_upload_resolve_failed",
			"raw_file_path", filePath,
			"error", err,
			"elapsed_ms", durResolve,
		)
		return fmt.Errorf("resolve file path: %w", err)
	}

	logging.L().Info("perf_upload_file_resolved",
		"selector", selector,
		"resolved_path", resolvedPath,
		"resolve_elapsed_ms", durResolve,
		"total_elapsed_ms", time.Since(t0).Milliseconds(),
	)

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())

	// Wait for the file input element to be attached to the DOM.
	// We use "attached" state (not "visible") because file inputs are often
	// hidden for styling (opacity:0, visibility:hidden) while still functional.
	tWait := time.Now()
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		State:   playwright.WaitForSelectorStateAttached,
		Timeout: playwright.Float(timeout),
	})
	durWait := time.Since(tWait).Milliseconds()
	if err != nil {
		logging.L().Error("perf_upload_wait_selector_failed",
			"selector", selector,
			"elapsed_ms", durWait,
			"error", err,
		)
		return fmt.Errorf("wait for file input %s: %w", selector, err)
	}
	logging.L().Info("perf_upload_selector_attached",
		"selector", selector,
		"elapsed_ms", durWait,
	)

	// 🔧 验证 selector 是否确实是 <input type="file"> 元素
	// 如果 LLM 错误地将按钮/div 作为上传目标，提前给出明确错误信息
	tagCheck, jsErr := page.Evaluate(fmt.Sprintf(
		`(function(){
			var el = document.querySelector(%q);
			if (!el) return JSON.stringify({valid:false, reason:"element_not_found"});
			var isInput = el.tagName === 'INPUT';
			var isFile = el.type === 'file';
			return JSON.stringify({valid: isInput && isFile, tag: el.tagName, type: el.type || '', reason: !isInput ? 'not_an_input:'+el.tagName : (!isFile ? 'input_but_not_file_type:'+el.type : 'ok')});
		})()`,
		selector,
	))
	if jsErr == nil {
		var vc struct {
			Valid  bool   `json:"valid"`
			Tag    string `json:"tag"`
			Type   string `json:"type"`
			Reason string `json:"reason"`
		}
		if json.Unmarshal([]byte(fmt.Sprintf("%v", tagCheck)), &vc) == nil && !vc.Valid {
			logging.L().Error("perf_upload_invalid_selector",
				"selector", selector,
				"actual_tag", vc.Tag,
				"actual_type", vc.Type,
				"reason", vc.Reason,
			)
			return fmt.Errorf(
				"browser_upload: selector %q 指向的不是 <input type=\"file\"> 元素（实际是 <%s type=\"%s\">）。\n"+
					"请使用 browser_snapshot 或 browser_exec_js 查找页面中真正的文件上传 input 元素。\n"+
					"常见隐藏方式：Ant Design 用 button.ant-btn 触发上传，真正的 <input type=\"file\"> 是隐藏的。\n"+
					"正确做法：browser_exec_js({\"code\": \"document.querySelector('input[type=\\\"file\\\"]') !== null\"}) 先找到它。",
				selector, vc.Tag, vc.Type,
			)
		}
	}

	// SetInputFiles attaches the file to the input element.
	// Note: this version of playwright-go does not support Force option.
	// We use WaitForSelector with "attached" state above to handle hidden inputs.
	tSetFiles := time.Now()
	if err := page.SetInputFiles(selector, []string{resolvedPath}, playwright.PageSetInputFilesOptions{
		Timeout: playwright.Float(timeout),
	}); err != nil {
		dur := time.Since(tSetFiles).Milliseconds()
		logging.L().Error("perf_upload_setfiles_failed",
			"selector", selector,
			"file_path", resolvedPath,
			"elapsed_ms", dur,
			"total_elapsed_ms", time.Since(t0).Milliseconds(),
			"error", err,
		)
		return fmt.Errorf("upload file to %s: %w", selector, err)
	}
	durSetFiles := time.Since(tSetFiles).Milliseconds()

	// 🔍 埋点：SetInputFiles 成功后，立即用 JS 检查文件 input 状态
	postURL := page.URL()
	postTitle, _ := page.Title()

	// 检查 input.files 中是否有文件
	filesCheck, jsErr := page.Evaluate(fmt.Sprintf(
		`(function(){
			var el = document.querySelector(%q);
			if (!el) return JSON.stringify({error:"element_not_found"});
			var files = el.files;
			var names = [];
			for (var i=0; i<files.length; i++) names.push(files[i].name);
			return JSON.stringify({files_count: files.length, file_names: names, tag: el.tagName, type: el.type});
		})()`,
		selector,
	))
	// 查找页面上可能的"上传成功"提示元素
	uiCheck, _ := page.Evaluate(`(function(){
		var indicators = [];
		var selectors = ['.upload-success', '.upload-progress', '.file-list', '.file-item',
			'[class*="upload"]', '[class*="file"]', '[class*="attachment"]',
			'.ant-upload-list', '.el-upload-list', '.upload-list'];
		for (var i=0; i<selectors.length; i++) {
			var els = document.querySelectorAll(selectors[i]);
			if (els.length > 0) {
				var texts = [];
				for (var j=0; j<Math.min(els.length,3); j++) {
					texts.push(els[j].innerText ? els[j].innerText.substring(0,80) : '(no text)');
				}
				indicators.push({selector: selectors[i], count: els.length, samples: texts});
			}
		}
		return JSON.stringify(indicators);
	})()`)

	logging.L().Info("perf_upload_setfiles_done",
		"selector", selector,
		"file_path", resolvedPath,
		"setfiles_elapsed_ms", durSetFiles,
		"total_elapsed_ms", time.Since(t0).Milliseconds(),
		"page_url_after", postURL,
		"page_title_after", postTitle,
		"url_changed", preURL != postURL,
		"input_files_check", fmt.Sprintf("%v", filesCheck),
		"ui_indicators", fmt.Sprintf("%v", uiCheck),
		"js_check_error", fmt.Sprintf("%v", jsErr),
	)

	// 🔍 等待一小段时间后再次检查，看页面是否异步处理了文件
	time.Sleep(500 * time.Millisecond)
	uiCheck2, _ := page.Evaluate(`(function(){
		var indicators = [];
		var selectors = ['.upload-success', '.upload-progress', '.file-list', '.file-item',
			'[class*="upload"]', '[class*="file"]', '[class*="attachment"]',
			'.ant-upload-list', '.el-upload-list', '.upload-list'];
		for (var i=0; i<selectors.length; i++) {
			var els = document.querySelectorAll(selectors[i]);
			if (els.length > 0) {
				var texts = [];
				for (var j=0; j<Math.min(els.length,3); j++) {
					texts.push(els[j].innerText ? els[j].innerText.substring(0,80) : '(no text)');
				}
				indicators.push({selector: selectors[i], count: els.length, samples: texts});
			}
		}
		return JSON.stringify(indicators);
	})()`)
	logging.L().Info("perf_upload_postwait_check",
		"delay_ms", 500,
		"ui_indicators_after_wait", fmt.Sprintf("%v", uiCheck2),
		"total_elapsed_ms", time.Since(t0).Milliseconds(),
	)

	return nil
}

// resolveUploadFilePath validates and normalizes a file path for upload.
// It handles LLM quirks like: literal double-quotes in path, path with backslashes,
// path that doesn't exist but a close variant does.
func resolveUploadFilePath(raw string) (string, error) {
	// 1. Normalize separators: accept both / and \, convert to OS-native
	cleaned := filepath.FromSlash(filepath.ToSlash(raw))

	// 2. Strip shell/JSON quoting artifacts
	cleaned = strings.Trim(cleaned, `"'`)

	// 3. Strip characters that are NEVER valid in Windows file names
	// These often creep in from LLM when user writes: "AI+". We clean them
	// from individual path segments (not the separator).
	invalidChars := regexp.MustCompile(`["<>|?*]`)
	parts := strings.Split(cleaned, string(filepath.Separator))
	for i, p := range parts {
		parts[i] = invalidChars.ReplaceAllString(p, "")
	}
	cleaned = strings.Join(parts, string(filepath.Separator))

	// Also strip full-width quotes " " that LLMs sometimes produce
	cleaned = strings.NewReplacer("\u201c", "", "\u201d", "").Replace(cleaned)

	logging.L().Info("browser_upload_path_clean",
		"raw", raw,
		"cleaned", cleaned,
	)

	// 4. Check if the cleaned path exists
	if fileExists(cleaned) {
		return cleaned, nil
	}

	// 5. If cleaned path doesn't exist, try fuzzy match in the same directory
	dir := filepath.Dir(cleaned)
	base := filepath.Base(cleaned)
	if entries, err := os.ReadDir(dir); err == nil {
		baseLower := strings.ToLower(base)
		var candidates []string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			nameLower := strings.ToLower(e.Name())
			// Exact case-insensitive match
			if nameLower == baseLower {
				candidates = append(candidates, e.Name())
			}
		}
		if len(candidates) == 1 {
			full := filepath.Join(dir, candidates[0])
			logging.L().Info("browser_upload_path_fuzzy_match",
				"requested", cleaned,
				"found", full,
			)
			return full, nil
		}
		if len(candidates) > 1 {
			return "", fmt.Errorf("multiple files match %q in %s: %s — please specify exact name",
				base, dir, strings.Join(candidates, ", "))
		}

		// 5a. Normalized fuzzy match: strip the same invalid chars from
		// directory filenames, then compare. This handles cases where the
		// actual filename contains " or other stripped chars that were
		// removed from the LLM-provided path during cleaning.
		baseNormalized := invalidChars.ReplaceAllString(baseLower, "")
		baseNormalized = strings.NewReplacer("\u201c", "", "\u201d", "").Replace(baseNormalized)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			nameLower := strings.ToLower(e.Name())
			nameNormalized := invalidChars.ReplaceAllString(nameLower, "")
			nameNormalized = strings.NewReplacer("\u201c", "", "\u201d", "").Replace(nameNormalized)
			if nameNormalized == baseNormalized && nameLower != baseLower {
				candidates = append(candidates, e.Name())
			}
		}
		if len(candidates) == 1 {
			full := filepath.Join(dir, candidates[0])
			logging.L().Info("browser_upload_path_fuzzy_match_normalized",
				"requested", cleaned,
				"found", full,
			)
			return full, nil
		}
		if len(candidates) > 1 {
			return "", fmt.Errorf("multiple files match (after normalization) %q in %s: %s — please specify exact name",
				base, dir, strings.Join(candidates, ", "))
		}
	}

	// 6. Still not found — give a helpful error with dir listing
	dirListing := "(could not read directory)"
	if entries, err := os.ReadDir(dir); err == nil {
		var names []string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			names = append(names, e.Name())
		}
		if len(names) <= 20 {
			dirListing = strings.Join(names, ", ")
		} else {
			dirListing = fmt.Sprintf("%d files in %s (showing first 20: %s)",
				len(names), dir, strings.Join(names[:20], ", "))
		}
	}
	return "", fmt.Errorf("file not found: %q → cleaned to %q\nfiles in %s: %s",
		raw, cleaned, dir, dirListing)
}

// fileExists returns true if path exists and is a regular file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Scroll scrolls the page in the given direction.
func (m *BrowserManager) Scroll(direction string, amount int) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_scroll", "direction", direction, "amount", amount)

	script := fmt.Sprintf("window.scrollBy(0, %d)", amount)
	if direction == "up" {
		script = fmt.Sprintf("window.scrollBy(0, -%d)", amount)
	} else if direction == "bottom" {
		script = "window.scrollTo(0, document.body.scrollHeight)"
	} else if direction == "top" {
		script = "window.scrollTo(0, 0)"
	}

	_, err = page.Evaluate(script)
	return err
}

// SelectOption selects an option in a <select> dropdown by value, label, or index.
// The 'value' parameter can be:
//   - A value attribute: "option-value"
//   - Visible text/label: "Option Label"
//   - Zero-based index as string: "0", "1"
func (m *BrowserManager) SelectOption(selector, optionValue string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_select_option", "selector", selector, "value", optionValue)

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(timeout),
	})
	if err != nil {
		return fmt.Errorf("wait for select element %s: %w", selector, err)
	}

	// Try selecting by value first, then by label
	_, err = page.SelectOption(selector, playwright.SelectOptionValues{
		Values: &[]string{optionValue},
	}, playwright.PageSelectOptionOptions{
		Timeout: playwright.Float(timeout),
	})
	if err != nil {
		// Fallback: try by label
		_, err = page.SelectOption(selector, playwright.SelectOptionValues{
			Labels: &[]string{optionValue},
		}, playwright.PageSelectOptionOptions{
			Timeout: playwright.Float(timeout),
		})
	}
	if err != nil {
		return fmt.Errorf("select option '%s' in %s: %w", optionValue, selector, err)
	}

	return nil
}

// Hover hovers the mouse over an element.
func (m *BrowserManager) Hover(selector string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_hover", "selector", selector)

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(timeout),
	})
	if err != nil {
		return fmt.Errorf("wait for element %s: %w", selector, err)
	}

	return page.Hover(selector)
}

// PressKey presses a keyboard key (e.g., "Enter", "Tab", "Escape", "ArrowDown").
// Use this for keyboard shortcuts, form submission via Enter, etc.
func (m *BrowserManager) PressKey(key string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_press_key", "key", key)

	return page.Keyboard().Press(key)
}

// PressKeyOnElement focuses an element and presses a key (e.g., Enter after typing).
func (m *BrowserManager) PressKeyOnElement(selector, key string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_press_key_on_element", "selector", selector, "key", key)

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(timeout),
	})
	if err != nil {
		return fmt.Errorf("wait for element %s: %w", selector, err)
	}

	if err := page.Focus(selector); err != nil {
		return fmt.Errorf("focus element %s: %w", selector, err)
	}

	return page.Keyboard().Press(key)
}

// Check checks a checkbox or radio button.
func (m *BrowserManager) Check(selector string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_check", "selector", selector)

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	return page.Check(selector, playwright.PageCheckOptions{
		Timeout: playwright.Float(timeout),
	})
}

// Uncheck unchecks a checkbox.
func (m *BrowserManager) Uncheck(selector string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_uncheck", "selector", selector)

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	return page.Uncheck(selector, playwright.PageUncheckOptions{
		Timeout: playwright.Float(timeout),
	})
}

// DoubleClick double-clicks an element.
func (m *BrowserManager) DoubleClick(selector string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_double_click", "selector", selector)

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(timeout),
	})
	if err != nil {
		return fmt.Errorf("wait for element %s: %w", selector, err)
	}

	return page.Dblclick(selector, playwright.PageDblclickOptions{
		Timeout: playwright.Float(timeout),
	})
}

// GetElementAttribute returns the value of a specified attribute on an element.
func (m *BrowserManager) GetElementAttribute(selector, attr string) (string, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return "", err
	}

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(timeout),
	})
	if err != nil {
		return "", fmt.Errorf("wait for element %s: %w", selector, err)
	}

	return page.GetAttribute(selector, attr)
}

// GoBack navigates back in browser history.
func (m *BrowserManager) GoBack() error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_go_back")
	_, err = page.GoBack()
	return err
}

// GoForward navigates forward in browser history.
func (m *BrowserManager) GoForward() error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_go_forward")
	_, err = page.GoForward()
	return err
}

// Reload reloads the current page.
func (m *BrowserManager) Reload() error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	logging.L().Info("browser_reload")
	_, err = page.Reload()
	return err
}

// ExecuteJS executes arbitrary JavaScript on the page.
func (m *BrowserManager) ExecuteJS(code string) (interface{}, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return nil, err
	}

	return page.Evaluate(code)
}

// WaitForSelector waits for an element to appear.
func (m *BrowserManager) WaitForSelector(selector string) error {
	page, err := m.GetActivePage()
	if err != nil {
		return err
	}

	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())
	_, err = page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(timeout),
	})
	return err
}

// Status returns the current browser status for the frontend.
func (m *BrowserManager) Status() Status {
	s := Status{Running: m.IsRunning()}

	if !s.Running {
		return s
	}

	page, err := m.GetActivePage()
	if err == nil {
		s.PageURL = page.URL()
		s.PageTitle, _ = page.Title()
	}

	m.loginMu.Lock()
	if m.loginRequired {
		s.LoginURL = m.loginURL
	}
	m.loginMu.Unlock()

	return s
}

// cachePage stores a page reference for later use.
func (m *BrowserManager) cachePage(url string, page playwright.Page) {
	m.pageMu.Lock()
	defer m.pageMu.Unlock()
	m.pages[url] = page

	// Clean up old pages (keep maximum 10)
	if len(m.pages) > 10 {
		for k := range m.pages {
			delete(m.pages, k)
			break
		}
	}
}

// CreateBackgroundPage creates a new background page for off-screen operations.
func (m *BrowserManager) CreateBackgroundPage() (playwright.Page, error) {
	if !m.IsRunning() {
		return nil, fmt.Errorf("browser is not running")
	}
	return m.context.NewPage()
}

// GetPageTitle returns the title of the active page.
func (m *BrowserManager) GetPageTitle() (string, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return "", err
	}
	return page.Title()
}

// GetPageURL returns the URL of the active page.
func (m *BrowserManager) GetPageURL() (string, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return "", err
	}
	return page.URL(), nil
}

// ListTabs returns information about all open tabs/pages in the browser.
// This is essential for multi-tab tasks where the user may want to operate
// on a tab other than the currently active one.
func (m *BrowserManager) ListTabs() ([]map[string]string, error) {
	if !m.IsRunning() {
		return nil, fmt.Errorf("browser is not running")
	}
	pages := m.context.Pages()
	if len(pages) == 0 {
		return []map[string]string{}, nil
	}
	activePage, _ := m.GetActivePage()
	tabs := make([]map[string]string, 0, len(pages))
	for i, p := range pages {
		title, _ := p.Title()
		url := p.URL()
		isActive := false
		if activePage != nil && p == activePage {
			isActive = true
		}
		tabs = append(tabs, map[string]string{
			"index":     fmt.Sprintf("%d", i+1),
			"title":     title,
			"url":       url,
			"is_active": fmt.Sprintf("%v", isActive),
		})
	}
	logging.L().Info("browser_list_tabs", "tab_count", len(tabs))
	return tabs, nil
}

// SwitchTab switches to a tab by its 1-based index (matching ListTabs output).
// It calls BringToFront() on the target page and updates the active page
// tracking so subsequent content operations operate on the correct page.
func (m *BrowserManager) SwitchTab(index int) (map[string]string, error) {
	if !m.IsRunning() {
		return nil, fmt.Errorf("browser is not running")
	}
	pages := m.context.Pages()
	if len(pages) == 0 {
		return nil, fmt.Errorf("no tabs open")
	}
	if index < 1 || index > len(pages) {
		return nil, fmt.Errorf("invalid tab index %d (valid range: 1-%d)", index, len(pages))
	}
	target := pages[index-1]
	if err := target.BringToFront(); err != nil {
		return nil, fmt.Errorf("switch to tab %d: %w", index, err)
	}

	// 将 activePage 指向新切换的页面，确保后续 GetActivePage()
	// 以及所有依赖它的方法（snapshot/get_content/click 等）操作正确页面
	m.activePageMu.Lock()
	m.activePage = target
	m.activePageMu.Unlock()

	// 切换了页面，快照缓存必须失效
	m.InvalidateSnapshot()

	title, _ := target.Title()
	url := target.URL()
	result := map[string]string{
		"index":     fmt.Sprintf("%d", index),
		"title":     title,
		"url":       url,
		"is_active": "true",
	}
	logging.L().Info("browser_switch_tab", "index", index, "title", title, "url", url)
	return result, nil
}

// ClosePage closes a page by URL pattern.
func (m *BrowserManager) ClosePage(url string) error {
	m.pageMu.Lock()
	defer m.pageMu.Unlock()

	if page, ok := m.pages[url]; ok {
		delete(m.pages, url)
		return page.Close()
	}
	return nil
}

// NavigateExisting navigates an existing page or creates a new one.
func (m *BrowserManager) NavigateExisting(url string) (playwright.Page, error) {
	m.pageMu.RLock()
	page, exists := m.pages[url]
	m.pageMu.RUnlock()

	if exists && !page.IsClosed() {
		if _, err := page.Goto(url, playwright.PageGotoOptions{
			WaitUntil: playwright.WaitUntilStateNetworkidle,
			Timeout:   playwright.Float(float64(m.cfg.TimeoutDuration().Milliseconds())),
		}); err != nil {
			return nil, fmt.Errorf("navigate existing page to %s: %w", url, err)
		}
		m.detectLogin(page, url)
		return page, nil
	}

	return m.Navigate(url)
}

// GetLazyBrowser returns a lazily-initialized browser. If the browser is not
// running, it launches it. If it's been initialized but connection lost, it
// reconnects. This is the recommended entry point for tool calls.
func (m *BrowserManager) GetLazyBrowser(ctx context.Context) error {
	if m.IsRunning() {
		return nil
	}

	// Check if context was cancelled
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	return m.Launch()
}
