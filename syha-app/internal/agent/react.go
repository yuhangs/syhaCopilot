// Package agent — React Agent (langgraph native)
//
// ReactAgent implements the classic "Reasoning + Acting" (ReAct) pattern
// using langgraph's StateGraph. The graph consists of two nodes connected
// by a conditional edge:
//
//	agent_node (LLM call with tools) → conditional →
//	  ├── "tools" → tool_node (execute) → agent_node (loop)
//	  └── "__end__" → END (no more tool calls)
//
// This replaces the old hand-rolled SyhaAgent.Run() tool-calling loop.
// The langgraph architecture provides:
//   - Clean separation of LLM reasoning and tool execution
//   - Declarative graph definition (nodes + edges)
//   - Observable state transitions (trace events at each node boundary)
//   - Extensibility (add pre/post-processing nodes transparently)
package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/config"
	"github.com/syha/syha-app/internal/db"
	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/memory"
	"github.com/syha/syha-app/internal/prompts"
	"github.com/syha/syha-app/internal/security"
	"github.com/syha/syha-app/internal/skill"
)

// ReactAgent is a single-agent implementation using langgraph's StateGraph.
// It replaces the old SyhaAgent with a graph-based architecture where:
//   - The "agent" node handles LLM reasoning and tool selection
//   - The "tools" node handles tool execution
//   - A conditional edge routes between them based on whether tool calls exist
type ReactAgent struct {
	config        *config.AgentConfig
	skillManager  *skill.Manager
	memoryManager *memory.Manager
	db            *db.DB
	securityScan  *security.Scanner
	llm           llms.Model
}

// NewReactAgent creates a ReactAgent backed by langgraph's StateGraph.
func NewReactAgent(
	llm llms.Model,
	_ *config.ModelConfig,
	agentCfg *config.AgentConfig,
	skillMgr *skill.Manager,
	memMgr *memory.Manager,
	database *db.DB,
	secScan *security.Scanner,
) *ReactAgent {
	return &ReactAgent{
		config:        agentCfg,
		skillManager:  skillMgr,
		memoryManager: memMgr,
		db:            database,
		securityScan:  secScan,
		llm:           llm,
	}
}

