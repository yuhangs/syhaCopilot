package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/tools"
	"github.com/tmc/langgraphgo/graph"

	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/prompts"
	"github.com/syha/syha-app/internal/security"
)

// unwrapToolInput 解包 langchaingo 框架包裹的 tool input。
// langchaingo 将所有非对象类型的工具参数包裹为 {"input": "原始参数"} 格式，
// 导致工具 Call 方法解析失败。此函数在框架调度层统一解包。
func unwrapToolInput(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return raw
	}
	// 尝试解析 {"input": ...} 包裹格式
	var wrapper struct {
		Input json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal([]byte(raw), &wrapper); err != nil || wrapper.Input == nil {
		return raw // 非包裹格式，原样返回
	}
	inner := strings.TrimSpace(string(wrapper.Input))
	// 如果内层还是 JSON 字符串（二次包裹），继续解包
	if len(inner) >= 2 && inner[0] == '"' {
		var str string
		if err := json.Unmarshal([]byte(inner), &str); err == nil {
			return str
		}
	}
	return inner
}

// ====================================================================
// Node implementations for langgraph-based agents.
// Each function conforms to the NodeFunc signature:
//
//	func(ctx context.Context, state State) (State, error)
//
// Node functions are pure state transformers — they read from State,
// call the LLM or execute tools, and return a new State. The graph
// runtime handles routing (simple/conditional edges).
// ====================================================================

// --- Agent Node (LLM call with tools) ---

// agentNodeConfig holds the configuration for building an agent node.
type agentNodeConfig struct {
	llm           llms.Model
	toolDefs      []llms.Tool
	nameToTool    map[string]tools.Tool
	systemPrompt  string
	onStreamToken func(token string)
	onThinking    func(think string)
	onStatus      func(status *StatusEvent)
	onTrace       func(trace *TraceEvent)
	sessionID     string
	usage         *TokenUsage
}

// makeAgentNode creates a langgraph node that calls the LLM with tool definitions.
// It appends the LLM's response (text + tool calls) to the message state.
// The conditional edge after this node checks choice.ToolCalls to determine
// whether to route to the tool_node or to END.
func makeAgentNode(cfg *agentNodeConfig) NodeFunc {
	return func(ctx context.Context, state State) (State, error) {
		// Emit status
		if cfg.onStatus != nil {
			cfg.onStatus(NewStatus(cfg.sessionID, StatusThinking, "正在思考..."))
		}

		var streamBuf strings.Builder
		t0 := time.Now()

		resp, err := cfg.llm.GenerateContent(ctx, state.Messages,
			llms.WithTools(cfg.toolDefs),
			llms.WithToolChoice("auto"),
			llms.WithStreamingFunc(func(sCtx context.Context, chunk []byte) error {
				if len(chunk) == 0 {
					return nil
				}
				chunkStr := string(chunk)

				// Extract <think> content for reasoning display
				thinkText := extractThinkTagContent(chunkStr)
				if thinkText != "" && cfg.onThinking != nil {
					cfg.onThinking(thinkText)
				}

				// Extract official reasoning_content (DeepSeek-R1)
				reasoningText := extractReasoningContent(chunk)
				if reasoningText != "" && cfg.onThinking != nil {
					cfg.onThinking(reasoningText)
				}

				streamBuf.Write(chunk)
				return nil
			}),
		)
		elapsed := time.Since(t0)

		if err != nil {
			return state, fmt.Errorf("agent LLM call: %w", err)
		}
		if len(resp.Choices) == 0 {
			return state, fmt.Errorf("no response from LLM")
		}

		choice := resp.Choices[0]
		accumulateUsage(cfg.usage, choice.GenerationInfo)

		// Emit reasoning trace
		if choice.Content != "" {
			cleanContent := sanitizeLLMResponse(choice.Content)
			if cfg.onTrace != nil {
				cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseLLMReasoning, false).
					setContent(cleanContent).
					setDurationMs(elapsed.Milliseconds()))
			}
		}

		// Forward text content (even during tool-calling rounds — users need to see reasoning)
		displayText := sanitizeThinkOutput(sanitizeLLMResponse(choice.Content))
		if displayText != "" && cfg.onStreamToken != nil {
			cfg.onStreamToken(displayText)
		}

		// Log response
		logging.L().Info("graph_agent_llm_response",
			"session_id", cfg.sessionID,
			"content_len", len(choice.Content),
			"num_tool_calls", len(choice.ToolCalls),
			"elapsed_ms", elapsed.Milliseconds(),
		)

		// Build assistant message with text + tool call parts
		assistantParts := make([]llms.ContentPart, 0, len(choice.ToolCalls)+1)
		if choice.Content != "" {
			assistantParts = append(assistantParts, llms.TextContent{Text: choice.Content})
		}
		for _, tc := range choice.ToolCalls {
			assistantParts = append(assistantParts, llms.ToolCall{
				ID:   tc.ID,
				Type: tc.Type,
				FunctionCall: &llms.FunctionCall{
					Name:      tc.FunctionCall.Name,
					Arguments: tc.FunctionCall.Arguments,
				},
			})
		}

		state.Messages = append(state.Messages, llms.MessageContent{
			Role:  llms.ChatMessageTypeAI,
			Parts: assistantParts,
		})

		// Store the raw stream buffer for potential use (text-only responses)
		_ = streamBuf

		return state, nil
	}
}

// --- Tool Node (executes tool calls from the last AI message) ---

// toolNodeConfig holds configuration for building a tool execution node.
type toolNodeConfig struct {
	nameToTool      map[string]tools.Tool
	onStatus        func(status *StatusEvent)
	onTrace         func(trace *TraceEvent)
	sessionID       string
	securityScan    *security.Scanner
	// confirmCallback is invoked when a tool call requires user confirmation.
	// It blocks until the user approves or denies the operation.
	// Returns (approved bool, reason string).
	confirmCallback func(toolName, toolInput, reason string) (bool, string)
}

