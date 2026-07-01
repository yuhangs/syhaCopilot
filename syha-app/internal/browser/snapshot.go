package browser

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/playwright-community/playwright-go"
	"github.com/syha/syha-app/internal/logging"
)

// =========================================================================
//  PageSnapshot — 智能页面快照系统
//  目标：一次调用获取 LLM 所需的全部页面信息，避免多次往返
//
//  架构原则：
//    - 浏览器子进程 = 无脑执行端，只负责提取数据
//    - SYHA 主进程 = 思考决策端，根据快照规划操作
// =========================================================================

// PageSnapshot 是页面状态的紧凑结构化表示。
// 包含 LLM 理解页面和规划操作所需的全部信息。
type PageSnapshot struct {
	Title     string `json:"title"`
	URL       string `json:"url"`
	Version   int    `json:"version"`   // 单调递增，用于追踪变更
	Timestamp int64  `json:"timestamp"` // Unix 毫秒

	// 页面结构摘要 — 快速定位
	Structure PageStructure `json:"structure"`

	// 可交互元素列表 — 供 LLM 选择操作目标
	Elements []SnapshotElement `json:"elements"`

	// 视口附近的语义 HTML（精简版，约 8KB）
	FocusedHTML string `json:"focused_html,omitempty"`

	// 页面状态
	ScrollY    int  `json:"scroll_y"`
	PageHeight int  `json:"page_height"`
	ReadyState string `json:"ready_state"` // "complete" | "loading" | "interactive"
}

// PageStructure 页面结构摘要 — 比原始 HTML 紧凑 100 倍
type PageStructure struct {
	Headings    []string        `json:"headings"`     // ["H1: 主标题", "H2: 章节"]
	Forms       []FormSummary   `json:"forms"`        // 表单摘要
	NavItems    []string        `json:"nav_items"`    // 导航项文本
	MainLinks   []LinkSummary   `json:"main_links"`   // 主要链接
	Tables      []TableSummary  `json:"tables"`       // 表格摘要
	SearchBoxes []SearchBoxInfo `json:"search_boxes"` // 搜索框信息
}

// FormSummary 表单摘要
type FormSummary struct {
	ID         string   `json:"id,omitempty"`
	Action     string   `json:"action,omitempty"`
	FieldCount int      `json:"field_count"`
	FieldNames []string `json:"field_names"` // 字段 name/label
}

// LinkSummary 链接摘要
type LinkSummary struct {
	Text string `json:"text"`
	Href string `json:"href,omitempty"`
}

// TableSummary 表格摘要
type TableSummary struct {
	Caption  string `json:"caption,omitempty"`
	RowCount int    `json:"row_count"`
	Headers  []string `json:"headers,omitempty"`
}

// SearchBoxInfo 搜索框信息
type SearchBoxInfo struct {
	Selector    string `json:"selector"`
	Placeholder string `json:"placeholder,omitempty"`
	Name        string `json:"name,omitempty"`
	HasSubmit   bool   `json:"has_submit_btn"` // 附近是否有提交按钮
	SubmitSelector string `json:"submit_selector,omitempty"`
}

// SnapshotElement 可交互元素（比 GetInteractiveElements 更紧凑）
type SnapshotElement struct {
	Index      int    `json:"i"`
	Tag        string `json:"t"`      // "button" | "input" | "a" | "select"
	Type       string `json:"tp,omitempty"` // "submit" | "text" | "checkbox"
	Text       string `json:"tx,omitempty"` // 可见文本（截断到 80 字符）
	Selector   string `json:"s"`       // CSS 选择器
	Role       string `json:"r,omitempty"` // ARIA role
	Disabled   bool   `json:"d,omitempty"`
	Options    []string `json:"op,omitempty"` // select 的选项列表
}

// SnapshotDelta 两次快照之间的变更
type SnapshotDelta struct {
	URLChanged      bool              `json:"url_changed"`
	OldURL          string            `json:"old_url,omitempty"`
	NewURL          string            `json:"new_url,omitempty"`
	TitleChanged    bool              `json:"title_changed"`
	NewTitle        string            `json:"new_title,omitempty"`
	ElementsAdded   int               `json:"elements_added"`
	ElementsRemoved int               `json:"elements_removed"`
	NewElements     []SnapshotElement `json:"new_elements,omitempty"` // 新增的关键元素（最多 20）
	DOMSignificantlyChanged bool     `json:"dom_significantly_changed"`
	Summary         string            `json:"summary"` // 人类可读的变更摘要
}

