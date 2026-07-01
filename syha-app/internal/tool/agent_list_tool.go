package tool

import (
	"context"
	"fmt"
	"strings"
)

// AgentListTool allows the LLM to query available agents in the library.
type AgentListTool struct {
	agentStore AgentStore
}

func NewAgentListTool(agentStore AgentStore) *AgentListTool {
	return &AgentListTool{agentStore: agentStore}
}

func (t *AgentListTool) Name() string { return "agent_list" }

func (t *AgentListTool) Description() string {
	return `列出 syha Agent 库中所有可用的 Agent 定义。
当你需要了解已注册了哪些 Agent，或者用户询问有哪些可用的 Agent 时使用此工具。

无需输入（或传入空 JSON {}）。返回 Agent 摘要列表，包含名称、ID、类型、模型、状态、触发关键词和主动注入设置。`
}

func (t *AgentListTool) Call(_ context.Context, input string) (string, error) {
	_ = input // no structured input needed

	agents := t.agentStore.List()
	if len(agents) == 0 {
		return "当前 syha-data/agents/ 中没有已注册的 Agent。可以通过 agent_create 工具注册新的智能体。", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("共有 %d 个 Agent 定义:\n\n", len(agents)))
	for i, a := range agents {
		sb.WriteString(fmt.Sprintf("%d. 「%s」 (ID: %s)\n", i+1, a.Name, a.ID))
		sb.WriteString(fmt.Sprintf("   类型: %s | 模型: %s | 状态: %s | 激活: %v\n",
			a.AgentType, a.Model, a.Status, a.Active))
		if a.Description != "" {
			sb.WriteString(fmt.Sprintf("   描述: %s\n", a.Description))
		}
		sb.WriteString("\n")
	}

	return sb.String(), nil
}
