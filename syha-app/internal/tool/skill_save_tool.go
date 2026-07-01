package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/models"
	"github.com/syha/syha-app/internal/skill"
)

// SkillSaveTool allows the agent to register a new skill into the
// persistent skill library at ./syha-data/skills/{id}/skill.yaml.
//
// This is the bridge between the agent creating code via file_write and
// the Skill Manager that manages the skill lifecycle (list/search/match).
type SkillSaveTool struct {
	skillMgr *skill.Manager
	skillsDir string
}

// skillSaveInput is the structured input the LLM provides to skill_save.
type skillSaveInput struct {
	SkillName        string   `json:"skill_name"`
	SkillDescription string   `json:"skill_description"`
	PromptTemplate   string   `json:"prompt_template"`
	Code             string   `json:"code"`
	SkillCategory    string   `json:"skill_category"`
	ChainType        string   `json:"chain_type"`
	SkillTags        []string `json:"skill_tags"`
	TriggerKeywords  []string `json:"skill_trigger_keywords"`
	SkillTools       []string `json:"skill_tools"`
}

func NewSkillSaveTool(skillMgr *skill.Manager, skillsDir string) *SkillSaveTool {
	return &SkillSaveTool{
		skillMgr:  skillMgr,
		skillsDir: skillsDir,
	}
}

func (t *SkillSaveTool) Name() string { return "skill_save" }

func (t *SkillSaveTool) Description() string {
	return `将新的可复用技能注册到 syha 技能库中。
⚠️ 重要：当用户要求"保存为技能""记住这个技能""注册技能"时，或者当你创建了一个以后可以复用的有用脚本时，使用此工具。

输入必须是一个 JSON 对象（包裹在标准的 {"input":"..."} 格式中）：
{
  "skill_name": "技能名称",
  "skill_description": "技能功能描述",
  "prompt_template": "该技能激活时给 LLM 的指令。使用 {input} 作为用户输入的占位符。",
  "code": "该技能的完整 Python/JavaScript 代码",
  "skill_category": "分类：data_analysis | code_generation | file_operation | ai_conversation | security | web_scraping | other",
  "chain_type": "llm_chain（默认）或 tool_chain",
  "skill_tags": ["标签1", "标签2"],
  "skill_trigger_keywords": ["触发关键词1", "触发关键词2"],
  "skill_tools": ["code_exec", "file_read"]
}

技能保存后将出现在用户技能列表中，可被搜索、通过关键词匹配，并在未来的对话中复用。`
}

func (t *SkillSaveTool) Call(ctx context.Context, input string) (string, error) {
	raw := parseArg1(input)
	var inp skillSaveInput
	if err := json.Unmarshal([]byte(raw), &inp); err != nil {
		return "", fmt.Errorf("invalid JSON input for skill_save: %w. Expected format: {\"skill_name\":\"...\", \"skill_description\":\"...\", ...}", err)
	}

	if inp.SkillName == "" {
		return "", fmt.Errorf("skill_name is required")
	}
	if inp.SkillDescription == "" {
		return "", fmt.Errorf("skill_description is required")
	}

	// Defaults
	if inp.ChainType == "" {
		inp.ChainType = "llm_chain"
	}
	if inp.SkillCategory == "" {
		inp.SkillCategory = "other"
	}

	skillDef := &models.Skill{
		Name:            inp.SkillName,
		Version:         "1.0.0",
		Description:     inp.SkillDescription,
		Category:        inp.SkillCategory,
		ChainType:       inp.ChainType,
		PromptTemplate:  inp.PromptTemplate,
		InputVariables:  []string{"input"},
		OutputVariables: []string{"output"},
		Tags:            inp.SkillTags,
		TriggerKeywords: inp.TriggerKeywords,
		Tools:           inp.SkillTools,
		Source:          "auto_created",
	}

	// Create via manager — handles ID generation, Normalize, and YAML persistence
	if err := t.skillMgr.Create(skillDef); err != nil {
		return "", fmt.Errorf("failed to save skill: %w", err)
	}

	// Save the code file alongside the skill.yaml
	if inp.Code != "" {
		codePath := filepath.Join(t.skillsDir, skillDef.ID, "skill.py")
		if err := os.MkdirAll(filepath.Dir(codePath), 0755); err != nil {
			logging.L().Warn("skill_save: failed to create code dir", "path", filepath.Dir(codePath), "error", err)
		} else {
			code := inp.Code
			// Ensure UTF-8 BOM for Windows Python
			if !strings.HasPrefix(code, "# -*- coding: utf-8 -*-") {
				code = "# -*- coding: utf-8 -*-\n" + code
			}
			if err := os.WriteFile(codePath, []byte(code), 0644); err != nil {
				logging.L().Warn("skill_save: failed to write code file", "path", codePath, "error", err)
			}
		}
	}

	result := fmt.Sprintf("Successfully saved skill '%s' (id: %s, chain: %s, category: %s) to the syha skill library.",
		inp.SkillName, skillDef.ID, skillDef.ChainType, skillDef.Category)
	if inp.Code != "" {
		result += fmt.Sprintf(" Code saved to skills/%s/skill.py.", skillDef.ID)
	}
	return result, nil
}

var _ tools.Tool = (*SkillSaveTool)(nil)
