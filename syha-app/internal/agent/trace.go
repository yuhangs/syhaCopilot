package agent

import (
	"encoding/json"
	"time"
)

// TracePhase represents a phase in the agent's execution cycle.
type TracePhase string

const (
	TracePhaseOrchestratorStart TracePhase = "orchestrator_start"
	TracePhasePlanning          TracePhase = "planning"
	TracePhasePlanCreated       TracePhase = "plan_created"
	TracePhaseReplanning        TracePhase = "replanning"
	TracePhaseWorkerDispatch    TracePhase = "worker_dispatch"
	TracePhaseWorkerStart       TracePhase = "worker_start"
	TracePhaseWorkerReasoning   TracePhase = "worker_reasoning"
	TracePhaseWorkerToolCall    TracePhase = "worker_tool_call"
	TracePhaseWorkerToolResult  TracePhase = "worker_tool_result"
	TracePhaseWorkerComplete    TracePhase = "worker_complete"
	TracePhaseCollection        TracePhase = "collection"
	TracePhaseReflection        TracePhase = "reflection"
	TracePhaseSynthesis         TracePhase = "synthesis"
	TracePhaseFinalAnswer       TracePhase = "final_answer"
	TracePhaseError             TracePhase = "error"

	// Single-agent phases (when EnableMultiAgent is false)
	TracePhaseIteration    TracePhase = "iteration"
	TracePhaseLLMReasoning TracePhase = "llm_reasoning"
	TracePhaseToolCall     TracePhase = "tool_call"
	TracePhaseToolResult   TracePhase = "tool_result"
	TracePhaseRepetition   TracePhase = "repetition_detected"

	// Worker detail phases
	TracePhaseWorkerSystemPrompt TracePhase = "worker_system_prompt"

	// Browser automation phases
	TracePhaseBrowserStart     TracePhase = "browser_start"
	TracePhaseBrowserAction    TracePhase = "browser_action"
	TracePhaseLoginRequired    TracePhase = "login_required"
	TracePhaseLoginComplete    TracePhase = "login_complete"
)

// StatusPhase describes the current operational status for the UI status bar / placeholder.
// These are emitted as agent:status events at every meaningful state transition,
// ensuring the frontend always knows what syha is doing even during long blocking operations.
type StatusPhase string

const (
	StatusInitializing       StatusPhase = "initializing"        // Agent is starting up
	StatusPlanning           StatusPhase = "planning"            // LLM is decomposing the task
	StatusPlanCreated        StatusPhase = "plan_created"        // Plan ready, N workers created
	StatusReplanning         StatusPhase = "replanning"          // Reflection failed, replanning
	StatusDispatchingWorkers StatusPhase = "dispatching_workers" // About to dispatch workers
	StatusWorkerRunning      StatusPhase = "worker_running"      // Worker N of M is executing
	StatusWorkerThinking     StatusPhase = "worker_thinking"     // Worker is waiting for LLM response
	StatusWorkerToolCall     StatusPhase = "worker_tool_call"    // Worker is executing a tool
	StatusCollectingResults  StatusPhase = "collecting_results"  // All workers done, collecting
	StatusReflecting         StatusPhase = "reflecting"          // Evaluating worker results
	StatusSynthesizing       StatusPhase = "synthesizing"        // Combining results into answer
	StatusGeneratingAnswer   StatusPhase = "generating_answer"   // Streaming final answer text
	StatusCompleted          StatusPhase = "completed"           // Task finished successfully
	StatusError              StatusPhase = "error"               // Task failed
	StatusCancelled          StatusPhase = "cancelled"           // Task was cancelled by user

	// Single-agent statuses
	StatusThinking          StatusPhase = "thinking"           // Single agent is reasoning
	StatusExecutingTool     StatusPhase = "executing_tool"     // Single agent executing a tool
	StatusMaxIterations     StatusPhase = "max_iterations"     // Max iterations reached, forcing answer

	// Browser automation statuses
	StatusBrowserStarting   StatusPhase = "browser_starting"   // Launching browser
	StatusBrowserOperating  StatusPhase = "browser_operating"  // Performing web operation
	StatusWaitingLogin      StatusPhase = "waiting_login"      // Waiting for user to login
	StatusLoginComplete     StatusPhase = "login_complete"     // Login finished
)

// StatusEvent is a lightweight status update emitted to the frontend at every
// meaningful state transition. Unlike TraceEvent (detailed debugging data),
// StatusEvent is designed for the UI status indicator / placeholder text.
type StatusEvent struct {
	Status    StatusPhase `json:"status"`              // Current status phase
	Message   string      `json:"message"`             // Human-readable status message
	SessionID string      `json:"session_id"`          // Session identifier
	Timestamp string      `json:"timestamp"`           // ISO 8601 timestamp
	WorkerID  string      `json:"worker_id,omitempty"` // Current worker ID (multi-agent)
	Progress  float64     `json:"progress,omitempty"`  // 0.0-1.0 progress estimate
}

// ToJSON serializes the status event to JSON.
func (s *StatusEvent) ToJSON() string {
	data, _ := json.Marshal(s)
	return string(data)
}

// NewStatus creates a StatusEvent with timestamp.
func NewStatus(sessionID string, phase StatusPhase, message string) *StatusEvent {
	return &StatusEvent{
		Status:    phase,
		Message:   message,
		SessionID: sessionID,
		Timestamp: time.Now().Format(time.RFC3339Nano),
	}
}

// TraceEvent is the comprehensive trace data structure emitted to the frontend.
// It captures EVERY detail of the agent's execution for testing/debugging.
type TraceEvent struct {
	Phase      TracePhase `json:"phase"`
	Timestamp  string     `json:"timestamp"`
	Iteration  int        `json:"iteration,omitempty"`
	WorkerID   string     `json:"worker_id,omitempty"`
	WorkerRole string     `json:"worker_role,omitempty"`

	// Content fields
	Content    string `json:"content,omitempty"`     // LLM reasoning or plan text
	ToolName   string `json:"tool_name,omitempty"`   // Tool being called
	ToolInput  string `json:"tool_input,omitempty"`  // Tool call arguments
	ToolOutput string `json:"tool_output,omitempty"` // Tool execution result
	ToolError  string `json:"tool_error,omitempty"`  // Tool execution error
	DurationMs int64  `json:"duration_ms,omitempty"` // Execution duration

	// Multi-agent specific
	Plan        []SubTask          `json:"plan,omitempty"`
	WorkerCount int                `json:"worker_count,omitempty"`
	WorkerResults map[string]string `json:"worker_results,omitempty"`
	Reflection  string             `json:"reflection,omitempty"`

	// Metadata
	SessionID string `json:"session_id"`
	IsMultiAgent bool `json:"is_multi_agent"`
}

// SubTask represents a decomposed task in the multi-agent plan.
type SubTask struct {
	ID          string `json:"id"`
	Role        string `json:"role"`
	Description string `json:"description"`
}

// ToJSON serializes the trace event to JSON.
func (t *TraceEvent) ToJSON() string {
	data, _ := json.Marshal(t)
	return string(data)
}

// NewTrace creates a TraceEvent with timestamp.
func NewTrace(sessionID string, phase TracePhase, isMultiAgent bool) *TraceEvent {
	return &TraceEvent{
		Phase:        phase,
		Timestamp:    time.Now().Format(time.RFC3339Nano),
		SessionID:    sessionID,
		IsMultiAgent: isMultiAgent,
	}
}
