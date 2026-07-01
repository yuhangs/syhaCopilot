package models

import "strings"

// AgentDefinition represents a persistent agent configuration stored on disk.
//
// Follows LangChain Hub agent conventions (YAML-based storage):
//   - agent_type maps to LangChain agent implementations (openai_functions, tool_calling, etc.)
//   - tools: list of tool names available to this agent
//   - prompt_template: the agent's system prompt/instruction template
//   - input_variables / output_variables: maps to agent input/output key semantics
//
// Storage path: ./syha-data/agents/{agent_id}/agent.yaml
type AgentDefinition struct {
	ID          string `yaml:"id"          json:"agent_id"`
	Name        string `yaml:"name"        json:"agent_name"`
	Version     string `yaml:"version"     json:"agent_version"`
	Description string `yaml:"description" json:"agent_description"`

	// LangChain Hub compatible fields
	AgentType      string   `yaml:"agent_type"       json:"agent_type"`       // "openai_functions" | "tool_calling" | "conversational" | "custom"
	Model          string   `yaml:"model"            json:"model"`            // model name (e.g. "deepseek-chat")
	Temperature    float64  `yaml:"temperature"      json:"temperature"`      // LLM temperature
	MaxTokens      int      `yaml:"max_tokens"       json:"max_tokens"`       // max tokens per completion
	Tools          []string `yaml:"tools"            json:"tools"`            // tool names available to this agent
	InputVariables  []string `yaml:"input_variables"  json:"input_variables"`  // e.g. ["input"]
	OutputVariables []string `yaml:"output_variables" json:"output_variables"` // e.g. ["output"]
	PromptTemplate string   `yaml:"prompt_template"  json:"prompt_template"`  // agent system prompt / instruction template

	// Legacy compatibility fields (aliased from above / loaded from legacy JSON)
	InputKeys    []string `yaml:"input_keys,omitempty"    json:"input_keys"`
	OutputKeys   []string `yaml:"output_keys,omitempty"   json:"output_keys"`
	SystemPrompt string   `yaml:"system_prompt,omitempty" json:"system_prompt"`

	// Agent runtime parameters
	MaxIterations           int  `yaml:"max_iterations"            json:"max_iterations"`
	MaxTokensPerSession     int  `yaml:"max_tokens_per_session"    json:"max_tokens_per_session"`
	TimeoutSeconds          int  `yaml:"timeout_seconds"           json:"timeout_seconds"`
	RepetitionLimit         int  `yaml:"repetition_limit"          json:"repetition_limit"`
	ReturnIntermediateSteps bool `yaml:"return_intermediate_steps" json:"return_intermediate_steps"`
	EnableMultiAgent        bool `yaml:"enable_multi_agent"        json:"enable_multi_agent"`

	// Status
	Status string `yaml:"status" json:"status"` // "idle" | "running" | "stopped"
	Active bool   `yaml:"active" json:"active"` // whether this agent is active/available

	// Runtime injection modes
	AutoInject      bool     `yaml:"auto_inject"       json:"auto_inject"`       // active injection: auto-inject system prompt into main agent
	TriggerKeywords []string `yaml:"trigger_keywords"  json:"trigger_keywords"`  // passive trigger: activate when user says these keywords

	// Metadata
	CreatedAt string `yaml:"created_at" json:"created_at"`
	UpdatedAt string `yaml:"updated_at" json:"updated_at"`
}

// MatchTrigger checks if the user input matches any of this agent's trigger keywords.
// Returns true if the agent should be passively activated.
func (a *AgentDefinition) MatchTrigger(userInput string) bool {
	if len(a.TriggerKeywords) == 0 {
		return false
	}
	if !a.Active {
		return false
	}
	lower := strings.ToLower(userInput)
	for _, kw := range a.TriggerKeywords {
		if kw != "" && strings.Contains(lower, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

// Normalize populates legacy fields from LangChain Hub fields for backward compatibility.
// Also handles reverse mapping for legacy data.
func (a *AgentDefinition) Normalize() {
	// LangChain Hub → legacy
	if len(a.InputVariables) > 0 && len(a.InputKeys) == 0 {
		a.InputKeys = a.InputVariables
	}
	if len(a.OutputVariables) > 0 && len(a.OutputKeys) == 0 {
		a.OutputKeys = a.OutputVariables
	}
	if a.PromptTemplate != "" && a.SystemPrompt == "" {
		a.SystemPrompt = a.PromptTemplate
	}
	// Legacy → LangChain Hub (for old agent files)
	if a.SystemPrompt != "" && a.PromptTemplate == "" {
		a.PromptTemplate = a.SystemPrompt
	}
	if len(a.InputKeys) > 0 && len(a.InputVariables) == 0 {
		a.InputVariables = a.InputKeys
	}
	if len(a.OutputKeys) > 0 && len(a.OutputVariables) == 0 {
		a.OutputVariables = a.OutputKeys
	}
}

// AgentSummary is a lightweight representation for list views.
type AgentSummary struct {
	ID          string `json:"agent_id"`
	Name        string `json:"agent_name"`
	Version     string `json:"agent_version"`
	Description string `json:"agent_description"`
	AgentType   string `json:"agent_type"`
	Model       string `json:"model"`
	Status      string `json:"status"`
	Active      bool   `json:"active"`
}
