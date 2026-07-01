package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/prompts"
)

// ==============================
//  BrowserNavigateTool
// ==============================

// BrowserNavigateTool navigates the browser to a URL.
type BrowserNavigateTool struct {
	mgr *BrowserManager
}

func NewBrowserNavigateTool(mgr *BrowserManager) *BrowserNavigateTool {
	return &BrowserNavigateTool{mgr: mgr}
}

func (t *BrowserNavigateTool) Name() string { return "browser_navigate" }

func (t *BrowserNavigateTool) Description() string {
	return `导航浏览器到指定的 URL。打开或刷新网页。
参数 JSON: {"url": "https://example.com"}
如果检测到登录页面，会自动触发登录等待流程。
返回页面标题和 URL。

导航完成后，建议立即调用 browser_get_content 获取页面渲染后的 HTML 源代码
来理解当前页面内容，而非依赖截图。`
}

func (t *BrowserNavigateTool) Call(ctx context.Context, input string) (string, error) {
	url := resolveURL(input)
	if url == "" {
		// Fallback: try unwrapped raw
		url = unwrapInput(input)
	}
	if url == "" {
		return "", fmt.Errorf("browser_navigate: url 参数不能为空")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_navigate: 启动浏览器失败: %w", err)
	}

	logging.L().Info("browser_navigate_tool", "raw_input", input, "resolved_url", url)

	page, err := t.mgr.NavigateExisting(url)
	if err != nil {
		return "", fmt.Errorf("browser_navigate: 导航失败: %w", err)
	}

	title, _ := page.Title()
	currentURL := page.URL()

	result := map[string]interface{}{
		"status": "navigated",
		"url":    currentURL,
		"title":  title,
	}

	if t.mgr.IsLoginRequired() {
		logging.L().Info("browser_navigate_login_detected",
			"url", url,
			"login_url", t.mgr.GetLoginURL(),
		)
		// Wait for user login
		if err := t.mgr.WaitForLogin(); err != nil {
			result["status"] = "login_failed"
			result["error"] = err.Error()
			b, _ := json.Marshal(result)
			return string(b), nil
		}
		result["status"] = "login_complete"
		// Refresh title after login
		title, _ = page.Title()
		result["title"] = title
		result["url"] = page.URL()
	}

	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserGetContentTool
// ==============================

// BrowserGetContentTool extracts the rendered HTML content of the current page.
// By default it returns the fully rendered DOM HTML (after JS execution),
// which gives the LLM complete structural understanding of what the user sees.
type BrowserGetContentTool struct {
	mgr *BrowserManager
}

func NewBrowserGetContentTool(mgr *BrowserManager) *BrowserGetContentTool {
	return &BrowserGetContentTool{mgr: mgr}
}

func (t *BrowserGetContentTool) Name() string { return "browser_get_content" }

func (t *BrowserGetContentTool) Description() string {
	return `获取当前浏览器页面的渲染后内容。这是 SYHA 理解网页的**主要方式**。

参数 JSON 支持的 format 选项：
  - {"format": "html"}  【默认】渲染后的 DOM HTML 源代码（清洗过的，含完整元素结构和文本）
                        这就是用户眼前看到的网页内容，包含所有元素的层级关系和属性
  - {"format": "text"}  纯文本（innerText），适合快速浏览页面文字
  - {"format": "elements"} 可交互元素列表（链接、按钮、输入框等）

建议工作流：先用 format=html 理解页面整体布局和内容，找到目标元素，
再用 browser_click / browser_type 等工具执行操作。

注意：绝不依赖截图来理解页面内容。始终通过此工具获取渲染后的 HTML 源代码。`
}

func (t *BrowserGetContentTool) Call(ctx context.Context, input string) (string, error) {
	norm := unwrapInput(input)
	var params struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		params.Format = resolveParam(input, "format")
	}
	if params.Format == "" {
		params.Format = "html"
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_get_content: 启动浏览器失败: %w", err)
	}

	switch params.Format {
	case "text":
		title, content, err := t.mgr.GetTextContent()
		if err != nil {
			return "", fmt.Errorf("browser_get_content: 获取文本内容失败: %w", err)
		}
		if len(content) > 15000 {
			content = content[:15000] + "\n\n[... 内容过长，已截断。可滚动页面后再次获取 ...]"
		}
		result := map[string]interface{}{
			"title":   title,
			"content": content,
			"format":  "text",
		}
		b, _ := json.Marshal(result)
		return string(b), nil

	case "elements":
		elements, err := t.mgr.GetInteractiveElements()
		if err != nil {
			return "", fmt.Errorf("browser_get_content: 获取元素失败: %w", err)
		}
		return elements, nil

	default: // "html" — primary format for page understanding
		title, html, err := t.mgr.GetRenderedHTML()
		if err != nil {
			return "", fmt.Errorf("browser_get_content: 获取渲染HTML失败: %w", err)
		}
		result := map[string]interface{}{
			"title": title,
			"html":  html,
			"format": "html",
			"note":  prompts.MustLoad("browser_snapshot_note.md"),
		}
		b, _ := json.Marshal(result)
		return string(b), nil
	}
}

// ==============================
//  BrowserGetElementsTool
// ==============================

// BrowserGetElementsTool returns interactive elements on the current page.
type BrowserGetElementsTool struct {
	mgr *BrowserManager
}

func NewBrowserGetElementsTool(mgr *BrowserManager) *BrowserGetElementsTool {
	return &BrowserGetElementsTool{mgr: mgr}
}

func (t *BrowserGetElementsTool) Name() string { return "browser_get_elements" }

func (t *BrowserGetElementsTool) Description() string {
	return `获取当前页面所有可交互元素（按钮、链接、输入框等）的列表，包含元素的文本、类型、选择器等。
用于帮助找到要点击或输入的目标元素。
参数 JSON: {} (无参数)

💡 搜索场景提示：
  在搜索框中输入文字后，页面可能实时出现搜索建议下拉框（suggestions/dropdown）。
  调用此工具可以检测是否有建议项出现，如有可直接用 browser_click 点击目标建议项，
  无需手动输入完整文字。注意下拉建议的选择器通常是 li[role="option"] 或 .suggestion-item。
`
}

func (t *BrowserGetElementsTool) Call(ctx context.Context, input string) (string, error) {
	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_get_elements: 启动浏览器失败: %w", err)
	}

	// GetInteractiveElements ignores input; all params come from the page DOM
	_ = unwrapInput(input)

	elements, err := t.mgr.GetInteractiveElements()
	if err != nil {
		return "", fmt.Errorf("browser_get_elements: 获取元素失败: %w", err)
	}
	return elements, nil
}

// ==============================
//  BrowserClickTool
// ==============================

// BrowserClickTool clicks an element on the page.
type BrowserClickTool struct {
	mgr *BrowserManager
}

func NewBrowserClickTool(mgr *BrowserManager) *BrowserClickTool {
	return &BrowserClickTool{mgr: mgr}
}

func (t *BrowserClickTool) Name() string { return "browser_click" }