// makeToolNode creates a langgraph node that executes all tool calls
// found in the last AI message and appends tool response messages.
func makeToolNode(cfg *toolNodeConfig) NodeFunc {
	return func(ctx context.Context, state State) (State, error) {
		lastMsg := state.Messages[len(state.Messages)-1]
		if lastMsg.Role != llms.ChatMessageTypeAI {
			return state, nil // no tool calls to execute
		}

		// Collect all ToolCall parts from the last AI message
		var toolCalls []llms.ToolCall
		for _, part := range lastMsg.Parts {
			if tc, ok := part.(llms.ToolCall); ok {
				toolCalls = append(toolCalls, tc)
			}
		}

		if len(toolCalls) == 0 {
			return state, nil
		}

		// Execute each tool and append results
		for _, tc := range toolCalls {
			toolName := tc.FunctionCall.Name
			toolInput := unwrapToolInput(tc.FunctionCall.Arguments)

			if cfg.onStatus != nil {
				cfg.onStatus(NewStatus(cfg.sessionID, StatusExecutingTool, fmt.Sprintf("正在执行工具: %s", toolName)))
			}

			toolStartTime := time.Now()

			// Emit tool call trace
			if cfg.onTrace != nil {
				cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseToolCall, false).
					setTool(toolName, toolInput))
			}

			// Security scan (if scanner is configured)
			var observation string
			if cfg.securityScan != nil {
				secResult := cfg.securityScan.ScanToolCall(toolName, toolInput, cfg.sessionID)
				switch secResult.Decision {
				case "denied":
					observation = fmt.Sprintf("SECURITY BLOCKED: Tool call '%s' was denied by security policy: %s. "+
						"DO NOT attempt to achieve the same goal using alternative tools or methods. "+
						"Inform the user that this operation is blocked for security reasons and ask them to adjust security settings if needed.",
						toolName, secResult.Reason)
					logging.L().Warn("graph_tool_denied",
						"session_id", cfg.sessionID,
						"tool", toolName,
						"risk_level", secResult.RiskLevel,
						"reason", secResult.Reason,
					)
				case "confirm_required":
					if cfg.confirmCallback != nil {
						approved, confirmReason := cfg.confirmCallback(toolName, toolInput, secResult.Reason)
						if !approved {
							observation = fmt.Sprintf("USER REJECTED: Tool call '%s' was explicitly rejected by the user: %s. "+
								"You MUST respect this decision. DO NOT attempt to achieve the same goal through other tools, alternative commands, "+
								"or indirect methods — the user has decided this operation should not proceed. "+
								"If the task requires this operation, explain to the user why and ask if they want to reconsider.",
								toolName, confirmReason)
							logging.L().Warn("graph_tool_rejected",
								"session_id", cfg.sessionID,
								"tool", toolName,
								"risk_level", secResult.RiskLevel,
								"reason", confirmReason,
							)
						}
						// If approved, observation stays empty → tool executes below
					} else {
						// No confirm callback configured → auto-allow (fallback)
						logging.L().Warn("graph_tool_confirm_required_no_callback",
							"session_id", cfg.sessionID,
							"tool", toolName,
							"risk_level", secResult.RiskLevel,
						)
					}
				}
			}

			// Execute tool if not denied
			if observation == "" {
				tool, ok := cfg.nameToTool[strings.ToUpper(toolName)]
				if !ok {
					observation = fmt.Sprintf("%s is not a valid tool, try another one", toolName)
				} else {
					obs, execErr := tool.Call(ctx, toolInput)
					elapsed := time.Since(toolStartTime)
					if execErr != nil {
						observation = fmt.Sprintf("Tool execution error: %v", execErr)
						logging.L().Error("graph_tool_error",
							"session_id", cfg.sessionID,
							"tool", toolName,
							"elapsed_ms", elapsed.Milliseconds(),
							"error", execErr,
						)
					} else {
						observation = obs
						logging.L().Info("graph_tool_result",
							"session_id", cfg.sessionID,
							"tool", toolName,
							"result_len", len(observation),
							"elapsed_ms", elapsed.Milliseconds(),
						)
					}
				}
			}

			// Append tool response message
			state.Messages = append(state.Messages, llms.MessageContent{
				Role: llms.ChatMessageTypeTool,
				Parts: []llms.ContentPart{llms.ToolCallResponse{
					ToolCallID: tc.ID,
					Name:       toolName,
					Content:    observation,
				}},
			})

			// Emit tool result trace
			isErr := strings.HasPrefix(observation, "Tool execution error:") ||
				strings.HasPrefix(observation, "Tool call denied")
			if cfg.onTrace != nil {
				cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseToolResult, false).
					setToolOutput(toolName, observation, isErr).
					setDurationMs(time.Since(toolStartTime).Milliseconds()))
			}
		}

		return state, nil
	}
}

// --- Conditional Routing Functions ---

// routeAfterAgent inspects the last AI message and returns:
//
//	"tools"  — if the message contains tool calls (route to tool_node)
//	"__end__" — if there are no tool calls (route to graph.END)
//
// This implements the langgraph "should_continue" conditional edge pattern.
func routeAfterAgent(ctx context.Context, state State) (string, error) {
	if len(state.Messages) == 0 {
		return graphEnd, nil
	}
	lastMsg := state.Messages[len(state.Messages)-1]
	if lastMsg.Role != llms.ChatMessageTypeAI {
		return graphEnd, nil
	}
	for _, part := range lastMsg.Parts {
		if _, ok := part.(llms.ToolCall); ok {
			return "tools", nil
		}
	}
	return graphEnd, nil
}

// routeAfterTools checks the iteration count stored in state.Meta and
// routes back to "agent" if under the limit, or to "__end__" if exceeded.
func routeAfterTools(maxIterations int) ConditionalFunc {
	return func(ctx context.Context, state State) (string, error) {
		iter, _ := state.Meta["iteration"].(int)
		if iter >= maxIterations {
			return graphEnd, nil
		}
		state.Meta["iteration"] = iter + 1
		return "agent", nil
	}
}

// graphEnd is the string used to match the langgraph END constant in path maps.
const graphEnd = graph.END

// Meta keys used in State.Meta
const (
	metaKeyIteration    = "iteration"
	metaKeyMaxIter      = "max_iterations"
	metaKeyUserInput    = "user_input"
	metaKeySessionID    = "session_id"
	metaKeyPlan         = "plan"
	metaKeyWorkerResults = "worker_results"
	metaKeyReflection   = "reflection"
	metaKeyNeedsReplan  = "needs_replan"
	metaKeyReplanIter   = "replan_iter"
	metaKeyMaxReplan    = "max_replan_rounds"
	metaKeyWorkerID     = "worker_id"
	metaKeyWorkerRole   = "worker_role"
	metaKeyLastAnswer   = "last_answer"
)

// ====================================================================
// Multi-Agent Supervisor Nodes
// ====================================================================

// supervisorPlanConfig configures the planning node.
type supervisorPlanConfig struct {
	llm          llms.Model
	toolList     []tools.Tool
	skillContext string
	onTrace      func(*TraceEvent)
	onStatus     func(*StatusEvent)
	onStreamToken func(string)
	sessionID    string
}

// makePlanNode creates a node that uses langgraph to decompose the user's task
// into sub-tasks. This replaces the old orchestrator.plan() method.
// It uses the LLM in its capacity as a "planner" — a specialized role within
// the langgraph supervisor pattern.
func makePlanNode(cfg *supervisorPlanConfig) NodeFunc {
	return func(ctx context.Context, state State) (State, error) {
		userInput, _ := state.Meta[metaKeyUserInput].(string)
		replanContext, _ := state.Meta[metaKeyReflection].(string)

		if cfg.onStatus != nil {
			if replanContext != "" {
				cfg.onStatus(NewStatus(cfg.sessionID, StatusReplanning, "反思未通过，正在重新规划..."))
			} else {
				cfg.onStatus(NewStatus(cfg.sessionID, StatusPlanning, "正在分析需求，制定执行计划..."))
			}
		}

		if cfg.onTrace != nil {
			cfg.onTrace(NewTrace(cfg.sessionID, TracePhasePlanning, true).
				setContent("Supervisor is planning — decomposing task into sub-tasks..."))
		}

		if cfg.onStreamToken != nil {
			if replanContext != "" {
				cfg.onStreamToken("\n\n---\n🔄 **质量改进** — 正在重新规划...\n")
			} else {
				cfg.onStreamToken("\n\n---\n🔍 **任务分析阶段** — 正在拆解需求...\n")
			}
		}

		plan, err := runPlanner(ctx, cfg.llm, userInput, cfg.toolList, cfg.skillContext, replanContext)
		if err != nil {
			return state, fmt.Errorf("planning: %w", err)
		}

		state.Meta[metaKeyPlan] = plan

		if cfg.onStatus != nil {
			cfg.onStatus(NewStatus(cfg.sessionID, StatusPlanCreated,
				fmt.Sprintf("计划创建完成: %d个子Agent", len(plan))))
		}

		if cfg.onTrace != nil {
			cfg.onTrace(NewTrace(cfg.sessionID, TracePhasePlanCreated, true).
				setWorkerCount(len(plan)).setPlan(plan))
		}

		if cfg.onStreamToken != nil {
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("📋 **执行计划** — 共 %d 个子任务：\n", len(plan)))
			for i, t := range plan {
				sb.WriteString(fmt.Sprintf("  %d. **%s**：%s\n", i+1, t.Role, t.Description))
			}
			sb.WriteString("\n开始按序执行各子任务...\n")
			cfg.onStreamToken(sb.String())
		}

		return state, nil
	}
}

