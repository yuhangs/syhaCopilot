package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/models"
)

// AgentCreateTool allows the LLM to register a new agent definition
// into the persistent agent library at ./syha-data/agents/{id}/agent.yaml.
//
// This bridges the gap between conversational agent creation requests
// and the AgentManager that manages the agent lifecycle.
type AgentCreateTool struct {
	agentStore AgentStore
}

// agentCreateInput is the structured input the LLM provides to agent_create.
type agentCreateInput struct {
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	AgentType        string   `json:"agent_type"`
	Model            string   `json:"model"`
	Temperature      float64  `json:"temperature"`
	MaxTokens        int      `json:"max_tokens"`
	Tools            []string `json:"tools"`
	PromptTemplate   string   `json:"prompt_template"`
	MaxIterations    int      `json:"max_iterations"`
	TimeoutSeconds   int      `json:"timeout_seconds"`
	EnableMultiAgent bool     `json:"enable_multi_agent"`
	AutoInject       bool     `json:"auto_inject"`
	TriggerKeywords  []string `json:"trigger_keywords"`
}

func NewAgentCreateTool(agentStore AgentStore) *AgentCreateTool {
	return &AgentCreateTool{agentStore: agentStore}
}

func (t *AgentCreateTool) Name() string { return "agent_create" }

func (t *AgentCreateTool) Description() string {
	return `在 syha Agent 库中注册一个新的持久化 Agent 定义。
当用户明确要求"创建 Agent""定义 Agent""注册智能体""创建智能体"时使用，
或者当他们描述了一个值得保存以供未来复用的专业 Agent 角色时使用。

输入必须是一个包含以下字段的 JSON 对象：
{
  "name": "Agent 名称（必填）",
  "description": "该 Agent 的功能描述及适用场景（必填）",
  "agent_type": "openai_functions（默认）| tool_calling | conversational | custom",
  "model": "模型名称，默认为当前模型",
  "temperature": 0.7,
  "max_tokens": 4096,
  "tools": ["tool_name1", "tool_name2"],
  "prompt_template": "该 Agent 的完整系统提示词/指令。使用 {input} 作为用户输入的占位符。",
  "max_iterations": 20,
  "timeout_seconds": 600,
  "enable_multi_agent": false,
  "auto_inject": false,
  "trigger_keywords": ["关键词1", "关键词2"]
}

⚠️ 重要：
- trigger_keywords：当用户说出其中任意关键词时，该 Agent 会被自动激活（被动触发模式）。
- auto_inject：设为 true 时，该 Agent 的系统提示词将被主动注入到主 Agent 的上下文中（主动注入模式）。
- 创建后，Agent 将保存到 syha-data/agents/ 目录，并出现在 Agent 管理面板中。`
}

func (t *AgentCreateTool) Call(_ context.Context, input string) (string, error) {
	raw := parseArg1(input)
	var inp agentCreateInput
	if err := json.Unmarshal([]byte(raw), &inp); err != nil {
		return "", fmt.Errorf("invalid JSON input for agent_create: %w", err)
	}

	if inp.Name == "" {
		return "", fmt.Errorf("name is required")
	}
	if inp.Description == "" {
		return "", fmt.Errorf("description is required")
	}

	// Sensible defaults
	if inp.AgentType == "" {
		inp.AgentType = "openai_functions"
	}
	if inp.MaxIterations <= 0 {
		inp.MaxIterations = 20
	}
	if inp.TimeoutSeconds <= 0 {
		inp.TimeoutSeconds = 600
	}
	if inp.MaxTokens <= 0 {
		inp.MaxTokens = 4096
	}

	// Normalize trigger keywords
	normalizedKeywords := make([]string, 0, len(inp.TriggerKeywords))
	for _, kw := range inp.TriggerKeywords {
		kw = strings.TrimSpace(kw)
		if kw != "" {
			normalizedKeywords = append(normalizedKeywords, kw)
		}
	}

	agentDef := &models.AgentDefinition{
		Name:             inp.Name,
		Version:          "1.0.0",
		Description:      inp.Description,
		AgentType:        inp.AgentType,
		Model:            inp.Model,
		Temperature:      inp.Temperature,
		MaxTokens:        inp.MaxTokens,
		Tools:            inp.Tools,
		InputVariables:   []string{"input"},
		OutputVariables:  []string{"output"},
		PromptTemplate:   inp.PromptTemplate,
		MaxIterations:    inp.MaxIterations,
		MaxTokensPerSession: 200000,
		TimeoutSeconds:      inp.TimeoutSeconds,
		RepetitionLimit:     3,
		ReturnIntermediateSteps: true,
		EnableMultiAgent:     inp.EnableMultiAgent,
		Status:               "idle",
		Active:               true,
		TriggerKeywords:      normalizedKeywords,
		AutoInject:           inp.AutoInject,
	}

	if err := t.agentStore.Create(agentDef); err != nil {
		return "", fmt.Errorf("failed to create agent: %w", err)
	}

	result := fmt.Sprintf(
		"Agent「%s」(ID: %s) 已成功创建并保存到 syha-data/agents/ 目录。\n"+
			"类型: %s | 模型: %s | 温度: %.2f\n"+
			"描述: %s",
		agentDef.Name, agentDef.ID, agentDef.AgentType, agentDef.Model, agentDef.Temperature, agentDef.Description,
	)

	if len(normalizedKeywords) > 0 {
		result += fmt.Sprintf("\n触发关键词: %v", normalizedKeywords)
	}
	if inp.AutoInject {
		result += "\n已启用主动注入模式（系统提示词将自动注入）"
	}

	logging.L().Info("agent created via tool",
		"name", agentDef.Name,
		"id", agentDef.ID,
		"type", agentDef.AgentType,
		"auto_inject", inp.AutoInject,
		"trigger_keywords", normalizedKeywords,
	)

	return result, nil
}