// Run executes a user message using the langgraph React agent graph.
// The graph: [agent] → conditional → [tools] → [agent] → ... → END
func (a *ReactAgent) Run(
	ctx context.Context,
	sessionID, userInput string,
	toolList []tools.Tool,
	onTrace func(trace *TraceEvent),
	onStatus func(status *StatusEvent),
	onReasoning func(reasoning string),
	onAnswer func(answer string),
	usage *TokenUsage,
	confirmCallback func(toolName, toolInput, reason string) (bool, string),
	browserContextHint string,
) (string, error) {

	emitStatus := func(phase StatusPhase, msg string) {
		if onStatus != nil {
			onStatus(NewStatus(sessionID, phase, msg))
		}
		logging.L().Info("react_agent_status",
			"session_id", sessionID,
			"phase", string(phase),
			"message", msg,
		)
	}

	emitStatus(StatusInitializing, "正在初始化 Agent...")

	// Load conversation history
	if err := a.memoryManager.LoadHistory(ctx, sessionID); err != nil {
		logging.L().Error("react_agent_load_history", "session_id", sessionID, "error", err)
	}

	// Build system prompt with skill matching
	sysPrompt := a.config.SystemPrompt
	matchedSkills := a.skillManager.Match(userInput, 0.5)
	if len(matchedSkills) > 0 {
		for _, sk := range matchedSkills {
			if sysPrompt != "" {
				sysPrompt += "\n\n"
			}
			if sk.PromptTemplate != "" {
				sysPrompt += sk.PromptTemplate
			} else {
				sysPrompt += sk.SystemPrompt
			}
		}
	}

	// Build initial messages
	var messages []llms.MessageContent

	// Emit orchestrator start trace
	if onTrace != nil {
		onTrace(NewTrace(sessionID, TracePhaseOrchestratorStart, false).
			setContent(fmt.Sprintf("React Agent processing task (%d chars)", len(userInput))))
	}

	// System message
	if sysPrompt != "" {
		messages = append(messages, llms.TextParts(llms.ChatMessageTypeSystem, sysPrompt))
		if onTrace != nil {
			onTrace(NewTrace(sessionID, TracePhaseOrchestratorStart, false).
				setContent("System Prompt:\n" + sysPrompt))
		}
	}

	// Browser context injection (页面优先原则)
	if browserContextHint != "" {
		messages = append(messages, llms.TextParts(llms.ChatMessageTypeSystem, browserContextHint))
		logging.L().Info("react_agent_browser_context_injected",
			"session_id", sessionID,
			"context_len", len(browserContextHint),
		)
	}

	// Conversation history (text-only)
	history, _ := a.memoryManager.Messages(ctx, sessionID)
	for _, h := range history {
		if h.Role == llms.ChatMessageTypeTool {
			continue
		}
		messages = append(messages, h)
	}

	// User message with page-context prefix if browser is active
	userMsg := userInput
	if browserContextHint != "" {
		// Prefix user message with a gentle reminder about page-first principle
		userMsg = fmt.Sprintf("[提示: 浏览器当前已打开页面，请优先在当前页面上操作。] 用户指令: %s", userInput)
	}
	messages = append(messages, llms.TextParts(llms.ChatMessageTypeHuman, userMsg))

	// Estimate tokens
	if usage != nil {
		for _, m := range messages {
			for _, p := range m.Parts {
				if tc, ok := p.(llms.TextContent); ok {
					usage.PromptTokensEstimate += EstimateTokens(tc.Text)
				}
			}
		}
	}

	// Build tool definitions
	toolDefs := toolsToLLMTools(toolList)
	nameToTool := make(map[string]tools.Tool)
	for _, t := range toolList {
		nameToTool[strings.ToUpper(t.Name())] = t
	}

	// ---- Build the langgraph React agent graph ----
	g := NewSyhaStateGraph("react_agent")

	// Agent node: calls LLM with tools
	g.AddNode("agent", makeAgentNode(&agentNodeConfig{
		llm:           a.llm,
		toolDefs:      toolDefs,
		nameToTool:    nameToTool,
		systemPrompt:  sysPrompt,
		onStreamToken: onAnswer,
		onThinking:    onReasoning,
		onStatus:      onStatus,
		onTrace:       onTrace,
		sessionID:     sessionID,
		usage:         usage,
	}))

	// Tool node: executes tool calls
	g.AddNode("tools", makeToolNode(&toolNodeConfig{
		nameToTool:      nameToTool,
		onStatus:        onStatus,
		onTrace:         onTrace,
		sessionID:       sessionID,
		securityScan:    a.securityScan,
		confirmCallback: confirmCallback,
	}))

	// Edges
	g.SetEntryPoint("agent")
	g.AddConditionalEdges("agent", routeAfterAgent, map[string]string{
		"tools":   "tools",
		graphEnd:  graphEnd,
	})
	g.AddEdge("tools", "agent")

	// Compile and invoke
	runnable, err := g.Compile()
	if err != nil {
		return "", fmt.Errorf("compile react agent graph: %w", err)
	}

	maxIters := a.config.MaxIterations
	if maxIters <= 0 {
		maxIters = 50
	}

	state := newState(messages)
	state.Meta[metaKeyIteration] = 0
	state.Meta[metaKeyMaxIter] = maxIters
	state.Meta[metaKeyUserInput] = userInput
	state.Meta[metaKeySessionID] = sessionID

	// Execute with iteration limit
	t0 := time.Now()
	finalState, err := a.runWithIterationLimit(ctx, runnable, state, maxIters, onStatus, onAnswer, onTrace, sessionID, toolDefs, nameToTool)
	elapsed := time.Since(t0)

	if err != nil {
		logging.L().Error("react_agent_error",
			"session_id", sessionID,
			"error", err,
			"elapsed_ms", elapsed.Milliseconds(),
		)
		return "", err
	}

	answer, _ := finalState.Meta[metaKeyLastAnswer].(string)
	if answer == "" {
		// Extract answer from the last AI message
		for i := len(finalState.Messages) - 1; i >= 0; i-- {
			if finalState.Messages[i].Role == llms.ChatMessageTypeAI {
				for _, p := range finalState.Messages[i].Parts {
					if tc, ok := p.(llms.TextContent); ok && tc.Text != "" {
						answer = tc.Text
						break
					}
				}
				if answer != "" {
					break
				}
			}
		}
	}

	if answer == "" {
		answer = "Agent completed but produced no output text."
	}

	if usage != nil {
		usage.CompletionTokensEstimate += EstimateTokens(answer)
	}

	emitStatus(StatusCompleted, "处理完成")
	logging.L().Info("react_agent_complete",
		"session_id", sessionID,
		"answer_len", len(answer),
		"elapsed_ms", elapsed.Milliseconds(),
	)

	return answer, nil
}