// runPlanner is a reusable planning function that uses the LLM to decompose
// a task into sub-tasks. This implements the langgraph planner role pattern.
func runPlanner(
	ctx context.Context,
	llm llms.Model,
	userInput string,
	toolList []tools.Tool,
	skillContext string,
	replanContext string,
) ([]SubTask, error) {
	fileOutputHint := buildFileOutputHint(userInput)
	replanSection := buildReplanSection(replanContext)

	logging.L().Info("run_planner_start",
		"input_len", len(userInput),
		"tool_count", len(toolList),
		"is_replan", replanContext != "",
		"file_output_hint", fileOutputHint != "",
	)

	planPrompt, err := prompts.Render("planner.template.md", map[string]string{
		"userInput":     userInput,
		"toolNames":     toolNames(toolList),
		"fileOutputHint": fileOutputHint,
		"replanSection":  replanSection,
	})
	if err != nil {
		return nil, fmt.Errorf("planner template: %w", err)
	}

	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, prompts.MustLoad("planner_system.md")),
		llms.TextParts(llms.ChatMessageTypeHuman, planPrompt),
	}

	resp, err := llm.GenerateContent(ctx, messages, llms.WithTemperature(0.3), llms.WithJSONMode())
	if err != nil {
		return nil, fmt.Errorf("planner LLM: %w", err)
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no response from planner")
	}

	content := sanitizeLLMResponse(resp.Choices[0].Content)
	logging.L().Info("run_planner_llm_response",
		"content_len", len(content),
	)
	extracted := extractJSON(content)
	tasks, err := parsePlan(extracted)
	if err != nil {
		logging.L().Error("run_planner_parse_failed",
			"error", err,
			"extracted_len", len(extracted),
		)
		return nil, err
	}
	logging.L().Info("run_planner_done",
		"num_tasks", len(tasks),
	)
	return tasks, nil
}

// buildFileOutputHint generates a hint for the planner when the user requests file outputs.
func buildFileOutputHint(userInput string) string {
	intent := detectFileOutputIntent(userInput)
	if intent == "" {
		return ""
	}
	// 🔧 上传任务不应要求"创建文件到磁盘"
	if strings.Contains(strings.ToLower(userInput), "上传") ||
		strings.Contains(strings.ToLower(userInput), "upload") {
		return prompts.MustRender("file_output_upload_hint.template.md", map[string]string{
			"intent": intent,
		})
	}
	return prompts.MustRender("file_output_disk_hint.template.md", map[string]string{
		"intent": intent,
	})
}

// buildReplanSection generates replan guidance from previous reflection feedback.
func buildReplanSection(replanContext string) string {
	if replanContext == "" {
		return ""
	}
	return prompts.MustRender("replan_section.template.md", map[string]string{
		"replanContext": replanContext,
	})
}

// ====================================================================
// Worker node: executes a single worker agent within the supervisor
// ====================================================================

// workerNodeConfig configures a single worker execution node.
type workerNodeConfig struct {
	llm           llms.Model
	toolDefs      []llms.Tool
	nameToTool    map[string]tools.Tool
	onStreamToken func(string)
	onThinking    func(string)
	onStatus      func(*StatusEvent)
	onTrace       func(*TraceEvent)
	sessionID     string
	securityScan  *security.Scanner
}

// makeWorkerNode creates a langgraph node that executes a single worker agent.
// The worker's task description is read from state.Meta.
// Results are stored back into state.Meta["worker_results"].
func makeWorkerNode(cfg *workerNodeConfig) NodeFunc {
	return func(ctx context.Context, state State) (State, error) {
		workerID, _ := state.Meta[metaKeyWorkerID].(string)
		workerRole, _ := state.Meta[metaKeyWorkerRole].(string)
		plan, _ := state.Meta[metaKeyPlan].([]SubTask)
		userInput, _ := state.Meta[metaKeyUserInput].(string)
		skillContext, _ := state.Meta["skill_context"].(string)
		availableSkills, _ := state.Meta["available_skills"].(string)

		// Find the task description for this worker
		var taskDesc string
		for _, t := range plan {
			if t.ID == workerID {
				taskDesc = t.Description
				workerRole = t.Role
				state.Meta[metaKeyWorkerRole] = t.Role
				break
			}
		}

		// Build previous worker context
		prevResults, _ := state.Meta[metaKeyWorkerResults].(map[string]string)
		prevContext := buildPrevWorkerContext(plan, prevResults)

		// Emit status
		if cfg.onStatus != nil {
			cfg.onStatus(NewStatus(cfg.sessionID, StatusWorkerRunning,
				fmt.Sprintf("%s 开始执行...", workerRole)))
		}

		if cfg.onTrace != nil {
			cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseWorkerStart, true).
				setWorkerID(workerID).setWorkerRole(workerRole).
				setContent(fmt.Sprintf("Worker '%s' starting: %s", workerRole, taskDesc)))
		}

		if cfg.onStreamToken != nil {
			cfg.onStreamToken(fmt.Sprintf("\n---\n⚙️ **%s** 开始执行：%s\n", workerRole, taskDesc))
		}

		// Build worker system prompt
		browserHint, _ := state.Meta["browser_context_hint"].(string)
		systemPrompt := buildWorkerSystemPrompt(workerRole, taskDesc, prevContext, skillContext, availableSkills, browserHint, cfg.toolDefs)

		// Extract and inject denied-targets context from graph state
		// so the worker LLM knows what operations are permanently off-limits.
		var deniedTargetsOut map[string]bool
		if raw, ok := state.Meta["denied_targets"]; ok {
			if dt, ok := raw.(map[string]bool); ok {
				deniedTargetsOut = dt
			}
		}
		if deniedTargetsOut == nil {
			deniedTargetsOut = make(map[string]bool)
		}
		if len(deniedTargetsOut) > 0 {
			var targets []string
			for t := range deniedTargetsOut {
				targets = append(targets, t)
			}
			systemPrompt += fmt.Sprintf(
				"\n\n## ⛔ 永久封锁规则（不可试探、不可绕过）\n"+
					"以下操作已被用户明确拒绝或安全策略阻止。你**绝对不可以**尝试实现相同的任务目标，"+
					"也不可以通过其他工具或方法变相绕过。请向用户说明该操作被阻止，并跳过此子任务。\n"+
					"拒绝列表：%s",
				strings.Join(targets, "、"),
			)
		}

		// Extract confirmCallback from graph state (set by supervisor.Run)
		var confirmCB func(string, string, string) (bool, string)
		if cb, ok := state.Meta["confirm_callback"]; ok {
			if f, ok := cb.(func(string, string, string) (bool, string)); ok {
				confirmCB = f
			}
		}

		// Extract max worker iterations from graph state (set by supervisor)
		maxWorkerIters := 12
		if raw, ok := state.Meta["max_worker_iters"]; ok {
			if m, ok := raw.(int); ok && m > 0 {
				maxWorkerIters = m
			}
		}

		// Run worker agent loop using the same React pattern
		result, err := runWorkerLoop(ctx, cfg.llm, cfg.toolDefs, cfg.nameToTool,
			systemPrompt, taskDesc, userInput,
			cfg.onStreamToken, cfg.onThinking, cfg.onStatus, cfg.onTrace,
			cfg.sessionID, workerID, workerRole,
			cfg.securityScan, confirmCB, &deniedTargetsOut, maxWorkerIters, nil)
		if err != nil {
			return state, fmt.Errorf("worker %s: %w", workerID, err)
		}

		// Store result
		if prevResults == nil {
			prevResults = make(map[string]string)
		}
		prevResults[workerID] = result
		state.Meta[metaKeyWorkerResults] = prevResults
		state.Meta[metaKeyLastAnswer] = result
		// Propagate denied targets back to graph state so subsequent workers
		// in the same replan round inherit the same restrictions.
		state.Meta["denied_targets"] = deniedTargetsOut

		if cfg.onTrace != nil {
			cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseWorkerComplete, true).
				setWorkerID(workerID).setWorkerRole(workerRole).
				setContent(fmt.Sprintf("Worker completed. Result: %d chars", len(result))))
		}

		return state, nil
	}
}

