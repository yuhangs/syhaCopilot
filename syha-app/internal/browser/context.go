package browser

import (
	"fmt"
	"strings"

	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/prompts"
)

// =========================================================================
//  BrowserContextBuilder — 浏览器上下文自动注入
//  核心目的：在每次 LLM 调用前，自动将浏览器当前页面状态注入到消息中，
//  让 LLM 始终知道"我在哪个页面、页面上有什么"。
//
//  这是实现"主进程=决策端、浏览器子进程=执行端"的关键桥梁。
//  主进程思考前，主动查询浏览器子进程的当前状态并注入到思考上下文中。
// =========================================================================

// BrowserPageContext 是注入到 LLM 消息中的浏览器当前页面摘要。
// 非常精简，通常只有几百字节，不会消耗太多 token。
type BrowserPageContext struct {
	Active   bool   `json:"active"`    // 浏览器是否已启动且有活跃页面
	URL      string `json:"url"`       // 当前页面 URL
	Title    string `json:"title"`     // 页面标题
	HasSnapshot bool `json:"has_snapshot"` // 是否有可用快照
}

// BuildBrowserContextHint 构建一个精简的浏览器上下文提示文本，
// 用于注入到系统提示词或用户消息中。
// 如果浏览器未运行或无活跃页面，返回空字符串（不加干扰）。
func (m *BrowserManager) BuildBrowserContextHint() string {
	if !m.IsRunning() {
		return ""
	}

	// 尝试获取缓存的快照（不触发新的 Chromium 抓取）
	m.snapMu.RLock()
	cached := m.snapCache.Current
	m.snapMu.RUnlock()

	if cached == nil || cached.URL == "" || cached.URL == "about:blank" {
		// 浏览器在运行但没有有意义的内容页面
		// 尝试直接从页面获取 URL
		page, err := m.GetActivePage()
		if err != nil || page == nil {
			return ""
		}
		url := page.URL()
		if url == "" || url == "about:blank" {
			return ""
		}
		title, _ := page.Title()
		return prompts.MustRender("browser_context_single_page.template.md", map[string]string{
			"url":   url,
			"title": title,
		})
	}

	// ========== 🔺 多标签页感知 — 列出所有已打开的 tab（最高优先级）==========
	// 这是关键功能：在展示当前页面详情之前，先让 Agent 知道浏览器中有哪些 tab，
	// 这样才能正确切换到用户想操作的 tab，而不是盲目地 browser_navigate 到新 URL。
	var sb strings.Builder
	tabs, listErr := m.ListTabs()
	if listErr != nil {
		logging.L().Warn("browser_context_list_tabs_failed", "error", listErr.Error())
	} else if len(tabs) > 1 {
		sb.WriteString(fmt.Sprintf("🔺🔺🔺 【浏览器标签页总览】共有 %d 个标签页：\n", len(tabs)))
		for _, t := range tabs {
			activeMark := ""
			if t["is_active"] == "true" {
				activeMark = " ◀◀◀ 当前活动"
			}
			sb.WriteString(fmt.Sprintf("  [%s] %s — %s%s\n",
				t["index"], t["title"], t["url"], activeMark))
		}
		sb.WriteString("\n" + prompts.MustLoad("browser_tab_iron_rule.md") + "\n\n")
	} else {
		sb.WriteString("💡 浏览器当前只有 1 个标签页。\n\n")
	}

	// 当前页面详细信息
	sb.WriteString("━━━ 当前活动页面详情 ━━━\n")
	sb.WriteString(fmt.Sprintf("页面: %s\n", cached.URL))
	sb.WriteString(fmt.Sprintf("标题: %s\n", cached.Title))

	// 注入关键入口信息——帮助 LLM 理解页面上有什么可操作的
	if len(cached.Structure.MainLinks) > 0 {
		seen := make(map[string]bool)
		var keyLinks []string
		for _, link := range cached.Structure.MainLinks {
			text := strings.TrimSpace(link.Text)
			if text == "" || seen[text] {
				continue
			}
			seen[text] = true
			keyLinks = append(keyLinks, text)
			if len(keyLinks) >= 10 {
				break
			}
		}
		if len(keyLinks) > 0 {
			sb.WriteString(fmt.Sprintf("页面关键入口: %s\n", strings.Join(keyLinks, " | ")))
		}
	}

	if len(cached.Structure.NavItems) > 0 {
		seen := make(map[string]bool)
		var navItems []string
		for _, item := range cached.Structure.NavItems {
			text := strings.TrimSpace(item)
			if text == "" || seen[text] {
				continue
			}
			seen[text] = true
			navItems = append(navItems, text)
			if len(navItems) >= 8 {
				break
			}
		}
		if len(navItems) > 0 {
			sb.WriteString(fmt.Sprintf("导航菜单: %s\n", strings.Join(navItems, " | ")))
		}
	}

	if len(cached.Structure.Forms) > 0 {
		sb.WriteString(fmt.Sprintf("页面包含 %d 个表单\n", len(cached.Structure.Forms)))
	}

	sb.WriteString("\n" + prompts.MustLoad("browser_snapshot_hint.md"))

	logging.L().Info("browser_context_injected",
		"url", cached.URL,
		"title", cached.Title,
		"link_count", len(cached.Structure.MainLinks),
		"tab_count", len(tabs),
	)

	return sb.String()
}

// GetPageContext 返回结构化的浏览器页面上下文。
func (m *BrowserManager) GetPageContext() *BrowserPageContext {
	ctx := &BrowserPageContext{}
	if !m.IsRunning() {
		return ctx
	}

	m.snapMu.RLock()
	cached := m.snapCache.Current
	m.snapMu.RUnlock()

	if cached != nil && cached.URL != "" && cached.URL != "about:blank" {
		ctx.Active = true
		ctx.URL = cached.URL
		ctx.Title = cached.Title
		ctx.HasSnapshot = true
		return ctx
	}

	// Fallback: try getting URL directly
	page, err := m.GetActivePage()
	if err == nil && page != nil {
		url := page.URL()
		if url != "" && url != "about:blank" {
			ctx.Active = true
			ctx.URL = url
			title, _ := page.Title()
			ctx.Title = title
			ctx.HasSnapshot = false
		}
	}

	return ctx
}