// runWithIterationLimit invokes the graph with an iteration safety limit,
// preventing infinite loops from tool-calling cycles.
func (a *ReactAgent) runWithIterationLimit(
	ctx context.Context,
	runnable *SyhaRunnable,
	state State,
	maxIterations int,
	onStatus func(*StatusEvent),
	onAnswer func(string),
	onTrace func(*TraceEvent),
	sessionID string,
	toolDefs []llms.Tool,
	nameToTool map[string]tools.Tool,
) (State, error) {
	execSteps := make([]execStep, 0, maxIterations*2)
	deniedTargets := make(map[string]bool)
	repLimit := a.config.RepetitionLimit
	if repLimit <= 0 {
		repLimit = 3
	}

	for iter := 0; iter < maxIterations; iter++ {
		select {
		case <-ctx.Done():
			return State{}, ctx.Err()
		default:
		}
		// Emit iteration trace
		if onTrace != nil {
			onTrace(NewTrace(sessionID, TracePhaseIteration, false).
				setIteration(iter).
				setContent(fmt.Sprintf("Iteration %d/%d", iter+1, maxIterations)))
		}
		logging.L().Info("react_agent_iteration",
			"session_id", sessionID,
			"iteration", iter+1,
			"max_iterations", maxIterations,
			"msg_count", len(state.Messages),
		)

		// Approach-limit hint
		if iter >= maxIterations-2 {
			hintMsg := prompts.MustRender("approach_limit_hint_react.template.md", map[string]string{
				"iteration":     fmt.Sprintf("%d", iter+1),
				"maxIterations": fmt.Sprintf("%d", maxIterations),
			})
			state.Messages = append(state.Messages, llms.TextParts(llms.ChatMessageTypeHuman, hintMsg))
		}

		// Update state meta
		state.Meta[metaKeyIteration] = iter

		// Check for tool calls in the current messages to decide flow
		// We need to run one cycle: agent → (tools if needed) → check

		// Run agent node
		var err error
		state, err = runnable.graph.nodes["agent"](ctx, state)
		if err != nil {
			return state, err
		}

		// Check if there are tool calls
		lastMsg := state.Messages[len(state.Messages)-1]
		hasToolCalls := false
		if lastMsg.Role == llms.ChatMessageTypeAI {
			for _, p := range lastMsg.Parts {
				if _, ok := p.(llms.ToolCall); ok {
					hasToolCalls = true
					break
				}
			}
		}

		if !hasToolCalls {
			// Done — extract answer
			for _, p := range lastMsg.Parts {
				if tc, ok := p.(llms.TextContent); ok && tc.Text != "" {
					state.Meta[metaKeyLastAnswer] = sanitizeThinkOutput(sanitizeLLMResponse(tc.Text))
					break
				}
			}
			if state.Meta[metaKeyLastAnswer] == nil {
				// Try stream buffer
				state.Meta[metaKeyLastAnswer] = "Task completed."
			}
			return state, nil
		}

		// Denial check (pre-execution)
		denialDetected := false
		for _, p := range lastMsg.Parts {
			if tc, ok := p.(llms.ToolCall); ok {
				targets := extractDenialTargets(tc.FunctionCall.Name, tc.FunctionCall.Arguments)
				for _, tgt := range targets {
					if deniedTargets[tgt] {
						denialDetected = true
						logging.L().Warn("react_agent_denied_retry",
							"session_id", sessionID,
							"iteration", iter+1,
							"tool", tc.FunctionCall.Name,
							"target", tgt,
						)
						break
					}
				}
				if denialDetected {
					break
				}
			}
		}
		if denialDetected {
			// LangGraph best practice: when human-in-the-loop rejects an operation,
			// the graph should route to a rejection/termination path rather than
			// continuing the loop. The LLM MUST NOT try alternative approaches.
			rejectionMsg := "抱歉，该操作此前已被您明确拒绝。我不能通过任何其他工具或替代方法重新尝试相同的任务目标。如果您希望调整安全策略，请在设置中修改相关规则。"
			state.Meta[metaKeyLastAnswer] = rejectionMsg
			state.Meta["denial_terminated"] = true
			state.Meta["denial_terminated_reason"] = "user rejected a previously denied operation"
			logging.L().Warn("react_agent_terminated_by_denial",
				"session_id", sessionID,
				"iteration", iter+1,
			)
			if onTrace != nil {
				onTrace(NewTrace(sessionID, TracePhaseRepetition, false).
					setContent("Agent terminated: denied operation retry detected"))
			}
			if onAnswer != nil {
				onAnswer(rejectionMsg)
			}
			return state, nil
		}

		// Pre-compute denial targets from LLM's proposed tool calls BEFORE execution.
		// This ensures we capture the exact targets (file paths, commands, etc.) even if
		// the post-execution observation message doesn't contain the original input.
		pendingDenialTargets := make(map[string]string) // toolCallID → target key
		for _, p := range lastMsg.Parts {
			if tc, ok := p.(llms.ToolCall); ok {
				targets := extractDenialTargets(tc.FunctionCall.Name, tc.FunctionCall.Arguments)
				for _, tgt := range targets {
					pendingDenialTargets[tc.ID] = tgt
				}
			}
		}

		// Execute tools
		msgBeforeTools := len(state.Messages)
		state, err = runnable.graph.nodes["tools"](ctx, state)
		if err != nil {
			return state, err
		}

		// Collect tool outputs for loop detection
		for _, p := range lastMsg.Parts {
			if tc, ok := p.(llms.ToolCall); ok {
				for j := msgBeforeTools; j < len(state.Messages); j++ {
					tr := state.Messages[j]
					if tr.Role != llms.ChatMessageTypeTool {
						continue
					}
					for _, tp := range tr.Parts {
						if tcr, ok := tp.(llms.ToolCallResponse); ok {
							if tcr.ToolCallID == tc.ID {
								execSteps = append(execSteps, execStep{
									tool:   tc.FunctionCall.Name,
									input:  tc.FunctionCall.Arguments,
									output: execStepFingerprint(tcr.Content, 200),
								})
								break
							}
						}
					}
				}
			}
		}

		// Loop detection: check execution history for repeating cycles with
		// identical inputs AND outputs.
		if cycleLen, loop := detectExecLoop(execSteps); loop {
			cycles := len(execSteps) / cycleLen
			if cycles >= repLimit {
				logging.L().Warn("react_agent_exec_loop_detected",
					"session_id", sessionID,
					"cycle_len", cycleLen,
					"cycles", cycles,
					"rep_limit", repLimit,
				)
				// Truncate to before the assistant(tool_calls) that triggered
				// this iteration, so the post-loop final LLM call sees a clean
				// history.
				state.Messages = state.Messages[:msgBeforeTools]
				if onTrace != nil {
					onTrace(NewTrace(sessionID, TracePhaseRepetition, false).
						setContent("Execution loop detected — terminating iteration"))
				}
				break
			}
		}

		// Scan tool responses for USER REJECTED / SECURITY BLOCKED and record denied targets
		// using the pre-computed targets from the LLM's original tool call input.
		// LangGraph best practice: when human-in-the-loop rejects, terminate the agent
		// immediately rather than allowing the LLM to try alternative approaches.
		terminatedByDenial := false
		for i := len(state.Messages) - 1; i >= 0; i-- {
			msg := state.Messages[i]
			if msg.Role != llms.ChatMessageTypeTool {
				break // past tool messages
			}
			for _, part := range msg.Parts {
				if tc, ok := part.(llms.ToolCallResponse); ok {
					if strings.Contains(tc.Content, "USER REJECTED:") ||
						strings.Contains(tc.Content, "SECURITY BLOCKED:") {
						terminatedByDenial = true
						// Use the pre-computed target from the LLM's original input,
						// NOT from the rejection message (which doesn't contain the original input).
						if tgt, exists := pendingDenialTargets[tc.ToolCallID]; exists {
							deniedTargets[tgt] = true
							logging.L().Warn("react_agent_denied_recorded",
								"session_id", sessionID,
								"tool", tc.Name,
								"tool_call_id", tc.ToolCallID,
								"target", tgt,
							)
						} else {
							// Fallback: use tool name as generic denial target
							targets := extractDenialTargets(tc.Name, extractInputFromRejection(tc.Content))
							for _, tgt := range targets {
								deniedTargets[tgt] = true
							}
							logging.L().Warn("react_agent_denied_recorded_fallback",
								"session_id", sessionID,
								"tool", tc.Name,
								"targets", targets,
							)
						}
					}
				}
			}
		}

		if terminatedByDenial {
			rejectionMsg := "操作已被拦截。根据安全策略，此操作已被阻止或您已拒绝此操作。该目标任务已被终止，我不会尝试其他替代方案。如需继续，请调整安全设置或提出新的任务。"
			state.Meta[metaKeyLastAnswer] = rejectionMsg
			state.Meta["denial_terminated"] = true
			state.Meta["denial_terminated_reason"] = "user or security policy denied current operation"
			logging.L().Warn("react_agent_terminated_by_denial",
				"session_id", sessionID,
				"iteration", iter+1,
			)
			if onTrace != nil {
				onTrace(NewTrace(sessionID, TracePhaseRepetition, false).
					setContent("Agent terminated: operation denied by user or security policy"))
			}
			if onAnswer != nil {
				onAnswer(rejectionMsg)
			}
			return state, nil
		}
	}

	// Max iterations — force final answer without tools
	if onStatus != nil {
		onStatus(NewStatus(sessionID, StatusMaxIterations, "已达最大迭代次数，强制生成回答..."))
	}
	logging.L().Warn("react_agent_max_iterations",
		"session_id", sessionID,
		"max_iterations", maxIterations,
	)

	finalHint := llms.TextParts(llms.ChatMessageTypeHuman,
		prompts.MustLoad("max_iterations_general.md"))
	state.Messages = append(state.Messages, finalHint)

	resp, err := a.llm.GenerateContent(ctx, state.Messages)
	if err != nil || len(resp.Choices) == 0 {
		state.Meta[metaKeyLastAnswer] = "Agent reached max iterations without finishing."
		return state, nil
	}

	answer := resp.Choices[0].Content
	if answer == "" {
		answer = "I've gathered extensive information but couldn't produce a concise answer."
	}
	state.Meta[metaKeyLastAnswer] = sanitizeLLMResponse(answer)
	return state, nil
}