// buildPrevWorkerContext builds a context string from previous worker results.
// For browser workers, it extracts key structural information (URL, title,
// page structure) to avoid the next worker having to re-snapshot the same page.
func buildPrevWorkerContext(plan []SubTask, results map[string]string) string {
	if len(results) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n\n## 前序 Worker 执行结果：\n")
	for _, t := range plan {
		if r, ok := results[t.ID]; ok {
			// Check if this was a browser worker — extract structural info
			roleLower := strings.ToLower(t.Role)
			isBrowserWorker := strings.Contains(roleLower, "浏览器") ||
				strings.Contains(roleLower, "信息收集") ||
				strings.Contains(roleLower, "browser") ||
				strings.Contains(roleLower, "scout")
			if isBrowserWorker {
				// For browser workers, include a larger portion of the result
				// since it contains page structure that the next worker needs
				sb.WriteString(fmt.Sprintf("\n### %s（%s）【浏览器采集数据】：\n%s\n", t.ID, t.Role, truncate(r, 4000)))
			} else {
				sb.WriteString(fmt.Sprintf("\n### %s（%s）：\n%s\n", t.ID, t.Role, truncate(r, 2000)))
			}
		}
	}
	sb.WriteString("\n")
	sb.WriteString(prompts.MustLoad("worker_context_tail.md"))
	return sb.String()
}

// ====================================================================
// Browser task fast path — pre-scan + optimized prompt
// ====================================================================

// preScanResult holds the auto-gathered browser context before the first
// LLM call in browser tasks. This eliminates the need for the LLM to spend
// turns on list_tabs + snapshot — a ~6-10s saving per worker.
type preScanResult struct {
	TabSummary    string // formatted tab list for system message injection
	SnapshotText  string // snapshot summary for context
	TabCount      int    // number of open tabs
}

// preScanBrowser performs an automatic browser context scan before the LLM is
// invoked. It calls list_tabs and snapshot programmatically and returns the
// formatted results for injection as system messages.
// This is the #1 optimization — eliminates 2-3 LLM thinking rounds.
func preScanBrowser(nameToTool map[string]tools.Tool) *preScanResult {
	result := &preScanResult{}

	// Step 1: list all tabs
	if tabTool, ok := nameToTool["browser_list_tabs"]; ok {
		tabResult, err := tabTool.Call(context.Background(), "{}")
		if err == nil && tabResult != "" {
			var tabData struct {
				TotalTabs int                 `json:"total_tabs"`
				Tabs      []map[string]string `json:"tabs"`
			}
			if json.Unmarshal([]byte(tabResult), &tabData) == nil {
			result.TabCount = tabData.TotalTabs
			var sb strings.Builder
			sb.WriteString(prompts.MustRender("browser_prescan_tab_header.template.md", map[string]string{
				"tabCount": fmt.Sprintf("%d", tabData.TotalTabs),
			}))
			sb.WriteString("\n")
			for _, t := range tabData.Tabs {
				activeMark := ""
				if t["is_active"] == "true" {
					activeMark = " ◀◀◀ 当前活动"
				}
				sb.WriteString(fmt.Sprintf("  [%s] %s — %s%s\n",
					t["index"], t["title"], t["url"], activeMark))
			}
			if tabData.TotalTabs > 1 {
				sb.WriteString("\n" + prompts.MustLoad("browser_tab_iron_rule.md") + "\n")
			}
			result.TabSummary = sb.String()
			}
		}
	}

	// Step 2: snapshot current page
	if snapTool, ok := nameToTool["browser_snapshot"]; ok {
		snapResult, err := snapTool.Call(context.Background(), `{"force": false}`)
		if err == nil && snapResult != "" {
			// Truncate huge snapshots to avoid overwhelming the prompt
			if len(snapResult) > 6000 {
				snapResult = snapResult[:6000] + "\n...(snapshot truncated for brevity, use browser_snapshot for full data)"
			}
			result.SnapshotText = prompts.MustRender("browser_prescan_snapshot.template.md", map[string]string{
				"hint":     prompts.MustLoad("browser_prescan_snapshot_hint.md"),
				"snapshot": snapResult,
			})
		}
	}

	return result
}

// buildBrowserFastPrompt builds an ultra-compact (~40 line) system prompt
// optimized exclusively for browser operations. Compared to the normal
// ~130 line prompt, this reduces LLM first-token latency by ~0.5-1s per turn,
// and eliminates irrelevant instructions about file/code/skill operations.
func buildBrowserFastPrompt(userInput string) string {
	return prompts.MustRender("browser_fast.template.md", map[string]string{
		"userInput": userInput,
	})
}

// buildEmailFastPrompt builds an ultra-compact system prompt optimized
// exclusively for email operations. Compared to the normal system prompt,
// this enforces a strict pipeline: search → get message → (attachments?) → summarize.
// This prevents the Planner from creating overlapping workers that all search emails.
func buildEmailFastPrompt(userInput string) string {
	return prompts.MustRender("email_fast.template.md", map[string]string{
		"userInput": userInput,
	})
}

// buildWorkerSystemPrompt constructs a worker's system prompt.
func buildWorkerSystemPrompt(role, desc, prevContext, skillContext, availableSkills, browserContext string, toolDefs []llms.Tool) string {
	var bcSection string
	if browserContext != "" {
		bcSection = prompts.MustRender("worker_browser_context.template.md", map[string]string{
			"browserContext": browserContext,
		})
	}

	// Detect if this worker is a "结果汇报/合成" role — they should NOT re-execute or verify
	reporterHint := ""
	roleLower := strings.ToLower(role)
	if strings.Contains(roleLower, "汇报") || strings.Contains(roleLower, "合成") ||
		strings.Contains(roleLower, "总结") || strings.Contains(roleLower, "reporter") ||
		strings.Contains(roleLower, "synthesize") {
		reporterHint = prompts.MustLoad("reporter_hint.md")
	}

	result, err := prompts.Render("worker_system.template.md", map[string]string{
		"role":             role,
		"desc":             desc,
		"prevContext":      prevContext,
		"reporterHint":     reporterHint,
		"skillContext":     skillContext,
		"availableSkills":  availableSkills,
		"toolDescriptions": toolDescriptions(toolDefs),
		"browserContext":   bcSection,
	})
	if err != nil {
		logging.L().Error("build_worker_system_prompt_failed", "error", err)
		return ""
	}
	return result
}