// =========================================================================
//  快照缓存
// =========================================================================

type snapshotCache struct {
	Current  *PageSnapshot
	Previous *PageSnapshot
	Version  int
	PageURL  string
}

func (c *snapshotCache) invalidate() {
	c.Previous = c.Current
	c.Current = nil
	// Version 继续递增，Current 设为 nil 表示下次需要重新获取
}

// =========================================================================
//  GetSnapshot — 快速获取页面快照
//  这是浏览器子进程对外暴露的核心方法之一
// =========================================================================

// GetSnapshot 捕获当前页面的完整快照。
// 如果缓存有效（页面未变化），直接返回缓存。
// force=true 时忽略缓存，强制重新获取。
func (m *BrowserManager) GetSnapshot(force bool) (*PageSnapshot, error) {
	page, err := m.GetActivePage()
	if err != nil {
		return nil, err
	}

	currentURL := page.URL()

	// 缓存检查：同一页面 + 非强制 + 缓存有效
	m.snapMu.Lock()
	if !force && m.snapCache.Current != nil && m.snapCache.PageURL == currentURL {
		cached := m.snapCache.Current
		m.snapMu.Unlock()
		logging.L().Info("snapshot_cache_hit", "url", currentURL, "version", cached.Version)
		return cached, nil
	}
	m.snapMu.Unlock()

	// 从 Chromium 提取数据
	start := time.Now()
	snap, err := m.captureSnapshot(page)
	if err != nil {
		return nil, err
	}

	// 更新缓存
	m.snapMu.Lock()
	m.snapCache.Version++
	snap.Version = m.snapCache.Version
	m.snapCache.Previous = m.snapCache.Current
	m.snapCache.Current = snap
	m.snapCache.PageURL = currentURL
	m.snapMu.Unlock()

	elapsed := time.Since(start)
	logging.L().Info("snapshot_captured",
		"url", currentURL,
		"version", snap.Version,
		"elements", len(snap.Elements),
		"elapsed_ms", elapsed.Milliseconds(),
	)

	return snap, nil
}

// GetSnapshotDelta 获取与上次快照的差异。
// 用于操作后快速确认页面变化，避免重新传输全量数据。
func (m *BrowserManager) GetSnapshotDelta() (*SnapshotDelta, error) {
	// 强制获取新快照（与缓存对比）
	newSnap, err := m.GetSnapshot(true)
	if err != nil {
		return nil, err
	}

	m.snapMu.RLock()
	prev := m.snapCache.Previous
	m.snapMu.RUnlock()

	delta := computeDelta(prev, newSnap)
	return delta, nil
}

// InvalidateSnapshot 使快照缓存失效（在导航/页面跳转后调用）
func (m *BrowserManager) InvalidateSnapshot() {
	m.snapMu.Lock()
	m.snapCache.invalidate()
	m.snapMu.Unlock()
}

// =========================================================================
//  ExecuteSequence — 批量操作执行
//  一次调用执行多个原子操作，减少主进程↔浏览器往返
// =========================================================================

// AtomicOp 单个原子操作
type AtomicOp struct {
	Action   string `json:"action"`   // "click" | "type" | "press_key" | "select" | "scroll"
	                         // | "hover" | "check" | "uncheck" | "wait" | "snapshot"
	Selector string `json:"selector,omitempty"`
	Text     string `json:"text,omitempty"`     // for type
	Key      string `json:"key,omitempty"`      // for press_key
	Value    string `json:"value,omitempty"`    // for select
	Direction string `json:"direction,omitempty"` // for scroll
	Amount   int    `json:"amount,omitempty"`   // for scroll
	Timeout  int    `json:"timeout_ms,omitempty"` // for wait
}

// OpResult 单个操作的结果
type OpResult struct {
	Action   string         `json:"action"`
	Status   string         `json:"status"` // "ok" | "error"
	Error    string         `json:"error,omitempty"`
	Delta    *SnapshotDelta `json:"delta,omitempty"`  // 操作后的页面变更（关键操作后自动检测）
	Snapshot *PageSnapshot  `json:"snapshot,omitempty"` // 如果 action="snapshot"
}

// SequenceResult 批量操作的总结果
type SequenceResult struct {
	Results     []OpResult `json:"results"`
	TotalOps    int        `json:"total_ops"`
	SuccessOps  int        `json:"success_ops"`
	FailedOps   int        `json:"failed_ops"`
	FinalDelta  *SnapshotDelta `json:"final_delta,omitempty"` // 最终页面变更
}