// GetLLM exposes the underlying LLM for external use.
func (a *ReactAgent) GetLLM() llms.Model {
	return a.llm
}

// ---- Denied Operations Tracker ----

// extractDenialTargets extracts target keys from a tool call input for
// denied-operations tracking. These keys are used to match future tool
// calls against previously denied operations.
func extractDenialTargets(toolName, toolInput string) []string {
	switch toolName {
	case "file_delete", "file_write":
		// Track by normalized path — if user denied deleting X, also block writing to X
		p := cleanPathKey(toolInput)
		if p != "" {
			return []string{"file:" + p}
		}
	case "shell_exec":
		// Extract file targets from BOTH destructive AND write shell commands.
		// If user denied a shell command that writes/creates a file,
		// also block file_write for the same target.
		targets := extractShellFileTargets(toolInput)
		if len(targets) > 0 {
			results := make([]string, 0, len(targets))
			for _, t := range targets {
				results = append(results, "file:"+cleanPathKey(t))
			}
			return results
		}
		// Also track destructive network/system-level commands by intent
		if isDestructiveSystemCmd(toolInput) {
			return []string{"system:" + cleanPathKey(toolInput)}
		}
	case "code_exec":
		// Track any code execution that was denied
		return []string{"code:" + toolName}
	}
	// Generic: track by toolName + normalized input hash
	return []string{toolName + ":" + strings.TrimSpace(toolInput)}
}

