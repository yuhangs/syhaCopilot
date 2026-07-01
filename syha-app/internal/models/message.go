package models

import "time"

// Role represents the sender role of a message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSystem    Role = "system"
	RoleTool      Role = "tool"
)

// Message represents a single message in a conversation.
type Message struct {
	MessageID  string    `json:"message_id"`
	SessionID  string    `json:"session_id"`
	Role       Role      `json:"role"`
	Content    string    `json:"content"`
	ToolCalls  string    `json:"tool_calls,omitempty"`  // JSON array of tool call records
	TokenCount int       `json:"token_count,omitempty"`
	// Rich metadata persisted alongside the message so the full conversation
	// can be restored with all sections (reasoning, traces, system prompt, etc.)
	TraceSteps   string `json:"trace_steps,omitempty"`   // JSON array of TraceEvent
	Reasoning    string `json:"reasoning,omitempty"`     // accumulated LLM reasoning / deep thinking
	SystemPrompt string `json:"system_prompt,omitempty"` // the full system prompt sent to the LLM
	CreatedAt    time.Time `json:"created_at"`
}