// runWorkerLoop executes a worker's React-style agent loop.
// deniedTargetsOut receives the set of operations denied during execution,
// allowing the supervisor to propagate these across workers.
func runWorkerLoop(
	ctx context.Context,
	llm llms.Model,
	toolDefs []llms.Tool,
	nameToTool map[string]tools.Tool,
	systemPrompt, taskDesc, userInput string,
	onStreamToken func(string),
	onThinking func(string),
	onStatus func(*StatusEvent),
	onTrace func(*TraceEvent),
	sessionID, workerID, workerRole string,
	securityScan *security.Scanner,
	confirmCallback func(toolName, toolInput, reason string) (bool, string),
	deniedTargetsOut *map[string]bool,
	maxIters int, // 从配置传入，替代硬编码默认值；≤0 时使用兜底值 12
	// Optional output: populated with toolName → callCount map.
	// When non-nil, the caller receives the worker's actual tool call history
	// (e.g. {"browser_snapshot": 2, "browser_click": 3}) regardless of what
	// text the worker returns. This is critical for supervisor reflection to
	// distinguish "worker verified via tools" from "worker just guessed".
	toolCallHistoryOut *map[string]int,
) (string, error) {
	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, systemPrompt),
		llms.TextParts(llms.ChatMessageTypeHuman, taskDesc),
	}

	// ========== 🔺 程序化强制标签页检查 ==========
	// 不依赖 LLM 自觉调用 browser_list_tabs，而是在 Worker 启动前自动调用，
	// 把结果作为独立的系统消息注入，确保 LLM 能看到所有标签页信息。
	// 这解决了 deepseek-v4-flash 不遵循 prompt 指令的问题。
	if tabTool, hasTabTool := nameToTool["browser_list_tabs"]; hasTabTool {
		tabResult, tabErr := tabTool.Call(ctx, "{}")
		if tabErr == nil && tabResult != "" {
			// 尝试解析 tab 列表，判断是否有多标签页
			var tabData struct {
				TotalTabs int `json:"total_tabs"`
				Tabs      []map[string]string `json:"tabs"`
			}
			if json.Unmarshal([]byte(tabResult), &tabData) == nil && tabData.TotalTabs > 1 {
				// 构建醒目的标签页列表
				var tabSummary strings.Builder
				tabSummary.WriteString(fmt.Sprintf(
					"🔺🔺🔺 【系统自动检测 — 请先阅读！】\n"+
					"浏览器当前打开了 %d 个标签页。在开始执行任何浏览器操作之前，\n"+
					"请仔细查看以下标签页列表，确认你的目标页面是否已在其中：\n\n",
					tabData.TotalTabs,
				))
				for _, t := range tabData.Tabs {
					activeMark := ""
					if t["is_active"] == "true" {
						activeMark = " ◀◀◀ 当前活动标签页"
					}
					tabSummary.WriteString(fmt.Sprintf("  [%s] %s — %s%s\n",
						t["index"], t["title"], t["url"], activeMark))
				}
				tabSummary.WriteString("\n" +
					"🔺 铁律（必须遵守）：\n" +
					"  1. 如果目标页面已在上述列表中 → 必须使用 browser_switch_tab({index: N}) 切换过去\n" +
					"  2. 严禁使用 browser_navigate 重新打开已存在的页面！\n" +
					"  3. 只有确认目标页面不在任何 tab 中时，才可以使用 browser_navigate\n" +
					"  4. 切换 tab 后必须调用 browser_snapshot 确认页面内容\n")

				// 把 tab 信息作为第一条系统消息，放在最前面
				messages = append([]llms.MessageContent{
					llms.TextParts(llms.ChatMessageTypeSystem, tabSummary.String()),
				}, messages...)

				logging.L().Info("worker_auto_tab_check_injected",
					"session_id", sessionID,
					"worker_id", workerID,
					"tab_count", tabData.TotalTabs,
				)
			}
		}
	}

	// Auto-inject current page snapshot for browser workers.
	// This eliminates 1 LLM thinking round per worker — instead of the LLM
	// calling snapshot to understand the page, it gets the snapshot upfront.
	if _, hasBrowserTools := nameToTool["browser_snapshot"]; hasBrowserTools {
		if snapTool, ok := nameToTool["browser_snapshot"]; ok {
			snapResult, snapErr := snapTool.Call(ctx, `{"force": false}`)
			if snapErr == nil && snapResult != "" {
				// Truncate large snapshots to avoid overwhelming the context
				if len(snapResult) > 5000 {
					snapResult = snapResult[:5000] + "\n...(truncated, use browser_snapshot for full data)"
				}
				snapMsg := fmt.Sprintf(
					"🔺🔺🔺 【系统自动扫描 — 当前页面快照】\n"+
						"以下是你当前所在页面的内容和可交互元素。请先理解页面状态再决定操作：\n\n%s",
					snapResult,
				)
				// Insert as a high-priority system message (after tab info if present)
				messages = append([]llms.MessageContent{
					llms.TextParts(llms.ChatMessageTypeSystem, snapMsg),
				}, messages...)

				logging.L().Info("worker_auto_snapshot_injected",
					"session_id", sessionID,
					"worker_id", workerID,
					"snapshot_len", len(snapResult),
				)
			}
		}
	}

	callHistory := make(map[string]int)
	// 🔧 独立计数：只按 toolName 统计（不含 input），供 Reflection 证据使用
	// callHistory 用 toolName:input 作为 key 做重复检测，不适合做证据输出
	toolNameCounts := make(map[string]int)
	// Track whether the model has ever produced a valid tool call across all
	// iterations. If the loop ends without a single tool call, the model is
	// likely hallucinating (e.g. Qwen producing text-only responses).
	hasExecutedTools := false
	// Capture the tool call history for the caller via the output parameter.
	// This is used by the supervisor's reflection step so it knows which tools
	// the worker actually invoked, rather than guessing from the final text.
	if toolCallHistoryOut != nil {
		defer func() {
			*toolCallHistoryOut = make(map[string]int)
			for k, v := range toolNameCounts {
				(*toolCallHistoryOut)[k] = v
			}
		}()
	}
	// Initialize denied-targets from the supervisor's shared map so this worker
	// sees denials from previous workers and can propagate new ones back.
	var deniedTargets map[string]bool
	if deniedTargetsOut != nil && *deniedTargetsOut != nil {
		deniedTargets = *deniedTargetsOut // share the supervisor's map
	} else {
		deniedTargets = make(map[string]bool)
		if deniedTargetsOut != nil {
			*deniedTargetsOut = deniedTargets
		}
	}
	// Use config-provided maxIters; fall back to 12 for safety.
	// Browser tasks like quizzes with many items need more iterations —
	// the default of 12 is too low for 30+ questions. Users can adjust
	// this via Settings → Agent 行为 → 最大迭代步数.
	if maxIters <= 0 {
		maxIters = 15
	}

	logging.L().Info("run_worker_loop_start",
		"session_id", sessionID,
		"worker_id", workerID,
		"worker_role", workerRole,
		"tool_count", len(toolDefs),
		"max_iters", maxIters,
	)

	for iter := 0; iter < maxIters; iter++ {
		select {
		case <-ctx.Done():
			return "Worker 已被取消", nil
		default:
		}

		var streamBuf strings.Builder

		if onStatus != nil {
			onStatus(NewStatus(sessionID, StatusWorkerThinking,
				fmt.Sprintf("%s 思考 (第%d轮)...", workerRole, iter+1)))
		}
		logging.L().Info("run_worker_loop_thinking",
			"session_id", sessionID,
			"worker_id", workerID,
			"iteration", iter+1,
			"msg_count", len(messages),
		)

		resp, err := llm.GenerateContent(ctx, messages,
			llms.WithTools(toolDefs),
			llms.WithToolChoice("auto"),
			llms.WithTemperature(0.5),
			llms.WithStreamingFunc(func(sCtx context.Context, chunk []byte) error {
				if len(chunk) > 0 {
					thinkText := extractReasoningContent(chunk)
					if thinkText != "" && onThinking != nil {
						onThinking(thinkText)
					}
					streamBuf.Write(chunk)
				}
				return nil
			}),
		)
		if err != nil {
			return fmt.Sprintf("Worker 执行出错: %v", err), nil
		}
		if len(resp.Choices) == 0 {
			return "Worker LLM 无响应", nil
		}

		choice := resp.Choices[0]

		// Emit reasoning trace
		if choice.Content != "" {
			cleanContent := sanitizeLLMResponse(choice.Content)
			if onTrace != nil {
				onTrace(NewTrace(sessionID, TracePhaseWorkerReasoning, true).
					setWorkerID(workerID).setWorkerRole(workerRole).
					setIteration(iter).setContent(cleanContent))
			}
		}

		// Forward text
		if choice.Content != "" && onStreamToken != nil {
			displayText := sanitizeThinkOutput(sanitizeLLMResponse(choice.Content))
			if displayText != "" {
				onStreamToken(displayText)
			}
		}

		// No tool calls → done (only if the worker has already called tools in
		// a previous iteration). If the FIRST iteration returns no tool calls,
		// the worker either legitimately concluded there is nothing to do
		// (e.g. "no files found, nothing to upload") OR the model is
		// hallucinating. Return the text as the result and let the
		// supervisor's reflection step decide whether the output is sufficient.
		if len(choice.ToolCalls) == 0 {
			logging.L().Info("run_worker_loop_done",
				"session_id", sessionID,
				"worker_id", workerID,
				"iteration", iter+1,
				"result_len", len(choice.Content),
				"has_prior_tool_calls", hasExecutedTools,
			)
			if !hasExecutedTools {
				logging.L().Warn("run_worker_loop_no_tools_ever",
					"session_id", sessionID,
					"worker_id", workerID,
					"worker_role", workerRole,
					"iteration", iter+1,
					"content_preview", truncate(choice.Content, 200),
					"note", "worker returned text without calling any tool —"+
						" may be a legitimate 'nothing to do' conclusion or a model limitation",
				)
			}
			// Return the actual text as the worker result. The supervisor's
			// reflection step will evaluate whether this constitutes a
			// sufficient answer for the task.
			return sanitizeThinkOutput(sanitizeLLMResponse(choice.Content)), nil
		}

		logging.L().Info("run_worker_loop_tool_calls",
			"session_id", sessionID,
			"worker_id", workerID,
			"iteration", iter+1,
			"num_tool_calls", len(choice.ToolCalls),
		)

		// Add assistant message
		assistantParts := make([]llms.ContentPart, 0, len(choice.ToolCalls)+1)
		if choice.Content != "" {
			assistantParts = append(assistantParts, llms.TextContent{Text: choice.Content})
		}
		for _, tc := range choice.ToolCalls {
			assistantParts = append(assistantParts, llms.ToolCall{
				ID:   tc.ID,
				Type: tc.Type,
				FunctionCall: &llms.FunctionCall{
					Name:      tc.FunctionCall.Name,
					Arguments: tc.FunctionCall.Arguments,
				},
			})
		}
		messages = append(messages, llms.MessageContent{
			Role:  llms.ChatMessageTypeAI,
			Parts: assistantParts,
		})

		// Execute tools
		for _, tc := range choice.ToolCalls {
			toolName := tc.FunctionCall.Name
			toolInput := unwrapToolInput(tc.FunctionCall.Arguments)

			// Pre-compute denial targets from the LLM's original input BEFORE execution.
			// This ensures we track exact targets even if the observation message doesn't
			// contain the original input (e.g., "USER REJECTED: ..." messages).
			pendingTargets := extractDenialTargets(toolName, toolInput)

			// Check if any of the proposed targets were previously denied.
			// LangGraph best practice: when human rejects, terminate the worker
			// immediately rather than allowing it to try workarounds.
			denialDetected := false
			for _, tgt := range pendingTargets {
				if deniedTargets[tgt] {
					denialDetected = true
					logging.L().Warn("worker_denied_retry",
						"session_id", sessionID,
						"worker_id", workerID,
						"iteration", iter+1,
						"tool", toolName,
						"target", tgt,
					)
					break
				}
			}
			if denialDetected {
				// Terminate worker immediately — do NOT let LLM try workarounds
				if deniedTargetsOut != nil {
					for _, tgt := range pendingTargets {
						(*deniedTargetsOut)[tgt] = true
					}
				}
				logging.L().Warn("worker_terminated_by_denial",
					"session_id", sessionID,
					"worker_id", workerID,
					"iteration", iter+1,
				)
				return fmt.Sprintf("[Worker %s 已终止] 检测到尝试重新执行已被拒绝的操作。该任务目标已被永久阻止。",
					workerRole), nil
			}

			// Repetition detection (only if not already blocked by denial)
			repKey := toolName + ":" + toolInput
			callHistory[repKey]++
			// 🔧 同时增加纯 toolName 计数，供 Reflection 证据使用
			toolNameCounts[toolName]++
			if callHistory[repKey] > 3 {
				messages = append(messages, llms.MessageContent{
					Role: llms.ChatMessageTypeTool,
					Parts: []llms.ContentPart{llms.ToolCallResponse{
						ToolCallID: tc.ID, Name: toolName,
						Content: "已重复调用此工具多次，请尝试其他方法。",
					}},
				})
				continue
			}

			if onStatus != nil {
				onStatus(NewStatus(sessionID, StatusWorkerToolCall,
					fmt.Sprintf("%s 执行工具: %s", workerRole, toolName)))
			}

			if onTrace != nil {
				onTrace(NewTrace(sessionID, TracePhaseWorkerToolCall, true).
					setWorkerID(workerID).setWorkerRole(workerRole).
					setIteration(iter).setTool(toolName, toolInput))
			}

			tool, ok := nameToTool[strings.ToUpper(toolName)]
			var observation string
			if !ok {
				observation = fmt.Sprintf("Tool '%s' not found", toolName)
			} else {
				// Security scan before tool execution
				blocked := false
				terminateNow := false
				terminateReason := ""
				if securityScan != nil {
					secResult := securityScan.ScanToolCall(toolName, toolInput, sessionID)
					switch secResult.Decision {
					case "denied":
						observation = fmt.Sprintf("SECURITY BLOCKED: Tool call '%s' was denied by security policy: %s. "+
							"DO NOT attempt to achieve the same goal using alternative tools or methods. "+
							"Inform the user that this operation is blocked for security reasons.",
							toolName, secResult.Reason)
						blocked = true
						terminateNow = true
						terminateReason = "security policy denied operation"
						// Record denied targets using pre-computed values from LLM input
						for _, tgt := range pendingTargets {
							deniedTargets[tgt] = true
						}
						logging.L().Warn("worker_tool_denied",
							"session_id", sessionID,
							"worker_id", workerID,
							"tool", toolName,
							"risk_level", secResult.RiskLevel,
							"denied_targets", pendingTargets,
						)
					case "confirm_required":
						if confirmCallback != nil {
							approved, confirmReason := confirmCallback(toolName, toolInput, secResult.Reason)
							if !approved {
								observation = fmt.Sprintf("USER REJECTED: Tool call '%s' was explicitly rejected by the user: %s. "+
									"You MUST respect this decision. DO NOT attempt to achieve the same goal through other tools or methods. "+
									"Explain to the user why this operation was needed and ask if they want to reconsider.",
									toolName, confirmReason)
								blocked = true
								terminateNow = true
								terminateReason = "user rejected operation"
								// Record denied targets using pre-computed values from LLM input
								for _, tgt := range pendingTargets {
									deniedTargets[tgt] = true
								}
								logging.L().Warn("worker_tool_rejected",
									"session_id", sessionID,
									"worker_id", workerID,
									"tool", toolName,
									"denied_targets", pendingTargets,
								)
							}
						}
					}
				}

				if !blocked {
				obs, execErr := tool.Call(ctx, toolInput)
				if execErr != nil {
					logging.L().Error("worker_tool_error",
						"session_id", sessionID,
						"worker_id", workerID,
						"tool", toolName,
						"input", toolInput,
						"iteration", iter+1,
						"error", execErr,
					)
					observation = fmt.Sprintf("Error: %v", execErr)
				} else {
					observation = obs
					hasExecutedTools = true

					// 🔍 埋点：browser_upload 和 browser_exec_js 工具调用后的详情
					if toolName == "browser_upload" {
						logging.L().Info("perf_worker_browser_upload_done",
							"session_id", sessionID,
							"worker_id", workerID,
							"worker_role", workerRole,
							"iteration", iter+1,
							"observation_len", len(observation),
							"observation_preview", truncate(observation, 300),
						)
					}
					if toolName == "browser_exec_js" {
						logging.L().Info("perf_worker_browser_exec_js_done",
							"session_id", sessionID,
							"worker_id", workerID,
							"worker_role", workerRole,
							"iteration", iter+1,
							"observation_len", len(observation),
							"observation_preview", truncate(observation, 300),
						)
					}

					logging.L().Info("worker_tool_success",
						"session_id", sessionID,
						"worker_id", workerID,
						"tool", toolName,
						"result_len", len(observation),
					)
				}
			}

				// Terminate worker immediately on denial/rejection rather than
				// continuing the loop and letting the LLM try workarounds.
				if terminateNow {
					// Append the rejection message so the supervisor can see what happened
					messages = append(messages, llms.MessageContent{
						Role: llms.ChatMessageTypeTool,
						Parts: []llms.ContentPart{llms.ToolCallResponse{
							ToolCallID: tc.ID, Name: toolName, Content: observation,
						}},
					})
					// Propagate denied targets to supervisor
					if deniedTargetsOut != nil {
						for tgt := range deniedTargets {
							(*deniedTargetsOut)[tgt] = true
						}
					}
					logging.L().Warn("worker_terminated_by_block",
						"session_id", sessionID,
						"worker_id", workerID,
						"reason", terminateReason,
						"iteration", iter+1,
					)
					return fmt.Sprintf("[Worker %s 已终止] 操作被阻止: %s。请检查安全策略或调整任务。",
						workerRole, terminateReason), nil
				}
			}

			messages = append(messages, llms.MessageContent{
				Role: llms.ChatMessageTypeTool,
				Parts: []llms.ContentPart{llms.ToolCallResponse{
					ToolCallID: tc.ID, Name: toolName, Content: observation,
				}},
			})
		}
	}

	// Max iterations — force final answer
	finalHint := llms.TextParts(llms.ChatMessageTypeHuman,
		prompts.MustLoad("max_iterations_general.md"))
	messages = append(messages, finalHint)
	resp, err := llm.GenerateContent(ctx, messages)
	if err != nil || len(resp.Choices) == 0 {
		return "Worker 达到最大迭代次数但未完成", nil
	}
	return sanitizeLLMResponse(resp.Choices[0].Content), nil
}