// extractInputFromRejection tries to recover the original tool input from a
// USER REJECTED / SECURITY BLOCKED observation message.
func extractInputFromRejection(observation string) string {
	// The observation format is:
	//   USER REJECTED: Tool call 'file_delete' was explicitly rejected by the user: ...
	//   SECURITY BLOCKED: Tool call 'shell_exec' was denied by security policy: ...
	// The original input is not preserved in the rejection message.
	// Return empty — the denial tracking relies on the tool name and the
	// denial key extracted from the LLM's original tool call (which we captured
	// in the pre-execution check).
	return ""
}

// cleanPathKey normalizes a file path for comparison in the denied-targets set.
func cleanPathKey(input string) string {
	s := strings.TrimSpace(input)
	// Remove surrounding quotes
	s = strings.Trim(s, "\"'`")
	// Normalize separators
	s = strings.ReplaceAll(s, "\\", "/")
	// Lowercase for case-insensitive comparison on Windows
	s = strings.ToLower(s)
	return s
}

// extractShellFileTargets extracts file/directory paths from shell commands
// that delete, remove, OR create/write files. This prevents workarounds where
// a user rejects file_write but the LLM tries shell_exec("echo ... > file").
func extractShellFileTargets(cmd string) []string {
	cmdLower := strings.ToLower(strings.TrimSpace(cmd))
	var targets []string

	parts := strings.Fields(cmdLower)
	if len(parts) <= 1 {
		return nil
	}

	cmdName := parts[0]

	// --- Destructive commands ---
	switch cmdName {
	case "rm", "del", "rmdir", "rd", "erase":
		for _, p := range parts[1:] {
			if !strings.HasPrefix(p, "-") && !strings.HasPrefix(p, "/") {
				targets = append(targets, p)
			}
		}
	}

	// --- Write/create patterns ---
	// Match redirect operators (>, >>, | tee) that write to files.
	// These are common workarounds when file_write is denied.
	for _, opIdx := range redirectOperators(parts) {
		if opIdx+1 < len(parts) {
			target := parts[opIdx+1]
			// Exclude /dev/null and system paths
			if target != "/dev/null" && !strings.HasPrefix(target, "/dev/") {
				targets = append(targets, target)
			}
		}
	}

	// --- tee command (writes to files via pipe) ---
	if cmdName == "tee" || hasPipelineCommand(cmdLower, "tee") {
		for _, p := range parts[1:] {
			if p == "tee" {
				continue
			}
			if !strings.HasPrefix(p, "-") && !strings.HasPrefix(p, "|") {
				targets = append(targets, p)
			}
		}
	}

	// --- cp / mv / copy / move (can overwrite files) ---
	switch cmdName {
	case "cp", "mv", "move", "copy", "xcopy", "robocopy":
		for i := 1; i < len(parts); i++ {
			p := parts[i]
			if !strings.HasPrefix(p, "-") && !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "|") {
				// The last non-flag argument is typically the destination
				targets = append(targets, p)
			}
		}
	}

	return targets
}

