package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/prompts"
	"github.com/syha/syha-app/internal/skill"
)

// SkillListTool lets the agent dynamically discover what skills are available.
// This is critical for agentic skill discovery — the agent can list skills and
// then choose to skill_run the one it needs.
type SkillListTool struct {
	skillMgr *skill.Manager
}

// skillListInput supports optional filtering.
type skillListInput struct {
	Category string `json:"category"` // optional filter by category
	Query    string `json:"query"`    // optional search query
}

func NewSkillListTool(skillMgr *skill.Manager) *SkillListTool {
	return &SkillListTool{skillMgr: skillMgr}
}

func (t *SkillListTool) Name() string { return "skill_list" }

func (t *SkillListTool) Description() string {
	return `列出 syha 技能库中的所有可用技能。
用于发现有哪些可复用技能存在，然后再决定通过 skill_run 执行哪一个。

可选过滤器（包裹在 {"input":"..."} 中）：
{
  "category": "web_scraping",  // 按分类过滤
  "query": "头条"               // 按名称/描述搜索
}

返回可读的技能列表，包含 ID、名称、描述和分类。`
}

func (t *SkillListTool) Call(ctx context.Context, input string) (string, error) {
	raw := parseArg1(input)
	var inp skillListInput
	_ = json.Unmarshal([]byte(raw), &inp) // optional, ok if parse fails

	summaries := t.skillMgr.List()

	if len(summaries) == 0 {
		return "No skills found in the syha skill library. Use skill_save to create one.", nil
	}

	// Filter by category if requested
	if inp.Category != "" {
		filtered := make([]skill.SkillListItem, 0, len(summaries))
		for _, s := range summaries {
			if strings.EqualFold(s.Category, inp.Category) {
				filtered = append(filtered, skill.SkillListItem{
					ID:          s.ID,
					Name:        s.Name,
					Description: s.Description,
					Category:    s.Category,
				})
			}
		}
		if len(filtered) > 0 {
			return formatSkillList(filtered), nil
		}
		return fmt.Sprintf("No skills match category %q. Try skill_list without filters.", inp.Category), nil
	}

	// Filter by query if requested
	if inp.Query != "" {
		results := t.skillMgr.Search(inp.Query)
		if len(results) == 0 {
			return fmt.Sprintf("No skills match query %q.", inp.Query), nil
		}
		filtered := make([]skill.SkillListItem, 0, len(results))
		for _, r := range results {
			filtered = append(filtered, skill.SkillListItem{
				ID:          r.ID,
				Name:        r.Name,
				Description: r.Description,
				Category:    r.Category,
			})
		}
		return formatSkillList(filtered), nil
	}

	// No filters — return all
	items := make([]skill.SkillListItem, 0, len(summaries))
	for _, s := range summaries {
		items = append(items, skill.SkillListItem{
			ID:          s.ID,
			Name:        s.Name,
			Description: s.Description,
			Category:    s.Category,
		})
	}
	return formatSkillList(items), nil
}

func formatSkillList(items []skill.SkillListItem) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d skill(s):\n\n", len(items)))
	for i, s := range items {
		sb.WriteString(fmt.Sprintf("%d. **%s** (id: %s)\n", i+1, s.Name, s.ID))
		sb.WriteString(fmt.Sprintf("   Description: %s\n", s.Description))
		if s.Category != "" {
			sb.WriteString(fmt.Sprintf("   Category: %s\n", s.Category))
		}
		sb.WriteString("\n")
	}
	sb.WriteString(prompts.MustLoad("skill_list_hint.md"))
	return sb.String()
}

var _ tools.Tool = (*SkillListTool)(nil)