// ExecuteSequence 在浏览器子进程中执行一系列原子操作。
// 这是"浏览器 = 无脑执行端"的集中体现：
// SYHA 主进程思考后，将操作序列一次性下发，浏览器依次执行并汇报结果。
func (m *BrowserManager) ExecuteSequence(ops []AtomicOp) (*SequenceResult, error) {
	if len(ops) == 0 {
		return &SequenceResult{}, nil
	}

	page, err := m.GetActivePage()
	if err != nil {
		return nil, err
	}

	logging.L().Info("sequence_start", "ops_count", len(ops))

	result := &SequenceResult{
		Results: make([]OpResult, 0, len(ops)),
	}

	// 执行前记录快照
	preSnap, _ := m.GetSnapshot(false)

	for i, op := range ops {
		opResult := m.executeAtomicOp(page, op)
		result.Results = append(result.Results, opResult)
		result.TotalOps++

		if opResult.Status == "ok" {
			result.SuccessOps++
		} else {
			result.FailedOps++
			logging.L().Warn("sequence_op_failed",
				"op_index", i,
				"action", op.Action,
				"error", opResult.Error,
			)
			// 不中断序列，继续执行后续操作
		}
	}

	// 执行后计算总体变更
	postSnap, err := m.GetSnapshot(true)
	if err == nil && preSnap != nil {
		delta := computeDelta(preSnap, postSnap)
		result.FinalDelta = delta
	}

	logging.L().Info("sequence_complete",
		"total", result.TotalOps,
		"success", result.SuccessOps,
		"failed", result.FailedOps,
	)

	return result, nil
}

// executeAtomicOp 执行单个原子操作（内部方法）
func (m *BrowserManager) executeAtomicOp(page playwright.Page, op AtomicOp) OpResult {
	var err error
	timeout := float64(m.cfg.TimeoutDuration().Milliseconds())

	switch op.Action {
	case "click":
		_, err = page.WaitForSelector(op.Selector, playwright.PageWaitForSelectorOptions{
			Timeout: playwright.Float(timeout),
		})
		if err == nil {
			err = page.Click(op.Selector, playwright.PageClickOptions{
				Timeout: playwright.Float(timeout),
			})
		}

	case "type":
		_, err = page.WaitForSelector(op.Selector, playwright.PageWaitForSelectorOptions{
			Timeout: playwright.Float(timeout),
		})
		if err == nil {
			err = page.Fill(op.Selector, op.Text, playwright.PageFillOptions{
				Timeout: playwright.Float(timeout),
			})
		}

	case "press_key":
		if op.Selector != "" {
			_, err = page.WaitForSelector(op.Selector, playwright.PageWaitForSelectorOptions{
				State:   playwright.WaitForSelectorStateVisible,
				Timeout: playwright.Float(timeout),
			})
			if err == nil {
				err = page.Focus(op.Selector)
			}
		}
		if err == nil {
			err = page.Keyboard().Press(op.Key)
		}

	case "select":
		_, err = page.WaitForSelector(op.Selector, playwright.PageWaitForSelectorOptions{
			State:   playwright.WaitForSelectorStateVisible,
			Timeout: playwright.Float(timeout),
		})
		if err == nil {
			_, err = page.SelectOption(op.Selector, playwright.SelectOptionValues{
				Values: &[]string{op.Value},
			})
			if err != nil {
				// 尝试按 label 选择
				_, err = page.SelectOption(op.Selector, playwright.SelectOptionValues{
					Labels: &[]string{op.Value},
				})
			}
		}

	case "scroll":
		script := fmt.Sprintf("window.scrollBy(0, %d)", op.Amount)
		if op.Direction == "up" {
			script = fmt.Sprintf("window.scrollBy(0, -%d)", op.Amount)
		} else if op.Direction == "bottom" {
			script = "window.scrollTo(0, document.body.scrollHeight)"
		} else if op.Direction == "top" {
			script = "window.scrollTo(0, 0)"
		}
		_, err = page.Evaluate(script)

	case "hover":
		_, err = page.WaitForSelector(op.Selector, playwright.PageWaitForSelectorOptions{
			State:   playwright.WaitForSelectorStateVisible,
			Timeout: playwright.Float(timeout),
		})
		if err == nil {
			err = page.Hover(op.Selector)
		}

	case "check":
		err = page.Check(op.Selector, playwright.PageCheckOptions{
			Timeout: playwright.Float(timeout),
		})

	case "uncheck":
		err = page.Uncheck(op.Selector, playwright.PageUncheckOptions{
			Timeout: playwright.Float(timeout),
		})

	case "wait":
		waitTimeout := timeout
		if op.Timeout > 0 {
			waitTimeout = float64(op.Timeout)
		}
		_, err = page.WaitForSelector(op.Selector, playwright.PageWaitForSelectorOptions{
			State:   playwright.WaitForSelectorStateVisible,
			Timeout: playwright.Float(waitTimeout),
		})

	case "snapshot":
		// snapshot action: 在此处捕获快照并放入结果
		snap, snapErr := m.GetSnapshot(true)
		if snapErr != nil {
			return OpResult{Action: "snapshot", Status: "error", Error: snapErr.Error()}
		}
		return OpResult{Action: "snapshot", Status: "ok", Snapshot: snap}

	default:
		return OpResult{Action: op.Action, Status: "error", Error: fmt.Sprintf("未知操作: %s", op.Action)}
	}

	if err != nil {
		return OpResult{Action: op.Action, Status: "error", Error: err.Error()}
	}

	// 关键操作（click, type, select）后自动检测页面变更
	result := OpResult{Action: op.Action, Status: "ok"}
	if isStateChangingAction(op.Action) {
		delta, deltaErr := m.GetSnapshotDelta()
		if deltaErr == nil && delta != nil && delta.DOMSignificantlyChanged {
			result.Delta = delta
		}
	}

	return result
}

