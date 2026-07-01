package models

// Skill represents a reusable capability unit that extends the agent's behavior.
//
// Follows LangChain Hub skill/chain conventions (YAML-based storage):
//   - chain_type: maps to LangChain chain types (llm_chain, tool_chain, etc.)
//   - prompt_template: the full prompt template with {input} / {variable} placeholders
//   - input_variables / output_variables: maps to chain input/output key semantics
//   - Parameters: JSON Schema for tool-like input validation
//   - tools: list of tool names this skill requires
//
// Storage path: ./syha-data/skills/{skill_id}/skill.yaml
type Skill struct {
	ID              string   `yaml:"id"              json:"skill_id"`
	Name            string   `yaml:"name"            json:"skill_name"`
	Version         string   `yaml:"version"         json:"skill_version"`
	Description     string   `yaml:"description"     json:"skill_description"`
	Category        string   `yaml:"category"        json:"skill_category"`
	Tags            []string `yaml:"tags"            json:"skill_tags"`
	TriggerKeywords []string `yaml:"trigger_keywords" json:"skill_trigger_keywords"`

	// LangChain Hub compatible fields
	ChainType      string   `yaml:"chain_type"       json:"chain_type"`       // "llm_chain" | "tool_chain" | "conversation_chain" | "sequential_chain"
	PromptTemplate string   `yaml:"prompt_template"  json:"prompt_template"`  // Prompt template with {input} placeholders
	InputVariables  []string `yaml:"input_variables"  json:"input_variables"`  // e.g. ["input"]
	OutputVariables []string `yaml:"output_variables" json:"output_variables"` // e.g. ["output"]
	Tools          []string `yaml:"tools"            json:"skill_tools"`       // tool names this skill requires

	// Legacy compatibility fields (aliased from above / loaded from legacy JSON)
	InputKeys    []string `yaml:"input_keys,omitempty"    json:"input_keys"`
	OutputKeys   []string `yaml:"output_keys,omitempty"   json:"output_keys"`
	SystemPrompt string   `yaml:"system_prompt,omitempty" json:"skill_system_prompt"` // loaded from legacy JSON, auto-populated from PromptTemplate

	Parameters       []SkillParam   `yaml:"parameters,omitempty"        json:"skill_parameters"`
	ParametersSchema string         `yaml:"parameters_schema,omitempty" json:"parameters_schema,omitempty"`
	Examples         []SkillExample `yaml:"examples,omitempty"          json:"skill_examples"`
	Dependencies     SkillDeps      `yaml:"dependencies,omitempty"      json:"skill_dependencies"`
	UsageCount       int            `yaml:"usage_count"                 json:"usage_count"`
	SuccessRate      float64        `yaml:"success_rate"                json:"success_rate"`
	Source           string         `yaml:"source"                      json:"skill_source"` // "auto_created" | "manual" | "builtin"
}

// Normalize populates legacy fields from LangChain Hub fields for backward compatibility.
// Also handles reverse mapping for legacy data.
func (s *Skill) Normalize() {
	// LangChain Hub → legacy
	if len(s.InputVariables) > 0 && len(s.InputKeys) == 0 {
		s.InputKeys = s.InputVariables
	}
	if len(s.OutputVariables) > 0 && len(s.OutputKeys) == 0 {
		s.OutputKeys = s.OutputVariables
	}
	if s.PromptTemplate != "" && s.SystemPrompt == "" {
		s.SystemPrompt = s.PromptTemplate
	}
	// Legacy → LangChain Hub (for old skill files)
	if s.SystemPrompt != "" && s.PromptTemplate == "" {
		s.PromptTemplate = s.SystemPrompt
	}
	if len(s.InputKeys) > 0 && len(s.InputVariables) == 0 {
		s.InputVariables = s.InputKeys
	}
	if len(s.OutputKeys) > 0 && len(s.OutputVariables) == 0 {
		s.OutputVariables = s.OutputKeys
	}
	if s.ChainType == "" {
		s.ChainType = "llm_chain"
	}
}

// SkillParam defines an input parameter for a skill (langchaingo tool param style).
type SkillParam struct {
	Name        string `json:"name"`
	Type        string `json:"type"`        // "string", "number", "boolean", "object", "array"
	Description string `json:"description"`
	Required    bool   `json:"required"`
	Default     string `json:"default,omitempty"`
}

// SkillExample provides usage examples for a skill.
type SkillExample struct {
	Input  string `json:"input"`
	Output string `json:"output"`
}

// SkillDeps defines skill runtime dependencies.
type SkillDeps struct {
	PythonPackages []string `json:"python_packages,omitempty"`
	NodePackages   []string `json:"node_packages,omitempty"`
	SystemTools    []string `json:"system_tools,omitempty"`
}

// SkillSummary is a lightweight representation for list views.
type SkillSummary struct {
	ID          string   `json:"skill_id"`
	Name        string   `json:"skill_name"`
	Version     string   `json:"skill_version"`
	Description string   `json:"skill_description"`
	Category    string   `json:"skill_category"`
	ChainType   string   `json:"chain_type"`
	Tags        []string `json:"skill_tags"`
	Source      string   `json:"skill_source"` // "auto_created" | "manual" | "builtin"
}