// ====================================================================
// Reflection Node
// ====================================================================

// reflectNodeConfig configures the reflection node.
type reflectNodeConfig struct {
	llm          llms.Model
	onTrace      func(*TraceEvent)
	onStatus     func(*StatusEvent)
	onStreamToken func(string)
	sessionID    string
}

// makeReflectNode creates a node that evaluates worker results and decides
// whether replanning is needed. This implements the langgraph reflection pattern.
func makeReflectNode(cfg *reflectNodeConfig) NodeFunc {
	return func(ctx context.Context, state State) (State, error) {
		userInput, _ := state.Meta[metaKeyUserInput].(string)
		plan, _ := state.Meta[metaKeyPlan].([]SubTask)
		workerResults, _ := state.Meta[metaKeyWorkerResults].(map[string]string)

		if cfg.onStatus != nil {
			cfg.onStatus(NewStatus(cfg.sessionID, StatusReflecting, "正在评估执行结果..."))
		}

		if cfg.onTrace != nil {
			cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseReflection, true).
				setContent("Supervisor reflecting on worker results..."))
		}

		// Build reflection prompt
		var sb strings.Builder
		sb.WriteString("## Task Plan\n")
		for _, t := range plan {
			sb.WriteString(fmt.Sprintf("- [%s] %s: %s\n", t.ID, t.Role, t.Description))
		}
		sb.WriteString("\n## Worker Results\n")
		for _, t := range plan {
			result := workerResults[t.ID]
			sb.WriteString(fmt.Sprintf("\n### %s (%s):\n%s\n", t.ID, t.Role, truncate(result, 3000)))
		}

		reflectPrompt, err := prompts.Render("reflection_simple.template.md", map[string]string{
			"userInput":     userInput,
			"workerResults": sb.String(),
		})
		if err != nil {
			return state, fmt.Errorf("reflection template: %w", err)
		}

		messages := []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeSystem, "严谨的质量评估专家。只回复 JSON。"),
			llms.TextParts(llms.ChatMessageTypeHuman, reflectPrompt),
		}

		resp, err := cfg.llm.GenerateContent(ctx, messages, llms.WithTemperature(0.3), llms.WithJSONMode())
		if err != nil {
			return state, fmt.Errorf("reflection LLM: %w", err)
		}
		if len(resp.Choices) == 0 {
			return state, fmt.Errorf("no reflection response")
		}

		sufficient, feedback := parseReflectionJSON(resp.Choices[0].Content)
		state.Meta[metaKeyReflection] = feedback
		state.Meta[metaKeyNeedsReplan] = !sufficient

		if cfg.onTrace != nil {
			cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseReflection, true).
				setReflection(feedback))
		}

		return state, nil
	}
}