// isStateChangingAction 判断操作是否会改变页面状态
func isStateChangingAction(action string) bool {
	switch action {
	case "click", "type", "select", "press_key", "check", "uncheck":
		return true
	default:
		return false
	}
}

// =========================================================================
//  内部方法：快照捕获
// =========================================================================

// captureSnapshot 从 Chromium 页面提取快照数据。
// 通过一次 JS 求值获取所有所需数据，最小化往返次数。
func (m *BrowserManager) captureSnapshot(page playwright.Page) (*PageSnapshot, error) {
	title, _ := page.Title()

	// 一次 JS 调用提取所有数据
	result, err := page.Evaluate(`() => {
		const d = document;
		const w = window;

		// ---- 1. 结构摘要 ----
		const headings = [];
		d.querySelectorAll('h1,h2,h3').forEach(h => {
			const text = (h.innerText || h.textContent || '').trim().substring(0, 100);
			if (text) headings.push(h.tagName + ': ' + text);
		});

		// 表单摘要
		const forms = [];
		d.querySelectorAll('form').forEach(f => {
			const fields = [];
			f.querySelectorAll('input, select, textarea').forEach(el => {
				const name = el.name || el.id || el.getAttribute('aria-label') || '';
				if (name && el.type !== 'hidden') fields.push(name);
			});
			if (fields.length > 0) {
				forms.push({
					id: f.id || '',
					action: f.action || '',
					field_count: fields.length,
					field_names: fields.slice(0, 10)
				});
			}
		});

		// 导航项
		const navItems = [];
		d.querySelectorAll('nav a, [role="navigation"] a, .nav a, .navbar a, .menu a').forEach(a => {
			const text = (a.innerText || '').trim();
			if (text && text.length < 50) navItems.push(text);
		});

		// 主要链接
		const mainLinks = [];
		d.querySelectorAll('a[href]:not(nav a):not([role="navigation"] a):not(.nav a)').forEach(a => {
			const text = (a.innerText || '').trim();
			const href = a.href || '';
			if (text && text.length > 2 && text.length < 80 && !href.startsWith('javascript:')) {
				mainLinks.push({text: text, href: href});
			}
		});
		// 去重 + 限制数量
		const seenLinks = new Set();
		const uniqueLinks = [];
		for (const l of mainLinks) {
			if (!seenLinks.has(l.text)) { seenLinks.add(l.text); uniqueLinks.push(l); }
			if (uniqueLinks.length >= 30) break;
		}

		// 表格摘要
		const tables = [];
		d.querySelectorAll('table').forEach(t => {
			const caption = (t.querySelector('caption') || {}).innerText || '';
			const headers = [];
			t.querySelectorAll('th').forEach(th => {
				const h = (th.innerText || '').trim();
				if (h) headers.push(h);
			});
			tables.push({
				caption: caption,
				row_count: t.querySelectorAll('tr').length,
				headers: headers.slice(0, 8)
			});
		});

		// 搜索框
		const searchBoxes = [];
		d.querySelectorAll('input[type="search"], input[name*="search"], input[name*="query"], ' +
			'input[placeholder*="搜索"], input[placeholder*="search"], ' +
			'input[aria-label*="搜索"], input[aria-label*="search"], ' +
			'input[id*="search"], input[id*="query"], ' +
			'input[class*="search"], input[class*="Search"]').forEach(el => {
			let sel = '';
			if (el.id) sel = '#' + el.id;
			else if (el.name) sel = 'input[name="' + el.name + '"]';
			else if (el.className && typeof el.className === 'string') sel = el.tagName.toLowerCase() + '.' + el.className.trim().split(/\s+/)[0];

			// 查找附近的提交按钮
			let hasSubmit = false;
			let submitSel = '';
			const parent = el.closest('form') || el.parentElement;
			if (parent) {
				const btn = parent.querySelector('button[type="submit"], input[type="submit"], button');
				if (btn) {
					hasSubmit = true;
					if (btn.id) submitSel = '#' + btn.id;
					else if (btn.className && typeof btn.className === 'string')
						submitSel = 'button.' + btn.className.trim().split(/\s+/)[0];
					else submitSel = 'button';
				}
			}

			searchBoxes.push({
				selector: sel,
				placeholder: el.placeholder || '',
				name: el.name || '',
				has_submit_btn: hasSubmit,
				submit_selector: submitSel
			});
		});

		// ---- 2. 可交互元素 ----
		const elements = [];
		const selector = 'a, button, input, select, textarea, [onclick], ' +
			'[role="button"], [role="link"], [role="checkbox"], [role="radio"], ' +
			'[role="combobox"], [role="option"], [role="tab"], [role="menuitem"], [role="textbox"]';
		d.querySelectorAll(selector).forEach((el, i) => {
			if (i > 200) return;
			const rect = el.getBoundingClientRect();
			// 跳过不可见元素（但允许视口外的）
			if (rect.width === 0 || rect.height === 0) return;
			const tag = el.tagName.toLowerCase();
			const type = el.type || '';
			const id = el.id || '';
			const name = el.name || '';
			const text = (el.innerText || el.value || el.placeholder || el.getAttribute('aria-label') || '').trim().substring(0, 80);
			const ariaLabel = el.getAttribute('aria-label') || '';
			const role = el.getAttribute('role') || '';
			const disabled = el.disabled || false;

			let bestSel = '';
			if (id) bestSel = '#' + id;
			else if (name) bestSel = tag + '[name="' + name + '"]';
			else if (ariaLabel) bestSel = tag + '[aria-label="' + ariaLabel + '"]';
			else if (el.className && typeof el.className === 'string') {
				const cls = el.className.trim().split(/\s+/)[0];
				if (cls) bestSel = tag + '.' + cls;
			}
			if (!bestSel) bestSel = tag;

			const elem = {
				i: i,
				t: tag,
				tp: type,
				tx: text,
				s: bestSel,
				r: role,
				d: disabled
			};

			// select 选项
			if (tag === 'select') {
				const opts = [];
				el.querySelectorAll('option').forEach(opt => {
					opts.push((opt.innerText || opt.value || '').trim().substring(0, 60));
				});
				if (opts.length > 0) elem.op = opts.slice(0, 20);
			}

			elements.push(elem);
		});

		// ---- 3. 视口附近语义 HTML ----
		const vpHeight = w.innerHeight;
		const vpTop = w.scrollY;
		const vpBottom = vpTop + vpHeight;
		// 取视口上下各扩展一屏
		const rangeTop = Math.max(0, vpTop - vpHeight);
		const rangeBottom = vpBottom + vpHeight;

		let focusedHTML = '';
		const body = d.body;
		if (body) {
			const clone = body.cloneNode(true);
			// 精简
			clone.querySelectorAll('script, style, noscript, svg, iframe, [aria-hidden="true"], [hidden]').forEach(el => el.remove());
			let html = clone.outerHTML || clone.innerHTML || '';
			// 压缩空白
			html = html.replace(/[ \t]{2,}/g, ' ').replace(/>\s+</g, '><').replace(/\n{3,}/g, '\n');
			// 截断到 8KB
			if (html.length > 8000) html = html.substring(0, 8000);
			focusedHTML = html;
		}

		return JSON.stringify({
			title: d.title || '',
			structure: {
				headings: headings.slice(0, 20),
				forms: forms.slice(0, 5),
				nav_items: navItems.slice(0, 15),
				main_links: uniqueLinks,
				tables: tables.slice(0, 5),
				search_boxes: searchBoxes
			},
			elements: elements,
			focused_html: focusedHTML,
			scroll_y: w.scrollY || w.pageYOffset || 0,
			page_height: Math.max(
				(d.body && d.body.scrollHeight) || 0,
				(d.documentElement && d.documentElement.scrollHeight) || 0
			),
			ready_state: d.readyState || 'unknown'
		});
	}`)

	if err != nil {
		return nil, fmt.Errorf("capture snapshot: %w", err)
	}

	var snap PageSnapshot
	if err := json.Unmarshal([]byte(result.(string)), &snap); err != nil {
		return nil, fmt.Errorf("parse snapshot: %w", err)
	}

	snap.Title = title
	snap.Timestamp = time.Now().UnixMilli()

	return &snap, nil
}