func (t *BrowserClickTool) Description() string {
	return `点击页面上的元素。
参数 JSON: {"selector": "#submit-btn"} 或 {"selector": "button.login-btn"}
支持的选择器类型：
  - CSS 选择器：#id, .class, tag
  - 文本选择器：text=按钮文字
  - XPath：xpath=//button[1]

点击成功后返回目标元素的文本和当前页面标题。
建议点击后调用 browser_get_content 获取更新后的页面 HTML 确认结果。

🚫 重要：涉及文件上传时，严禁用 browser_click 点击"上传"/"选择文件"等按钮！
  点击这类按钮会触发操作系统级文件选择窗口（无法通过代码控制），应使用 browser_upload：
  - 第一步：browser_upload({"selector": "#file-input", "file_path": "e:/path/file.pptx"})
  - 第二步：browser_click({"selector": "text=提交"})  或  browser_click({"selector": "text=开始上传"})
  禁止：browser_click({"selector": "text=上传"}) ← 这会弹出系统文件对话框！
`
}

func (t *BrowserClickTool) Call(ctx context.Context, input string) (string, error) {
	selector := resolveSelector(input)
	if selector == "" {
		return "", fmt.Errorf("browser_click: selector 参数不能为空，请传入 {\"selector\": \"#your-element\"} 或直接传入选择器字符串如 '#submit-btn'")
	}

	// Programmatic guard: reject clicks on upload-related UI elements.
	// The LLM may ignore the description warning, so we enforce this here.
	if isUploadTriggerSelector(selector) {
		logging.L().Warn("browser_click_blocked_upload_trigger",
			"raw_input", input,
			"resolved_selector", selector,
		)
		return "", fmt.Errorf(
			"browser_click: 禁止点击文件上传相关按钮/菜单（selector 包含上传关键词）。\n"+
				"点击这类元素会触发操作系统级文件选择弹窗，无法通过程序控制。\n"+
				"请改用 browser_upload 工具直接操作 <input type=\"file\"> 元素：\n"+
				"  第一步: browser_upload({\"selector\": \"#file-input\", \"file_path\": \"e:/path/file.pptx\"})\n"+
		"  第二步: browser_click({\"selector\": \"text=提交\"}) 点击提交按钮完成实际上传\n"+
		"",
		)
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_click: 启动浏览器失败: %w", err)
	}

	// 🔧 运行时检测：如果页面处于上传上下文（有 file input / upload container），
	// 且 selector 是按钮类（button.ant-btn 等），额外阻止点击避免触发 OS 文件对话框
	if !isUploadTriggerSelector(selector) && (strings.Contains(selector, "button") || strings.Contains(selector, "ant-btn") || strings.Contains(selector, "el-")) {
		if t.isPageInUploadContext() {
			logging.L().Warn("browser_click_blocked_upload_context",
				"raw_input", input,
				"resolved_selector", selector,
				"reason", "page_in_upload_context",
			)
			return "", fmt.Errorf(
				"browser_click: 当前页面处于文件上传上下文，点击按钮 (%s) 可能触发操作系统级文件选择弹窗。\n"+
					"请使用 browser_exec_js 查找页面中的 <input type=\"file\"> 元素，然后用 browser_upload 直接操作它。",
				selector,
			)
		}
	}

	logging.L().Info("browser_click_tool", "raw_input", input, "resolved_selector", selector)

	if err := t.mgr.Click(selector); err != nil {
		logging.L().Error("browser_click_failed", "selector", selector, "error", err)
		return "", fmt.Errorf("browser_click: 点击失败: %w", err)
	}

	title, _ := t.mgr.GetPageTitle()
	url, _ := t.mgr.GetPageURL()

	logging.L().Info("browser_click_success", "selector", selector, "title", title, "url", url)

	result := map[string]interface{}{
		"status":   "clicked",
		"selector": selector,
		"title":    title,
		"url":      url,
	}

	// Check if navigation happened (new login page)
	if t.mgr.IsLoginRequired() {
		result["status"] = "login_required"
		result["login_url"] = t.mgr.GetLoginURL()
	}

	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserTypeTool
// ==============================

// BrowserTypeTool types text into an input field.
type BrowserTypeTool struct {
	mgr *BrowserManager
}

func NewBrowserTypeTool(mgr *BrowserManager) *BrowserTypeTool {
	return &BrowserTypeTool{mgr: mgr}
}

func (t *BrowserTypeTool) Name() string { return "browser_type" }

func (t *BrowserTypeTool) Description() string {
	return `在输入框中输入文本。支持文本输入框、搜索框、文本域等。
参数 JSON: {"selector": "#search-input", "text": "要输入的内容"}
输入前会自动清空输入框中的现有内容。

⚠️ 重要经验 — 搜索场景：
  输入文字 ≠ 搜索完成！输入后必须执行以下步骤之一来触发搜索：
  1. 按 Enter 提交：browser_press_key({"key": "Enter", "selector": "#search-input"})
     这是最常见、最可靠的搜索触发方式
  2. 点击搜索按钮：browser_click 点击页面上的搜索/提交按钮
  3. 点击下拉建议：输入后页面可能出现搜索建议下拉框，
     先用 browser_get_elements 检查，再用 browser_click 点击目标建议项
     
⚠️ 不要在输入后就认为搜索已完成——务必紧跟上述操作之一。

注意：绝不在此工具中输入密码、银行卡号等敏感信息。如果网站要求登录，使用 browser_request_login。
`
}

func (t *BrowserTypeTool) Call(ctx context.Context, input string) (string, error) {
	norm := unwrapInput(input)
	var params struct {
		Selector string `json:"selector"`
		Text     string `json:"text"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		// norm might be bare text; try to parse as {"input":"..."}
		params.Text = resolveParam(input, "text")
		params.Selector = resolveParam(input, "selector")
	}
	if params.Selector == "" {
		params.Selector = resolveSelector(input)
	}
	if params.Text == "" {
		params.Text = resolveParam(input, "text")
	}
	if params.Selector == "" || params.Text == "" {
		return "", fmt.Errorf("browser_type: selector 和 text 参数不能为空，请传入 {\"selector\": \"#input\", \"text\": \"内容\"}")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_type: 启动浏览器失败: %w", err)
	}

	logging.L().Info("browser_type_tool", "raw_input", input, "resolved_selector", params.Selector, "text_len", len(params.Text))

	if err := t.mgr.Type(params.Selector, params.Text); err != nil {
		logging.L().Error("browser_type_failed", "selector", params.Selector, "error", err)
		return "", fmt.Errorf("browser_type: 输入失败: %w", err)
	}

	result := map[string]interface{}{
		"status":   "typed",
		"selector": params.Selector,
		"text_len": len(params.Text),
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserUploadTool — uploads files via <input type="file">
// ==============================

// BrowserUploadTool sets files on a file input element using Playwright's
// SetInputFiles, which is the correct API for file uploads in the browser.
// browser_type CANNOT handle <input type="file"> — use this tool instead.
type BrowserUploadTool struct {
	mgr *BrowserManager
}

func NewBrowserUploadTool(mgr *BrowserManager) *BrowserUploadTool {
	return &BrowserUploadTool{mgr: mgr}
}

func (t *BrowserUploadTool) Name() string { return "browser_upload" }

func (t *BrowserUploadTool) Description() string {
	return `上传文件到页面中的文件选择框（<input type="file">）。
参数 JSON: {"selector": "#file-input", "file_path": "e:/path/to/file.pdf"}

⚠️ 重要说明：
- 这是专门用于文件上传的工具，不要用 browser_type 或 browser_click 来处理文件选择！
- browser_type 对 <input type="file"> 无效（Playwright 会报错：Input of type "file" cannot be filled）
- browser_click 点击"上传"/"选择文件"按钮会触发操作系统级文件选择弹窗，无法控制！
- selector 指向文件上传的 input 元素（可以是 CSS 选择器或 XPath）
- file_path 是本地磁盘上文件的绝对路径（Windows 格式如 e:/tt/file.pptx 或 e:\\tt\\file.pptx）
- 如果文件 input 被隐藏（常见于自定义 UI），本工具会绕过可见性检查强制设置文件
- 上传后，通常需要点击页面上的"提交"/"确认"/"开始上传"按钮来完成实际上传
`
}

func (t *BrowserUploadTool) Call(ctx context.Context, input string) (string, error) {
	t0 := time.Now()
	norm := unwrapInput(input)
	var params struct {
		Selector string `json:"selector"`
		FilePath string `json:"file_path"`
	}
	parseErr := json.Unmarshal([]byte(norm), &params)
	if parseErr != nil {
		// fallback: resolve from raw input
		params.Selector = resolveParam(input, "selector")
		if params.Selector == "" {
			params.Selector = resolveSelector(input)
		}
		params.FilePath = resolveParam(input, "file_path")

		// LLM may produce JSON with literal " chars inside file_path values,
		// which breaks standard JSON parsing. Try regex extraction as last resort.
		if params.FilePath == "" {
			params.FilePath = extractFilePathFromBrokenJSON(norm)
		}
	}
	if params.Selector == "" || params.FilePath == "" {
		return "", fmt.Errorf("browser_upload: selector 和 file_path 参数不能为空，请传入 {\"selector\": \"#file-input\", \"file_path\": \"e:/path/to/file\"}")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_upload: 启动浏览器失败: %w", err)
	}

	t1 := time.Now()
	logging.L().Info("perf_browser_upload_tool_before",
		"timestamp_unix_ms", t1.UnixMilli(),
		"raw_input_len", len(input),
		"json_parse_ok", parseErr == nil,
		"resolved_selector", params.Selector,
		"file_path", params.FilePath,
		"param_resolve_elapsed_us", t1.Sub(t0).Microseconds(),
	)

	if err := t.mgr.UploadFile(params.Selector, params.FilePath); err != nil {
		dur := time.Since(t1).Milliseconds()
		logging.L().Error("perf_browser_upload_tool_failed",
			"selector", params.Selector,
			"file_path", params.FilePath,
			"total_elapsed_ms", dur,
			"error", err,
		)
		return "", fmt.Errorf("browser_upload: 上传失败: %w", err)
	}

	durTotal := time.Since(t0).Milliseconds()
	result := map[string]interface{}{
		"status":    "uploaded",
		"selector":  params.Selector,
		"file_path": params.FilePath,
	}
	b, _ := json.Marshal(result)
	resultStr := string(b)

	logging.L().Info("perf_browser_upload_tool_done",
		"total_elapsed_ms", durTotal,
		"result", resultStr,
	)
	return resultStr, nil
}

// ==============================
//  BrowserScrollTool
// ==============================

// BrowserScrollTool scrolls the page.
type BrowserScrollTool struct {
	mgr *BrowserManager
}

func NewBrowserScrollTool(mgr *BrowserManager) *BrowserScrollTool {
	return &BrowserScrollTool{mgr: mgr}
}

func (t *BrowserScrollTool) Name() string { return "browser_scroll" }

func (t *BrowserScrollTool) Description() string {
	return `滚动当前页面。
参数 JSON:
  - {"direction": "down", "amount": 500}  向下滚动 500 像素
  - {"direction": "up", "amount": 300}    向上滚动 300 像素
  - {"direction": "bottom"}               滚动到页面底部
  - {"direction": "top"}                  滚动到页面顶部
`
}

func (t *BrowserScrollTool) Call(ctx context.Context, input string) (string, error) {
	norm := unwrapInput(input)
	var params struct {
		Direction string `json:"direction"`
		Amount    int    `json:"amount"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		params.Direction = resolveParam(input, "direction")
		if params.Direction == "" {
			params.Direction = "down"
		}
	}
	if params.Direction == "" {
		params.Direction = "down"
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_scroll: 启动浏览器失败: %w", err)
	}

	if err := t.mgr.Scroll(params.Direction, params.Amount); err != nil {
		return "", fmt.Errorf("browser_scroll: 滚动失败: %w", err)
	}

	result := map[string]interface{}{
		"status":    "scrolled",
		"direction": params.Direction,
		"amount":    params.Amount,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserScreenshotTool
// ==============================

// BrowserScreenshotTool takes a screenshot of the current page.
type BrowserScreenshotTool struct {
	mgr *BrowserManager
}

func NewBrowserScreenshotTool(mgr *BrowserManager) *BrowserScreenshotTool {
	return &BrowserScreenshotTool{mgr: mgr}
}

func (t *BrowserScreenshotTool) Name() string { return "browser_screenshot" }

func (t *BrowserScreenshotTool) Description() string {
	return `对当前浏览器页面截图，返回 base64 编码的 PNG 图片数据。
参数 JSON: {} (无参数)

⚠️ 重要：此工具仅供用户查看/调试使用。SYHA **绝不**依赖截图来理解页面内容。
理解页面内容请使用 browser_get_content（默认 format=html 获取渲染后 HTML 源代码）。
截图数据可能很大，请仅在用户明确要求时使用。
`
}

func (t *BrowserScreenshotTool) Call(ctx context.Context, input string) (string, error) {
	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_screenshot: 启动浏览器失败: %w", err)
	}

	b64, err := t.mgr.Screenshot()
	if err != nil {
		return "", fmt.Errorf("browser_screenshot: 截图失败: %w", err)
	}

	// Return metadata + truncated base64 (LLM doesn't need full image data)
	title, _ := t.mgr.GetPageTitle()
	result := map[string]interface{}{
		"status":     "screenshot_taken",
		"title":      title,
		"image_type": "png",
		"image_b64":  b64[:min(len(b64), 200)] + "...",
		"note":       "截图已生成（base64 数据已截断显示），可用于描述当前页面的视觉状态",
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserExecJSTool
// ==============================

// BrowserExecJSTool executes JavaScript on the page.
type BrowserExecJSTool struct {
	mgr *BrowserManager
}

func NewBrowserExecJSTool(mgr *BrowserManager) *BrowserExecJSTool {
	return &BrowserExecJSTool{mgr: mgr}
}

func (t *BrowserExecJSTool) Name() string { return "browser_exec_js" }

func (t *BrowserExecJSTool) Description() string {
	return `在当前页面上执行 JavaScript 代码并返回结果。
参数 JSON: {"code": "document.title"}
常用场景：
  - 提取页面特定数据
  - 模拟用户交互（如点击不可见元素）
  - 获取 DOM 元素的属性值
  - 修改页面状态
`
}

func (t *BrowserExecJSTool) Call(ctx context.Context, input string) (string, error) {
	t0 := time.Now()
	norm := unwrapInput(input)
	var params struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		params.Code = resolveParam(input, "code")
	}
	if params.Code == "" {
		return "", fmt.Errorf("browser_exec_js: code 参数不能为空")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_exec_js: 启动浏览器失败: %w", err)
	}

	// 🔍 埋点：检测是否是上传验证相关的 JS
	isUploadVerify := strings.Contains(params.Code, "upload") ||
		strings.Contains(params.Code, "file") ||
		strings.Contains(params.Code, "files") ||
		strings.Contains(params.Code, "附件") ||
		strings.Contains(params.Code, "querySelectorAll")

	logging.L().Info("perf_browser_exec_js_before",
		"timestamp_unix_ms", t0.UnixMilli(),
		"code_len", len(params.Code),
		"is_upload_verify", isUploadVerify,
		"code_preview", truncateForLog(params.Code, 200),
	)

	result, err := t.mgr.ExecuteJS(params.Code)
	durTotal := time.Since(t0).Milliseconds()
	if err != nil {
		logging.L().Error("perf_browser_exec_js_failed",
			"code_preview", truncateForLog(params.Code, 200),
			"elapsed_ms", durTotal,
			"error", err,
		)
		return "", fmt.Errorf("browser_exec_js: 执行失败: %w", err)
	}

	resultStr := fmt.Sprintf("%v", result)
	out := map[string]interface{}{
		"status": "executed",
		"result": resultStr,
	}
	b, _ := json.Marshal(out)
	finalResult := string(b)

	logging.L().Info("perf_browser_exec_js_done",
		"elapsed_ms", durTotal,
		"result", resultStr,
		"is_upload_verify", isUploadVerify,
	)
	return finalResult, nil
}

// ==============================
//  BrowserWaitTool
// ==============================

// BrowserWaitTool waits for a condition on the page.
type BrowserWaitTool struct {
	mgr *BrowserManager
}

func NewBrowserWaitTool(mgr *BrowserManager) *BrowserWaitTool {
	return &BrowserWaitTool{mgr: mgr}
}

func (t *BrowserWaitTool) Name() string { return "browser_wait" }

func (t *BrowserWaitTool) Description() string {
	return `等待页面上的某个元素出现。
参数 JSON: {"selector": ".search-results"} 或 {"selector": "#loading:visible"}
在动态加载的页面（SPA）中特别有用，确保目标元素已加载完成再进行操作。
`
}

func (t *BrowserWaitTool) Call(ctx context.Context, input string) (string, error) {
	selector := resolveSelector(input)
	if selector == "" {
		return "", fmt.Errorf("browser_wait: selector 参数不能为空")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_wait: 启动浏览器失败: %w", err)
	}

	logging.L().Info("browser_wait_tool", "raw_input", input, "resolved_selector", selector)

	if err := t.mgr.WaitForSelector(selector); err != nil {
		return "", fmt.Errorf("browser_wait: 等待超时: %w", err)
	}

	result := map[string]interface{}{
		"status":   "element_visible",
		"selector": selector,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserRequestLoginTool
// ==============================

// BrowserRequestLoginTool triggers a manual login process for the user.
type BrowserRequestLoginTool struct {
	mgr *BrowserManager
}

func NewBrowserRequestLoginTool(mgr *BrowserManager) *BrowserRequestLoginTool {
	return &BrowserRequestLoginTool{mgr: mgr}
}

func (t *BrowserRequestLoginTool) Name() string { return "browser_request_login" }

func (t *BrowserRequestLoginTool) Description() string {
	return `请求用户在当前浏览器页面中手动完成登录。
当网站需要登录才能继续操作时调用此工具。
参数 JSON: {"url": "https://example.com/login"}
调用后，系统会暂停执行并等待用户在浏览器中完成登录。用户登录完成后点击确认，系统会继续执行后续操作。
`
}

func (t *BrowserRequestLoginTool) Call(ctx context.Context, input string) (string, error) {
	norm := unwrapInput(input)
	var params struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		params.URL = resolveURL(input)
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_request_login: 启动浏览器失败: %w", err)
	}

	// If a URL is provided and different from current page, navigate to it
	if params.URL != "" {
		// Check current URL
		currentURL, _ := t.mgr.GetPageURL()
		if !strings.Contains(currentURL, params.URL) {
			t.mgr.NavigateExisting(params.URL)
		}
	}

	// Manually set login required state
	t.mgr.loginMu.Lock()
	t.mgr.loginRequired = true
	t.mgr.loginURL = params.URL
	t.mgr.loginConfirm = make(chan bool, 1)
	t.mgr.loginMu.Unlock()

	logging.L().Info("browser_request_login_triggered", "url", params.URL)

	result := map[string]interface{}{
		"status":  "waiting_for_login",
		"url":     params.URL,
		"message": "请在浏览器中完成登录操作，完成后点击确认按钮",
	}

	// Wait for user login
	if err := t.mgr.WaitForLogin(); err != nil {
		result["status"] = "login_failed"
		result["error"] = err.Error()
		b, _ := json.Marshal(result)
		return string(b), nil
	}

	title, _ := t.mgr.GetPageTitle()
	url, _ := t.mgr.GetPageURL()
	result["status"] = "login_complete"
	result["title"] = title
	result["url"] = url

	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserSelectTool
// ==============================

// BrowserSelectTool selects an option in a <select> dropdown.
type BrowserSelectTool struct {
	mgr *BrowserManager
}

func NewBrowserSelectTool(mgr *BrowserManager) *BrowserSelectTool {
	return &BrowserSelectTool{mgr: mgr}
}

func (t *BrowserSelectTool) Name() string { return "browser_select" }

func (t *BrowserSelectTool) Description() string {
	return `在下拉选择框（<select>）中选择一个选项。
参数 JSON: {"selector": "#country-select", "value": "CN"} 或 {"selector": "select.city", "value": "北京"}
value 支持：
  - option 的 value 属性值："CN"
  - option 的显示文本："北京"
  - 索引号（字符串）："0" 表示第一个选项

建议先用 browser_get_elements 查看 select 元素的 options 列表，找到正确的 value 或 label。
`
}

func (t *BrowserSelectTool) Call(ctx context.Context, input string) (string, error) {
	norm := unwrapInput(input)
	var params struct {
		Selector string `json:"selector"`
		Value    string `json:"value"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		params.Selector = resolveParam(input, "selector")
		params.Value = resolveParam(input, "value")
	}
	if params.Selector == "" {
		params.Selector = resolveSelector(input)
	}
	if params.Value == "" {
		params.Value = resolveParam(input, "value")
	}
	if params.Selector == "" || params.Value == "" {
		return "", fmt.Errorf("browser_select: selector 和 value 参数不能为空")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_select: 启动浏览器失败: %w", err)
	}

	logging.L().Info("browser_select_tool", "raw_input", input, "selector", params.Selector, "value", params.Value)

	if err := t.mgr.SelectOption(params.Selector, params.Value); err != nil {
		logging.L().Error("browser_select_failed", "selector", params.Selector, "value", params.Value, "error", err)
		return "", fmt.Errorf("browser_select: 选择失败: %w", err)
	}

	result := map[string]interface{}{
		"status":   "selected",
		"selector": params.Selector,
		"value":    params.Value,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserHoverTool
// ==============================

// BrowserHoverTool hovers the mouse over an element (useful for tooltips, dropdown menus).
type BrowserHoverTool struct {
	mgr *BrowserManager
}

func NewBrowserHoverTool(mgr *BrowserManager) *BrowserHoverTool {
	return &BrowserHoverTool{mgr: mgr}
}

func (t *BrowserHoverTool) Name() string { return "browser_hover" }

func (t *BrowserHoverTool) Description() string {
	return `将鼠标悬停在页面元素上。常用于触发 tooltip、展开下拉菜单、显示隐藏内容。
参数 JSON: {"selector": "#menu-item"} 或 {"selector": ".dropdown-trigger"}
`
}

func (t *BrowserHoverTool) Call(ctx context.Context, input string) (string, error) {
	selector := resolveSelector(input)
	if selector == "" {
		return "", fmt.Errorf("browser_hover: selector 参数不能为空")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_hover: 启动浏览器失败: %w", err)
	}

	if err := t.mgr.Hover(selector); err != nil {
		return "", fmt.Errorf("browser_hover: 悬停失败: %w", err)
	}

	result := map[string]interface{}{
		"status":   "hovered",
		"selector": selector,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserPressKeyTool
// ==============================

// BrowserPressKeyTool presses a keyboard key.
type BrowserPressKeyTool struct {
	mgr *BrowserManager
}

func NewBrowserPressKeyTool(mgr *BrowserManager) *BrowserPressKeyTool {
	return &BrowserPressKeyTool{mgr: mgr}
}

func (t *BrowserPressKeyTool) Name() string { return "browser_press_key" }

func (t *BrowserPressKeyTool) Description() string {
	return `模拟键盘按键。支持两种模式：

1. 全局按键：只指定 key
   参数 JSON: {"key": "Enter"}  或 {"key": "Escape"}  或 {"key": "Tab"}
   常用键：Enter, Escape, Tab, ArrowDown, ArrowUp, ArrowLeft, ArrowRight,
          Backspace, Delete, PageDown, PageUp, Home, End, F5, Shift+Tab

2. 在指定元素上按键（如输入框内按 Enter 提交搜索）：
   参数 JSON: {"key": "Enter", "selector": "#search-input"}

⚠️ 关键经验：搜索提交 = browser_type + browser_press_key
   输入搜索文字后，此工具是按 Enter 提交搜索的标准方式。
   浏览器不会因为你输入了文字就自动搜索——必须按 Enter 或点击按钮。
   建议用法：browser_type → browser_press_key({"key": "Enter", "selector": "#相同输入框"})
`
}

func (t *BrowserPressKeyTool) Call(ctx context.Context, input string) (string, error) {
	norm := unwrapInput(input)
	var params struct {
		Key      string `json:"key"`
		Selector string `json:"selector"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		params.Key = resolveParam(input, "key")
		params.Selector = resolveParam(input, "selector")
	}
	if params.Key == "" {
		params.Key = resolveParam(input, "key")
	}
	if params.Key == "" {
		return "", fmt.Errorf("browser_press_key: key 参数不能为空")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_press_key: 启动浏览器失败: %w", err)
	}

	var err error
	if params.Selector != "" {
		err = t.mgr.PressKeyOnElement(params.Selector, params.Key)
	} else {
		err = t.mgr.PressKey(params.Key)
	}
	if err != nil {
		return "", fmt.Errorf("browser_press_key: 按键失败: %w", err)
	}

	result := map[string]interface{}{
		"status": "pressed",
		"key":    params.Key,
	}
	if params.Selector != "" {
		result["selector"] = params.Selector
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserCheckTool
// ==============================

// BrowserCheckTool checks or unchecks a checkbox/radio.
type BrowserCheckTool struct {
	mgr *BrowserManager
}

func NewBrowserCheckTool(mgr *BrowserManager) *BrowserCheckTool {
	return &BrowserCheckTool{mgr: mgr}
}

func (t *BrowserCheckTool) Name() string { return "browser_check" }

func (t *BrowserCheckTool) Description() string {
	return `勾选或取消勾选复选框/单选框。
参数 JSON:
  - {"selector": "#agree-checkbox", "action": "check"}    勾选
  - {"selector": "#subscribe", "action": "uncheck"}        取消勾选
默认 action 为 "check"。
`
}

func (t *BrowserCheckTool) Call(ctx context.Context, input string) (string, error) {
	norm := unwrapInput(input)
	var params struct {
		Selector string `json:"selector"`
		Action   string `json:"action"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		params.Selector = resolveParam(input, "selector")
		params.Action = resolveParam(input, "action")
	}
	if params.Selector == "" {
		params.Selector = resolveSelector(input)
	}
	if params.Action == "" {
		params.Action = "check"
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_check: 启动浏览器失败: %w", err)
	}

	var err error
	switch params.Action {
	case "uncheck":
		err = t.mgr.Uncheck(params.Selector)
	default:
		err = t.mgr.Check(params.Selector)
	}
	if err != nil {
		return "", fmt.Errorf("browser_check: 操作失败: %w", err)
	}

	result := map[string]interface{}{
		"status":   params.Action + "ed",
		"selector": params.Selector,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserDoubleClickTool
// ==============================

// BrowserDoubleClickTool double-clicks an element.
type BrowserDoubleClickTool struct {
	mgr *BrowserManager
}

func NewBrowserDoubleClickTool(mgr *BrowserManager) *BrowserDoubleClickTool {
	return &BrowserDoubleClickTool{mgr: mgr}
}

func (t *BrowserDoubleClickTool) Name() string { return "browser_double_click" }

func (t *BrowserDoubleClickTool) Description() string {
	return `双击页面上的元素。
参数 JSON: {"selector": "#editable-cell"} 或 {"selector": ".row-item"}
常用于：编辑表格单元格、选中文本、触发双击事件。
`
}

func (t *BrowserDoubleClickTool) Call(ctx context.Context, input string) (string, error) {
	selector := resolveSelector(input)
	if selector == "" {
		return "", fmt.Errorf("browser_double_click: selector 参数不能为空")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_double_click: 启动浏览器失败: %w", err)
	}

	if err := t.mgr.DoubleClick(selector); err != nil {
		return "", fmt.Errorf("browser_double_click: 双击失败: %w", err)
	}

	title, _ := t.mgr.GetPageTitle()
	result := map[string]interface{}{
		"status":   "double_clicked",
		"selector": selector,
		"title":    title,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserNavigationTool
// ==============================

// BrowserNavigationTool performs browser-level navigation (back, forward, reload).
type BrowserNavigationTool struct {
	mgr *BrowserManager
}

func NewBrowserNavigationTool(mgr *BrowserManager) *BrowserNavigationTool {
	return &BrowserNavigationTool{mgr: mgr}
}

func (t *BrowserNavigationTool) Name() string { return "browser_nav" }

func (t *BrowserNavigationTool) Description() string {
	return `浏览器页面导航控制。
参数 JSON:
  - {"action": "back"}      返回上一页
  - {"action": "forward"}   前进到下一页
  - {"action": "reload"}    刷新当前页面
`
}

func (t *BrowserNavigationTool) Call(ctx context.Context, input string) (string, error) {
	norm := unwrapInput(input)
	var params struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		params.Action = resolveParam(input, "action")
	}
	if params.Action == "" {
		return "", fmt.Errorf("browser_nav: action 参数不能为空 (back/forward/reload)")
	}

	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_nav: 启动浏览器失败: %w", err)
	}

	var err error
	switch params.Action {
	case "back":
		err = t.mgr.GoBack()
	case "forward":
		err = t.mgr.GoForward()
	case "reload":
		err = t.mgr.Reload()
	default:
		return "", fmt.Errorf("browser_nav: 未知操作 '%s'，支持: back, forward, reload", params.Action)
	}
	if err != nil {
		return "", fmt.Errorf("browser_nav: %s 失败: %w", params.Action, err)
	}

	title, _ := t.mgr.GetPageTitle()
	url, _ := t.mgr.GetPageURL()
	result := map[string]interface{}{
		"status": params.Action + "_done",
		"title":  title,
		"url":    url,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserListTabsTool — 列出所有打开的标签页
// ==============================

// BrowserListTabsTool lists all open tabs in the browser.
type BrowserListTabsTool struct {
	mgr *BrowserManager
}

func NewBrowserListTabsTool(mgr *BrowserManager) *BrowserListTabsTool {
	return &BrowserListTabsTool{mgr: mgr}
}

func (t *BrowserListTabsTool) Name() string { return "browser_list_tabs" }

func (t *BrowserListTabsTool) Description() string {
	return `列出浏览器中所有打开的标签页（tabs）信息。
参数 JSON: {} (无参数)
返回每个标签页的：序号、标题、URL、是否为当前活动标签。

⚠️ 当用户提到浏览器任务时，应首先调用此工具查看所有标签页，
因为用户可能想操作的不是当前活动的标签页，而是其他已打开的标签页。
例如用户说"在邮箱页面查邮件"，你需要先确认哪个tab是邮箱页面。`
}

func (t *BrowserListTabsTool) Call(ctx context.Context, input string) (string, error) {
	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_list_tabs: 启动浏览器失败: %w", err)
	}

	tabs, err := t.mgr.ListTabs()
	if err != nil {
		return "", fmt.Errorf("browser_list_tabs: %w", err)
	}

	result := map[string]interface{}{
		"total_tabs": len(tabs),
		"tabs":       tabs,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserSwitchTabTool — 切换到指定标签页
// ==============================

// BrowserSwitchTabTool switches to a tab by its 1-based index.
type BrowserSwitchTabTool struct {
	mgr *BrowserManager
}

func NewBrowserSwitchTabTool(mgr *BrowserManager) *BrowserSwitchTabTool {
	return &BrowserSwitchTabTool{mgr: mgr}
}

func (t *BrowserSwitchTabTool) Name() string { return "browser_switch_tab" }

func (t *BrowserSwitchTabTool) Description() string {
	return `切换到指定序号的标签页（tab）。序号来自 browser_list_tabs 的返回结果（从1开始）。

参数 JSON: {"index": 2}  — 切换到第2个标签页

使用场景：
  1. 先调用 browser_list_tabs 查看所有打开的标签页
  2. 找到你要操作的标签页序号
  3. 调用 browser_switch_tab 切换到该标签页
  4. 然后再用 browser_snapshot 查看该页面的内容

⚠️ 当用户要操作的页面已在其他tab打开时，必须使用此工具切换，
而不是用 browser_navigate 重新打开——后者会导致重新加载、登录状态丢失。`
}

func (t *BrowserSwitchTabTool) Call(ctx context.Context, input string) (string, error) {
	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_switch_tab: 启动浏览器失败: %w", err)
	}

	var params struct {
		Index int `json:"index"`
	}
	if err := json.Unmarshal([]byte(input), &params); err != nil {
		return "", fmt.Errorf("browser_switch_tab: 解析参数失败: %w", err)
	}
	if params.Index <= 0 {
		return "", fmt.Errorf("browser_switch_tab: index 必须 >= 1")
	}

	tab, err := t.mgr.SwitchTab(params.Index)
	if err != nil {
		return "", fmt.Errorf("browser_switch_tab: %w", err)
	}

	result := map[string]interface{}{
		"success":  true,
		"switched_to": tab,
	}
	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserSnapshotTool — 智能页面快照
//  一次调用获取 LLM 所需的全部页面信息，替代 browser_get_content
//  返回结构化数据：标题、URL、结构摘要、可交互元素、语义HTML
// ==============================

// BrowserSnapshotTool captures a smart structured snapshot of the current page.
type BrowserSnapshotTool struct {
	mgr *BrowserManager
}

func NewBrowserSnapshotTool(mgr *BrowserManager) *BrowserSnapshotTool {
	return &BrowserSnapshotTool{mgr: mgr}
}

func (t *BrowserSnapshotTool) Name() string { return "browser_snapshot" }

func (t *BrowserSnapshotTool) Description() string {
	return `获取当前页面的智能结构化快照。这是理解页面的**首选方式**——比 browser_get_content
更紧凑、更结构化，返回 LLM 决策所需的所有信息。

返回内容：
  - title / url：页面基本信息
  - structure：页面结构摘要（标题层级 h1/h2/h3、表单、导航项、主要链接、表格、搜索框信息）
  - elements[]：所有可交互元素的精简列表（含选择器、文本、类型、选项）
  - focused_html：视口附近的语义 HTML（约 8KB）
  - scroll_y / page_height：滚动位置

参数 JSON:
  - {"force": true}  强制重新获取（忽略缓存），用于操作后确认页面变化
  - {}  使用缓存（如果页面未变化则直接返回缓存，极快）

🚀 性能优势：快照会被缓存，同一页面的多次调用直接返回缓存（毫秒级），
  仅在页面变化时重新抓取。比 browser_get_content 快 10-100 倍。

建议工作流：
  1. browser_navigate → 2. browser_snapshot（获取页面全貌）→ 3. 根据 elements 规划操作
  4. 操作完成后 → browser_snapshot({"force": true}) 确认变化
`
}

func (t *BrowserSnapshotTool) Call(ctx context.Context, input string) (string, error) {
	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_snapshot: 启动浏览器失败: %w", err)
	}

	norm := unwrapInput(input)
	var params struct {
		Force bool `json:"force"`
	}
	json.Unmarshal([]byte(norm), &params)
	// Also check the "force" param directly
	if !params.Force {
		if resolveParam(input, "force") == "true" {
			params.Force = true
		}
	}

	snap, err := t.mgr.GetSnapshot(params.Force)
	if err != nil {
		return "", fmt.Errorf("browser_snapshot: 获取快照失败: %w", err)
	}

	b, _ := json.Marshal(snap)
	return string(b), nil
}

// ==============================
//  BrowserSequenceTool — 批量操作
//  一次调用执行多个原子操作，减少 SYHA 主进程 ↔ 浏览器子进程往返
// ==============================

// BrowserSequenceTool executes a sequence of atomic browser operations.
type BrowserSequenceTool struct {
	mgr *BrowserManager
}

func NewBrowserSequenceTool(mgr *BrowserManager) *BrowserSequenceTool {
	return &BrowserSequenceTool{mgr: mgr}
}

func (t *BrowserSequenceTool) Name() string { return "browser_sequence" }

func (t *BrowserSequenceTool) Description() string {
	return `批量执行一系列浏览器原子操作。将多个操作一次性下发给浏览器子进程，
浏览器依次执行并汇报每个操作的结果。大幅减少主进程 ↔ 浏览器通信次数。

参数 JSON: {"operations": [...]}

支持的操作类型（operations 数组中的每个元素）：
  {"action": "click",     "selector": "#btn"}                    点击元素
  {"action": "type",      "selector": "#input", "text": "hello"} 输入文本
  {"action": "press_key", "key": "Enter", "selector": "#input"}  按键（selector 可选）
  {"action": "select",    "selector": "select", "value": "选项"} 下拉选择
  {"action": "scroll",    "direction": "down", "amount": 500}    滚动页面
  {"action": "hover",     "selector": "#menu"}                   鼠标悬停
  {"action": "check",     "selector": "#cb"}                     勾选复选框
  {"action": "uncheck",   "selector": "#cb"}                     取消勾选
  {"action": "wait",      "selector": ".loaded", "timeout_ms": 5000} 等待元素
  {"action": "snapshot"}                                         在序列中捕获快照

返回：每个操作的结果（status + 关键操作的页面变更 delta）

🚀 典型搜索场景：
  browser_sequence({"operations": [
    {"action": "type", "selector": "#search", "text": "关键词"},
    {"action": "press_key", "key": "Enter", "selector": "#search"},
    {"action": "wait", "selector": ".results", "timeout_ms": 5000},
    {"action": "snapshot"}
  ]})
  → 一次调用完成：输入 → 回车搜索 → 等待结果 → 返回结果快照
`
}

func (t *BrowserSequenceTool) Call(ctx context.Context, input string) (string, error) {
	if err := t.mgr.GetLazyBrowser(ctx); err != nil {
		return "", fmt.Errorf("browser_sequence: 启动浏览器失败: %w", err)
	}

	norm := unwrapInput(input)
	var params struct {
		Operations []AtomicOp `json:"operations"`
	}
	if err := json.Unmarshal([]byte(norm), &params); err != nil {
		// Try extracting operations from a nested structure
		var wrapper struct {
			Ops json.RawMessage `json:"operations"`
		}
		if err2 := json.Unmarshal([]byte(norm), &wrapper); err2 != nil {
			return "", fmt.Errorf("browser_sequence: 无法解析 operations 参数，请传入 {\"operations\": [...]}")
		}
		if err2 := json.Unmarshal(wrapper.Ops, &params.Operations); err2 != nil {
			return "", fmt.Errorf("browser_sequence: operations 格式无效: %w", err2)
		}
	}

	if len(params.Operations) == 0 {
		return "", fmt.Errorf("browser_sequence: operations 不能为空")
	}

	logging.L().Info("browser_sequence_tool", "ops_count", len(params.Operations))

	result, err := t.mgr.ExecuteSequence(params.Operations)
	if err != nil {
		return "", fmt.Errorf("browser_sequence: 批量执行失败: %w", err)
	}

	b, _ := json.Marshal(result)
	return string(b), nil
}

// ==============================
//  BrowserTypeTextTool (enhanced)
// ==============================
// NOTE: BrowserTypeTool already exists above (line ~280). This section provides
// a more descriptive alias for the same tool to help the agent understand its
// capability better. The actual BrowserTypeTool struct and methods remain unchanged.

// ==============================
//  Input normalization — LLMs pass arguments in inconsistent formats.
//  This single function normalizes all variants to clean JSON.
// ==============================

// unwrapInput normalizes raw tool input from the LLM into clean JSON.
//
// LLMs may produce any of these formats for the SAME tool call:
//
//	1. {"selector": "#my-id"}               → standard JSON (keep)
//	2. {"input": "{\"selector\": \"#id\"}"}  → double-wrapped (extract inner)
//	3. {"input": "#my-id"}                   → wrapped raw string (unwrap)
//	4. "#my-id"                              → bare string (return as-is)
//	5. "selector=#my-id"                     → key=value text (return as-is)
//
// Returns the normalized string (either JSON or bare value).
func unwrapInput(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return raw
	}

	// If raw is already valid "real" JSON (e.g., {"selector":"..."}), return as-is.
	if raw[0] == '{' && json.Valid([]byte(raw)) {
		// Check if it's a wrapper {"input": "..."}
		var wrapper struct {
			Input string `json:"input"`
		}
		if json.Unmarshal([]byte(raw), &wrapper) == nil && wrapper.Input != "" {
			inner := strings.TrimSpace(wrapper.Input)
			// Inner might be valid JSON (double-wrapped) or a raw string
			if inner != "" && inner[0] == '{' && json.Valid([]byte(inner)) {
				return inner // double-wrapped: extract inner JSON
			}
			return inner // plain string inside wrapper
		}
		return raw // normal JSON, not a wrapper
	}

	// Bare string — return as-is (tool will try to use it directly)
	return raw
}

// resolveParam extracts a named parameter from tool input, handling all LLM formats.
// It first unwraps any {"input":"..."} wrapper, then tries JSON parse for the key,
// and falls back to using the bare string if it looks like a valid value for the key.
func resolveParam(raw, key string) string {
	norm := unwrapInput(raw)
	if norm == "" {
		return ""
	}

	// Try JSON parse first
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(norm), &m); err == nil {
		if v, ok := m[key]; ok {
			if s, ok := v.(string); ok && s != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}

	// Not valid JSON — use heuristic fallback
	switch key {
	case "selector":
		if looksLikeSelector(norm) {
			return norm
		}
	case "url":
		if strings.HasPrefix(norm, "http://") || strings.HasPrefix(norm, "https://") {
			return norm
		}
	case "code", "text", "key", "action", "format", "value", "direction":
		return norm
	}

	return ""
}

// resolveSelector is a convenience wrapper for resolveParam(raw, "selector").
func resolveSelector(raw string) string {
	return resolveParam(raw, "selector")
}

// resolveURL is a convenience wrapper for resolveParam(raw, "url").
func resolveURL(raw string) string {
	return resolveParam(raw, "url")
}

// looksLikeSelector returns true if s looks like a CSS selector.
func looksLikeSelector(s string) bool {
	if s == "" {
		return false
	}
	return s[0] == '#' || s[0] == '.' || s[0] == '[' ||
		(s[0] >= 'a' && s[0] <= 'z' && !strings.Contains(s, " ")) ||
		strings.HasPrefix(s, "xpath=") || strings.HasPrefix(s, "text=")
}

// isUploadTriggerSelector checks whether a selector targets an element that is
// likely a file-upload trigger (button, menu item, link) rather than the
// actual <input type="file">. Clicking such elements often triggers the OS
// file picker dialog, which cannot be controlled programmatically.
//
// Detects via text content keywords in CSS text= / XPath contains(text()) /
// generic text selectors.
func isUploadTriggerSelector(selector string) bool {
	lower := strings.ToLower(selector)
	// Keywords that indicate a file-upload trigger element
	keywords := []string{
		"上传", "upload",           // Chinese / English "upload"
		"选择文件", "choose file",    // "choose file"
		"选取文件", "pick file",      // "pick file"
		"本地上传", "local upload",    // "local upload"
		// Ant Design / Element UI upload button patterns
		"ant-upload", "ant-upload-btn",
		"el-upload", "el-upload__input",
		// Other common patterns
		"file-upload", "fileupload", "upload-btn", "upload-button",
		"upload-file", "file-picker", "filepicker",
		"btn-upload",
	}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// isPageInUploadContext runs a quick JS check to see if the page is in an
// upload context (has file inputs or upload progress indicators visible).
// This is used as an additional guard when clicking ambiguous buttons.
func (t *BrowserClickTool) isPageInUploadContext() bool {
	page, err := t.mgr.GetActivePage()
	if err != nil {
		return false
	}
	result, err := page.Evaluate(`(function(){
		// Check for visible file inputs or upload-related containers
		var fileInputs = document.querySelectorAll('input[type="file"]');
		var uploadContainers = document.querySelectorAll('[class*="upload"]');
		var hasUploadText = document.body && document.body.innerText && 
			(document.body.innerText.includes('上传文件') || document.body.innerText.includes('选择文件'));
		return JSON.stringify({
			file_inputs_visible: Array.from(fileInputs).some(function(el){ return el.offsetParent !== null; }),
			upload_containers_count: uploadContainers.length,
			has_upload_text: !!hasUploadText
		});
	})()`)
	if err != nil {
		return false
	}
	var ctx struct {
		FileInputsVisible    bool `json:"file_inputs_visible"`
		UploadContainersCount int `json:"upload_containers_count"`
		HasUploadText        bool `json:"has_upload_text"`
	}
	if json.Unmarshal([]byte(fmt.Sprintf("%v", result)), &ctx) == nil {
		return ctx.FileInputsVisible || ctx.UploadContainersCount > 0 || ctx.HasUploadText
	}
	return false
}

// extractFilePathFromBrokenJSON attempts to recover a file_path value from
// malformed JSON where literal " characters inside the path string have broken
// the JSON syntax. Example broken input:
//
//	{"selector": "#id", "file_path": "e:/path"with"quotes.pptx"}
//
// It uses a regex anchored to end-of-string to capture the value between
// "file_path": " and the final " before the closing }.
func extractFilePathFromBrokenJSON(raw string) string {
	// Regex: "file_path": "(...)"\s*}$ — greedy .+ with $ anchor ensures we
	// capture everything up to the last " before }, even if the path contains
	// embedded " chars that broke the JSON.
	re := regexp.MustCompile(`"file_path"\s*:\s*"(.+?)"\s*[,}]`)
	matches := re.FindStringSubmatch(raw)
	if len(matches) < 2 {
		return ""
	}

	// Remove any literal " chars that broke JSON — they are never valid
	// in Windows/Linux filenames and were injected by LLM quoting artifacts.
	cleaned := strings.ReplaceAll(matches[1], `"`, "")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return ""
	}

	logging.L().Info("browser_upload_extract_broken_json",
		"raw_len", len(raw),
		"cleaned_path", cleaned,
	)
	return cleaned
}

// ==============================
//  Helper
// ==============================

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// truncateForLog truncates a string for logging, useful for JS code previews.
func truncateForLog(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// ==============================
//  RegisterBrowserTools
// ==============================

// RegisterBrowserTools registers all browser automation tools into the given
// registry. The registry must provide a Register(tools.Tool) method.
type ToolRegistrar interface {
	Register(tool interface{ Name() string; Description() string; Call(context.Context, string) (string, error) })
}

// BrowserTools holds all the browser tools so callers can close them if needed.
type BrowserTools struct {
	Snapshot      *BrowserSnapshotTool
	Sequence      *BrowserSequenceTool
	Navigate       *BrowserNavigateTool
	GetContent     *BrowserGetContentTool
	GetElements    *BrowserGetElementsTool
	Click          *BrowserClickTool
	TypeText       *BrowserTypeTool
	Upload         *BrowserUploadTool
	Scroll         *BrowserScrollTool
	Screenshot     *BrowserScreenshotTool
	ExecJS         *BrowserExecJSTool
	Wait           *BrowserWaitTool
	RequestLogin   *BrowserRequestLoginTool
	SelectOption   *BrowserSelectTool
	Hover          *BrowserHoverTool
	PressKey       *BrowserPressKeyTool
	CheckBox       *BrowserCheckTool
	DoubleClick    *BrowserDoubleClickTool
	Navigation     *BrowserNavigationTool
	ListTabs       *BrowserListTabsTool
	SwitchTab      *BrowserSwitchTabTool
}

// NewBrowserTools creates all browser tools with the given BrowserManager.
func NewBrowserTools(mgr *BrowserManager) *BrowserTools {
	return &BrowserTools{
		Snapshot:     NewBrowserSnapshotTool(mgr),
		Sequence:     NewBrowserSequenceTool(mgr),
		Navigate:     NewBrowserNavigateTool(mgr),
		GetContent:   NewBrowserGetContentTool(mgr),
		GetElements:  NewBrowserGetElementsTool(mgr),
		Click:        NewBrowserClickTool(mgr),
		TypeText:     NewBrowserTypeTool(mgr),
		Upload:       NewBrowserUploadTool(mgr),
		Scroll:       NewBrowserScrollTool(mgr),
		Screenshot:   NewBrowserScreenshotTool(mgr),
		ExecJS:       NewBrowserExecJSTool(mgr),
		Wait:         NewBrowserWaitTool(mgr),
		RequestLogin: NewBrowserRequestLoginTool(mgr),
		SelectOption: NewBrowserSelectTool(mgr),
		Hover:        NewBrowserHoverTool(mgr),
		PressKey:     NewBrowserPressKeyTool(mgr),
		CheckBox:     NewBrowserCheckTool(mgr),
		DoubleClick:  NewBrowserDoubleClickTool(mgr),
		Navigation:   NewBrowserNavigationTool(mgr),
		ListTabs:     NewBrowserListTabsTool(mgr),
		SwitchTab:    NewBrowserSwitchTabTool(mgr),
	}
}

// All returns all tools as a slice of the Tool interface.
// Use this to register with the tool registry.
func (bt *BrowserTools) All() []interface {
	Name() string
	Description() string
	Call(context.Context, string) (string, error)
} {
	return []interface {
		Name() string
		Description() string
		Call(context.Context, string) (string, error)
	}{
		bt.Snapshot,    // 推荐首选：智能快照
		bt.Sequence,    // 批量操作
		bt.Navigate,
		bt.GetContent,
		bt.GetElements,
		bt.Click,
		bt.TypeText,
		bt.Upload, // 文件上传（仅对 <input type="file"> 有效）
		bt.Scroll,
		bt.Screenshot,
		bt.ExecJS,
		bt.Wait,
		bt.RequestLogin,
		bt.SelectOption,
		bt.Hover,
		bt.PressKey,
		bt.CheckBox,
		bt.DoubleClick,
		bt.Navigation,
		bt.ListTabs,    // 列出所有标签页
		bt.SwitchTab,   // 切换标签页
	}
}