// routeAfterReflect determines the next node after reflection.
// Returns either "plan" (replan needed) or "synthesize" (results sufficient).
func routeAfterReflect(ctx context.Context, state State) (string, error) {
	needsReplan, _ := state.Meta[metaKeyNeedsReplan].(bool)
	if needsReplan {
		replanIter, _ := state.Meta[metaKeyReplanIter].(int)
		maxReplan, _ := state.Meta[metaKeyMaxReplan].(int)
		if maxReplan <= 0 {
			maxReplan = 3
		}
		if replanIter >= maxReplan {
			return "synthesize", nil
		}
		state.Meta[metaKeyReplanIter] = replanIter + 1
		return "plan", nil
	}
	return "synthesize", nil
}

// ====================================================================
// Synthesis Node
// ====================================================================

// synthesizeNodeConfig configures the synthesis node.
type synthesizeNodeConfig struct {
	llm           llms.Model
	toolDefs      []llms.Tool
	nameToTool    map[string]tools.Tool
	systemPrompt  string
	onTrace       func(*TraceEvent)
	onStatus      func(*StatusEvent)
	onStreamToken func(string)
	sessionID     string
}

// makeSynthesizeNode creates a node that combines all worker results into
// a final coherent answer. This is the last node in the supervisor graph.
func makeSynthesizeNode(cfg *synthesizeNodeConfig) NodeFunc {
	return func(ctx context.Context, state State) (State, error) {
		userInput, _ := state.Meta[metaKeyUserInput].(string)
		plan, _ := state.Meta[metaKeyPlan].([]SubTask)
		workerResults, _ := state.Meta[metaKeyWorkerResults].(map[string]string)
		reflection, _ := state.Meta[metaKeyReflection].(string)

		if cfg.onStatus != nil {
			cfg.onStatus(NewStatus(cfg.sessionID, StatusSynthesizing, "正在综合生成最终回答..."))
		}

		if cfg.onTrace != nil {
			cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseSynthesis, true).
				setContent("Supervisor synthesizing final answer..."))
		}

		if cfg.onStreamToken != nil {
			cfg.onStreamToken("\n---\n📝 **综合回答阶段** — 整合所有结果...\n\n")
		}

		// Build synthesis context
		var sb strings.Builder
		sb.WriteString("## 用户需求\n" + userInput + "\n\n")
		sb.WriteString("## Worker 执行结果\n")
		for _, t := range plan {
			sb.WriteString(fmt.Sprintf("\n### %s (%s):\n%s\n", t.ID, t.Role, workerResults[t.ID]))
		}

		fileOutInstruction := buildFileOutInstruction(userInput, plan, workerResults)

		synthPrompt, err := prompts.Render("synthesis.template.md", map[string]string{
			"workerResults":     sb.String(),
			"reflection":        reflection,
			"fileOutInstruction": fileOutInstruction,
		})
		if err != nil {
			return state, fmt.Errorf("synthesis template: %w", err)
		}

		messages := []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeSystem, cfg.systemPrompt),
			llms.TextParts(llms.ChatMessageTypeHuman, synthPrompt),
		}

		var synthBuf strings.Builder
		resp, err := cfg.llm.GenerateContent(ctx, messages,
			llms.WithTools(cfg.toolDefs),
			llms.WithToolChoice("auto"),
			llms.WithStreamingFunc(func(sCtx context.Context, chunk []byte) error {
				if len(chunk) > 0 {
					synthBuf.Write(chunk)
					if cfg.onStreamToken != nil {
						cleanChunk := sanitizeThinkOutput(string(chunk))
						if cleanChunk != "" && !strings.HasPrefix(strings.TrimSpace(cleanChunk), "{") {
							cfg.onStreamToken(cleanChunk)
						}
					}
				}
				return nil
			}),
		)
		if err != nil {
			return state, fmt.Errorf("synthesis: %w", err)
		}
		if len(resp.Choices) == 0 {
			return state, fmt.Errorf("no synthesis response")
		}

		choice := resp.Choices[0]
		answer := sanitizeLLMResponse(choice.Content)

		// If synthesizer wants to use tools, execute them
		if len(choice.ToolCalls) > 0 {
			for _, tc := range choice.ToolCalls {
			tool, ok := cfg.nameToTool[strings.ToUpper(tc.FunctionCall.Name)]
			var observation string
			if ok {
				obs, err := tool.Call(ctx, unwrapToolInput(tc.FunctionCall.Arguments))
				if err != nil {
					logging.L().Error("graph_tool_error",
						"session_id", cfg.sessionID,
						"tool", tc.FunctionCall.Name,
						"input", tc.FunctionCall.Arguments,
						"error", err,
					)
					observation = fmt.Sprintf("Error: %v", err)
				} else {
					observation = obs
				}
			} else {
					observation = fmt.Sprintf("Tool '%s' not found", tc.FunctionCall.Name)
				}
				messages = append(messages, llms.MessageContent{
					Role: llms.ChatMessageTypeTool,
					Parts: []llms.ContentPart{llms.ToolCallResponse{
						ToolCallID: tc.ID, Name: tc.FunctionCall.Name, Content: observation,
					}},
				})
			}

			// Final call without tools
			var finalBuf strings.Builder
			resp2, err := cfg.llm.GenerateContent(ctx, messages,
				llms.WithStreamingFunc(func(sCtx context.Context, chunk []byte) error {
					if len(chunk) > 0 {
						finalBuf.Write(chunk)
					}
					return nil
				}),
			)
			if err == nil && len(resp2.Choices) > 0 {
				if finalBuf.Len() > 0 && cfg.onStreamToken != nil {
					cfg.onStreamToken(sanitizeLLMResponse(finalBuf.String()))
				}
				answer = sanitizeLLMResponse(resp2.Choices[0].Content)
			}
		}

		state.Meta[metaKeyLastAnswer] = answer

		if cfg.onStatus != nil {
			cfg.onStatus(NewStatus(cfg.sessionID, StatusCompleted, "任务处理完成"))
		}

		if cfg.onTrace != nil {
			cfg.onTrace(NewTrace(cfg.sessionID, TracePhaseFinalAnswer, true).
				setContent(fmt.Sprintf("Final answer (%d chars)", len(answer))))
		}

		return state, nil
	}
}