// =========================================================================
//  computeDelta — 计算两个快照之间的差异
// =========================================================================

func computeDelta(prev, curr *PageSnapshot) *SnapshotDelta {
	delta := &SnapshotDelta{}

	if prev == nil || curr == nil {
		if curr != nil {
			delta.Summary = "首次快照"
		}
		return delta
	}

	// URL 变更
	if prev.URL != curr.URL {
		delta.URLChanged = true
		delta.OldURL = prev.URL
		delta.NewURL = curr.URL
	}

	// 标题变更
	if prev.Title != curr.Title {
		delta.TitleChanged = true
		delta.NewTitle = curr.Title
	}

	// 元素变更
	prevSet := make(map[string]bool)
	for _, e := range prev.Elements {
		prevSet[e.Selector] = true
	}
	currSet := make(map[string]bool)
	for _, e := range curr.Elements {
		currSet[e.Selector] = true
	}

	// 新增元素
	for _, e := range curr.Elements {
		if !prevSet[e.Selector] {
			delta.ElementsAdded++
			if len(delta.NewElements) < 20 {
				delta.NewElements = append(delta.NewElements, e)
			}
		}
	}

	// 移除元素
	for _, e := range prev.Elements {
		if !currSet[e.Selector] {
			delta.ElementsRemoved++
		}
	}

	// DOM 显著变更判定
	totalChange := delta.ElementsAdded + delta.ElementsRemoved
	delta.DOMSignificantlyChanged = delta.URLChanged ||
		totalChange > 5 ||
		(prev.PageHeight > 0 && curr.PageHeight > 0 &&
			float64(abs(curr.PageHeight-prev.PageHeight))/float64(prev.PageHeight) > 0.3)

	// 生成人类可读摘要
	var parts []string
	if delta.URLChanged {
		parts = append(parts, fmt.Sprintf("页面跳转: %s → %s", truncateStr(delta.OldURL, 60), truncateStr(delta.NewURL, 60)))
	}
	if delta.TitleChanged {
		parts = append(parts, fmt.Sprintf("标题变为: %s", delta.NewTitle))
	}
	if delta.ElementsAdded > 0 {
		parts = append(parts, fmt.Sprintf("新增 %d 个元素", delta.ElementsAdded))
	}
	if delta.ElementsRemoved > 0 {
		parts = append(parts, fmt.Sprintf("移除 %d 个元素", delta.ElementsRemoved))
	}

	if len(parts) == 0 {
		delta.Summary = "页面无明显变化"
	} else {
		delta.Summary = strings.Join(parts, "; ")
	}

	return delta
}

// =========================================================================
//  页面内容哈希 — 用于快速判断页面是否变化
// =========================================================================

// pageContentHash 计算页面内容指纹
func pageContentHash(snap *PageSnapshot) string {
	if snap == nil {
		return ""
	}
	// 基于结构摘要 + 元素列表计算哈希
	h := sha256.New()
	h.Write([]byte(snap.URL))
	h.Write([]byte(snap.Title))
	for _, e := range snap.Elements {
		h.Write([]byte(e.Selector))
		h.Write([]byte(e.Text))
	}
	return fmt.Sprintf("%x", h.Sum(nil))[:16]
}

// =========================================================================
//  辅助函数
// =========================================================================

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