// redirectOperators finds indices of shell redirect operators in a token slice.
func redirectOperators(parts []string) []int {
	var indices []int
	for i, p := range parts {
		switch p {
		case ">", ">>", ">|", "2>", "2>>", "&>", "1>", "1>>":
			indices = append(indices, i)
		}
	}
	return indices
}

// hasPipelineCommand checks if a pipeline contains a specific command.
func hasPipelineCommand(cmdLower, target string) bool {
	for _, seg := range strings.Split(cmdLower, "|") {
		trimmed := strings.TrimSpace(seg)
		if strings.HasPrefix(trimmed, target) || strings.HasPrefix(trimmed, target+" ") {
			return true
		}
	}
	return false
}

// isDestructiveSystemCmd checks if a shell command performs potentially
// dangerous system-level operations (shutdown, format, chmod 777, etc.).
func isDestructiveSystemCmd(cmd string) bool {
	cmdLower := strings.ToLower(strings.TrimSpace(cmd))
	dangerous := []string{
		"shutdown", "reboot", "halt", "poweroff",
		"format", "mkfs", "fdisk",
		"chmod 777", "chmod -R 777", "chmod 0777",
		"chown", "chgrp",
		"wget ", "curl ", "> /dev/",
	}
	for _, d := range dangerous {
		if strings.Contains(cmdLower, d) {
			return true
		}
	}
	return false
}