// buildFileOutInstruction generates file output verification instructions.
func buildFileOutInstruction(userInput string, plan []SubTask, results map[string]string) string {
	intent := detectFileOutputIntent(userInput)
	if intent == "" {
		return ""
	}
	// 🔧 上传任务不需要文件创建验证
	for _, t := range plan {
		lowerRole := strings.ToLower(t.Role)
		lowerDesc := strings.ToLower(t.Description)
		if strings.Contains(lowerRole, "上传") || strings.Contains(lowerDesc, "上传") ||
			strings.Contains(lowerRole, "upload") || strings.Contains(lowerDesc, "upload") ||
			strings.Contains(lowerRole, "浏览器") || strings.Contains(lowerDesc, "浏览器") ||
			strings.Contains(lowerRole, "browser") || strings.Contains(lowerDesc, "browser") {
			return "\n" + prompts.MustLoad("file_out_upload_status.md")
		}
	}
	evidence := evaluateFileCreationEvidence(plan, results, intent)
	if strings.Contains(evidence, "⚠️") {
		return prompts.MustRender("file_creation_check.template.md", map[string]string{
			"evidence": evidence,
		})
	}
	return "\n" + prompts.MustLoad("file_out_success_status.md")
}

// ====================================================================
// Utility: serialize/deserialize SubTask for state.Meta
// ====================================================================

func serializePlan(plan []SubTask) (string, error) {
	data, err := json.Marshal(plan)
	return string(data), err
}

func deserializePlan(data string) ([]SubTask, error) {
	var plan []SubTask
	err := json.Unmarshal([]byte(data), &plan)
	return plan, err
}
