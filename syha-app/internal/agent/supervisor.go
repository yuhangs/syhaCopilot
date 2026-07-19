// Package agent — Supervisor Agent (langgraph native multi-agent)
//
// SupervisorAgent implements the langgraph "Supervisor" pattern for multi-agent
// orchestration. Instead of a hand-rolled plan→dispatch→collect→reflect→synthesize
// pipeline, this uses a StateGraph where each phase is a node:
//
//   plan → [worker_1] → [worker_2] → ... → [worker_N] → reflect →
//     ├── "replan" → plan (conditional: needs replan?)
//     └── "continue" → synthesize → END
//
// This replaces the old Orchestrator entirely with langgraph-native abstractions:
//   - State flows through nodes via State.Messages + State.Meta
//   - Conditional routing replaces manual replan loops
//   - Each worker is a self-contained React agent sub-graph
//   - Observability: trace events at every node boundary
package agent

import (
	"context"
	"fmt"
	"sort"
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

// SupervisorAgent implements multi-agent orchestration using langgraph's
// Supervisor pattern with StateGraph. The supervisor decomposes a user task
// into sub-tasks, dispatches workers, reflects on results, and synthesizes
// a final answer — all driven by a compiled StateGraph.
type SupervisorAgent struct {
	config        *config.AgentConfig
	skillManager  *skill.Manager
	memoryManager *memory.Manager
	db            *db.DB
	securityScan  *security.Scanner
	llm           llms.Model
}

// NewSupervisorAgent creates a SupervisorAgent backed by langgraph.
func NewSupervisorAgent(
	llm llms.Model,
	_ *config.ModelConfig,
	agentCfg *config.AgentConfig,
	skillMgr *skill.Manager,
	memMgr *memory.Manager,
	database *db.DB,
	secScan *security.Scanner,
) *SupervisorAgent {
	return &SupervisorAgent{
		config:        agentCfg,
		skillManager:  skillMgr,
		memoryManager: memMgr,
		db:            database,
		securityScan:  secScan,
		llm:           llm,
	}
}

// Run executes a user task using the langgraph supervisor pipeline:
//
//	plan → [worker_*] → reflect → (replan?) → synthesize → END
//
// browserContextHint is injected into every worker's system prompt,
// telling the LLM what page the browser is currently on (if any).
func (s *SupervisorAgent) Run(
	ctx context.Context,
	sessionID, userInput string,
	toolList []tools.Tool,
	onTrace func(trace *TraceEvent),
	onStreamToken func(token string),
	onThink func(think string),
	onStatus func(status *StatusEvent),
	usage *TokenUsage,
	confirmCallback func(toolName, toolInput, reason string) (bool, string),
	browserContextHint string,
) (string, error) {

	emitStatus := func(phase StatusPhase, msg string) {
		if onStatus != nil {
			onStatus(NewStatus(sessionID, phase, msg))
		}
		logging.L().Info("supervisor_status",
			"session_id", sessionID,
			"phase", string(phase),
			"message", msg,
		)
	}

	maxReplan := s.config.MaxReplanRounds
	if maxReplan <= 0 {
		maxReplan = 3
	}
	maxWorkerIters := s.config.MaxIterations
	if maxWorkerIters <= 0 {
		maxWorkerIters = 15
	}

	// Estimate tokens
	if usage != nil {
		usage.PromptTokensEstimate += EstimateTokens(userInput)
	}

	// Load history
	_ = s.memoryManager.LoadHistory(ctx, sessionID)
	historyMsgs, _ := s.memoryManager.Messages(ctx, sessionID)
	conversationHistory := getRecentHistory(historyMsgs, 20)

	// Build skill context
	skillContext := s.buildSkillContext(userInput)
	availableSkills := s.skillManager.GetAvailableSkills()

	// Build tool definitions
	toolDefs := toolsToLLMTools(toolList)
	nameToTool := makeNameToToolMap(toolList)

	emitStatus(StatusInitializing, "正在初始化多Agent系统...")
	if onTrace != nil {
		onTrace(NewTrace(sessionID, TracePhaseOrchestratorStart, true).
			setContent(fmt.Sprintf("Starting supervisor for task: %s", truncate(userInput, 200))))
	}

	// Initial state
	state := newState(nil)
	state.Meta[metaKeyUserInput] = userInput
	state.Meta[metaKeySessionID] = sessionID
	state.Meta[metaKeyMaxReplan] = maxReplan
	state.Meta[metaKeyReplanIter] = 0
	state.Meta["skill_context"] = skillContext
	state.Meta["available_skills"] = availableSkills
	state.Meta["conversation_history"] = conversationHistory
	state.Meta["max_worker_iters"] = maxWorkerIters
	state.Meta["confirm_callback"] = confirmCallback // for graph-based worker nodes
	state.Meta["browser_context_hint"] = browserContextHint // 浏览器当前页面上下文

	// Cumulative denied-targets map shared across ALL workers in ALL replan rounds.
	// When user rejects or security blocks an operation, the target is recorded here
	// and subsequent workers are prevented from attempting the same goal.
	deniedTargets := make(map[string]bool)
	state.Meta["denied_targets"] = deniedTargets

	// --- PRE-FLIGHT: Function calling capability check ---
	// Some models (e.g. qwen3_32b) produce text-only responses without tool_calls
	// despite having tools in the request. We detect this early to avoid burning
	// tokens on a full pipeline that will only produce hallucinations.
	if fcOK, fcNote := s.checkFunctionCallingCapability(ctx, toolDefs); !fcOK {
		logging.L().Error("supervisor_no_function_calling",
			"session_id", sessionID,
			"note", fcNote,
		)
		emitStatus(StatusCompleted, "模型不支持工具调用，任务无法执行")
		if onStreamToken != nil {
			onStreamToken(prompts.MustRender("output_no_fc.template.md", map[string]string{
				"fcNote": fcNote,
			}))
		}
		return prompts.MustLoad("output_no_fc_return.md"), nil
	}

	// --- Email task fast path ---
	// For clear email tasks, skip Planner+Reflection+Synthesis.
	// Instead, use a single optimized ReAct agent with a strict pipeline
	// (search → get message → attachments → summarize).
	// This prevents the Planner from creating overlapping workers that
	// redundantly search emails.
	if isEmailTask(userInput) {
		logging.L().Info("supervisor_email_fast_path",
			"session_id", sessionID,
			"input_len", len(userInput),
		)
		emitStatus(StatusInitializing, "检测到邮件任务，启用邮件管线...")
		if onStreamToken != nil {
			onStreamToken(prompts.MustLoad("output_email_pipeline.md"))
		}
		return s.runEmailFastPath(ctx, sessionID, userInput, toolList, toolDefs, nameToTool,
			conversationHistory, onStreamToken, onThink, onStatus, onTrace,
			emitStatus, confirmCallback, &deniedTargets)
	}

	// --- Browser task fast path ---
	// For clear browser operation tasks, skip Planner+Reflection+Synthesis.
	// Instead, use a single optimized ReAct agent with pre-scan injection.
	// This reduces ~63s multi-agent flow to ~10-20s.
	if isBrowserTask(userInput) {
		logging.L().Info("supervisor_browser_fast_path",
			"session_id", sessionID,
			"input_len", len(userInput),
		)
		emitStatus(StatusInitializing, "检测到浏览器任务，启用极速通道...")
		if onStreamToken != nil {
			onStreamToken(prompts.MustLoad("output_browser_fast.md"))
		}
		return s.runBrowserFastPath(ctx, sessionID, userInput, toolList, toolDefs, nameToTool,
			conversationHistory, onStreamToken, onThink, onStatus, onTrace,
			emitStatus, confirmCallback, &deniedTargets)
	}

	// --- REPLAN LOOP ---
	var finalAnswer string
	var replanIter int

	for replanIter = 0; replanIter < maxReplan; replanIter++ {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		state.Meta[metaKeyReplanIter] = replanIter

		// --- PHASE 1: PLAN ---
		if replanIter > 0 {
			emitStatus(StatusReplanning, fmt.Sprintf("反思未通过，重新规划 (第%d/%d次)...", replanIter+1, maxReplan))
			if onStreamToken != nil {
				onStreamToken(prompts.MustRender("output_replan_phase.template.md", map[string]string{
					"iteration": fmt.Sprintf("%d", replanIter+1),
					"maxReplan": fmt.Sprintf("%d", maxReplan),
				}))
			}
		} else {
			emitStatus(StatusPlanning, "正在分析需求，制定执行计划...")
			if onStreamToken != nil {
				onStreamToken(prompts.MustLoad("output_analysis_phase.md"))
			}
		}

		plan, err := s.runPlanner(ctx, userInput, toolList, skillContext, state)
		if err != nil {
			return "", fmt.Errorf("planning: %w", err)
		}
		state.Meta[metaKeyPlan] = plan

		emitStatus(StatusPlanCreated, fmt.Sprintf("计划创建完成: %d个子Agent", len(plan)))
		if onTrace != nil {
			onTrace(NewTrace(sessionID, TracePhasePlanCreated, true).
				setWorkerCount(len(plan)).setPlan(plan))
		}
		if onStreamToken != nil {
			var sb strings.Builder
			sb.WriteString(prompts.MustRender("output_plan_header.template.md", map[string]string{
				"numTasks": fmt.Sprintf("%d", len(plan)),
			}))
			sb.WriteString("\n")
			for i, t := range plan {
				sb.WriteString(fmt.Sprintf("  %d. **%s**：%s\n", i+1, t.Role, t.Description))
			}
			sb.WriteString("\n开始按序执行...\n")
			onStreamToken(sb.String())
		}

		// --- PHASE 2: DISPATCH workers sequentially ---
		workerResults := make(map[string]string)
		// Collect tool call summaries per-worker so the reflection LLM can see
		// which tools were actually invoked (not just guess from text output).
		workerToolCallSummaries := make(map[string]string)
		// Track consecutive workers that failed without calling any tool.
		// This detects models that don't support function calling (e.g. qwen3_32b
		// producing only <think>...</think> text). If N consecutive workers exhibit
		// this pattern, abort the entire batch to avoid wasting tokens and time.
		consecNoToolFailures := 0
		const maxConsecNoToolFailures = 3

		for idx, task := range plan {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			default:
			}
			if onTrace != nil {
				onTrace(NewTrace(sessionID, TracePhaseWorkerDispatch, true).
					setWorkerID(task.ID).setWorkerRole(task.Role).
					setContent(fmt.Sprintf("Dispatching worker '%s'", task.Role)))
			}

			// Early termination: if too many consecutive workers failed without
			// calling any tool, the model likely can't function-call. Don't burn
			// more tokens on workers that will just hallucinate.
			if consecNoToolFailures >= maxConsecNoToolFailures {
				skipMsg := prompts.MustRender("output_early_termination.template.md", map[string]string{
					"consecFailures": fmt.Sprintf("%d", maxConsecNoToolFailures),
					"remaining":      fmt.Sprintf("%d", len(plan)-(idx)),
				})
				if onStreamToken != nil {
					onStreamToken("\n" + skipMsg + "\n")
				}
				logging.L().Warn("supervisor_early_termination_no_tool_calls",
					"session_id", sessionID,
					"consecutive_failures", consecNoToolFailures,
					"skipped_workers", len(plan)-(idx),
				)
				workerResults[task.ID] = skipMsg
				// Mark remaining workers as skipped too
				for _, remaining := range plan[idx+1:] {
					workerResults[remaining.ID] = prompts.MustRender("output_worker_skipped.template.md", map[string]string{
						"consecFailures": fmt.Sprintf("%d", consecNoToolFailures),
					})
				}
				break
			}

			emitStatus(StatusWorkerRunning, fmt.Sprintf("[%d/%d] %s 执行中...", idx+1, len(plan), task.Role))
			if onStreamToken != nil {
				onStreamToken(prompts.MustRender("output_worker_start.template.md", map[string]string{
					"index":       fmt.Sprintf("%d", idx+1),
					"total":       fmt.Sprintf("%d", len(plan)),
					"role":        task.Role,
					"description": task.Description,
				}))
			}

			// Build previous context
			prevContext := s.buildPrevContext(plan, workerResults)

			// Execute worker with cumulative denied-targets tracking
			t0 := time.Now()
			workerToolCalls := make(map[string]int)
			result, err := s.runWorker(ctx, sessionID, task, toolList, toolDefs, nameToTool,
				prevContext, conversationHistory, skillContext, availableSkills,
				onStreamToken, onThink, onStatus, onTrace, emitStatus,
				maxWorkerIters, confirmCallback, &deniedTargets, browserContextHint,
				&workerToolCalls)
			dur := time.Since(t0).Milliseconds()
			if err != nil {
				result = fmt.Sprintf("Worker 执行出错: %v", err)
				// Check if this is a "no tools ever called" failure
				if isNoToolsEverError(err) {
					consecNoToolFailures++
				} else {
					consecNoToolFailures = 0 // reset on different error type
				}
			} else {
				consecNoToolFailures = 0 // reset on success
			}

			// 🔧 自动摘要：如果 Worker 结果为空，但实际调用了工具，从工具调用历史生成摘要
			// 防止 Reflection 收到空上下文导致无法确认前序工作
			if result == "" && len(workerToolCalls) > 0 {
				var summaryParts []string
				for name, count := range workerToolCalls {
					summaryParts = append(summaryParts, fmt.Sprintf("%s x%d", name, count))
				}
				sort.Strings(summaryParts)
				result = fmt.Sprintf("[%s] 已执行工具: %s", task.Role, strings.Join(summaryParts, ", "))
				logging.L().Warn("supervisor_worker_empty_result_auto_summary",
					"session_id", sessionID,
					"worker_id", task.ID,
					"worker_role", task.Role,
					"auto_summary", result,
				)
			}
			workerResults[task.ID] = result

			// Format tool call history for reflection evidence
			if len(workerToolCalls) > 0 {
				var tcLines []string
				for name, count := range workerToolCalls {
					tcLines = append(tcLines, fmt.Sprintf("%s(%d)", name, count))
				}
				sort.Strings(tcLines)
				workerToolCallSummaries[task.ID] = strings.Join(tcLines, ", ")
			} else {
				workerToolCallSummaries[task.ID] = "(未调用任何工具)"
			}

			// 🔍 埋点：详细记录每个 worker 的工具调用证据
			hasUpload := workerToolCalls["browser_upload"] > 0
			hasExecJS := workerToolCalls["browser_exec_js"] > 0
			hasSnapshot := workerToolCalls["browser_snapshot"] > 0
			logging.L().Info("perf_supervisor_worker_evidence",
				"session_id", sessionID,
				"worker_id", task.ID,
				"worker_role", task.Role,
				"tool_call_summary", workerToolCallSummaries[task.ID],
				"has_browser_upload", hasUpload,
				"has_browser_exec_js", hasExecJS,
				"has_browser_snapshot", hasSnapshot,
				"result_preview", truncate(result, 300),
			)

			logging.L().Info("supervisor_worker_done",
				"session_id", sessionID,
				"worker_id", task.ID,
				"worker_role", task.Role,
				"result_len", len(result),
				"duration_ms", dur,
				"consec_no_tool_failures", consecNoToolFailures,
			)

			if onStreamToken != nil {
				onStreamToken(prompts.MustRender("output_worker_done.template.md", map[string]string{
					"index":    fmt.Sprintf("%d", idx+1),
					"total":    fmt.Sprintf("%d", len(plan)),
					"role":     task.Role,
					"duration": fmt.Sprintf("%d", dur/1000),
				}))
			}
		}

		state.Meta[metaKeyWorkerResults] = workerResults

		// --- PHASE 3: REFLECTION ---
		emitStatus(StatusReflecting, "正在评估结果...")
		if onStreamToken != nil {
			onStreamToken(prompts.MustLoad("output_reflection_phase.md"))
		}

		reflection, needsReplan := s.runReflection(ctx, userInput, plan, workerResults, workerToolCallSummaries, onTrace, sessionID)
		state.Meta[metaKeyReflection] = reflection

		if onTrace != nil {
			onTrace(NewTrace(sessionID, TracePhaseReflection, true).
				setReflection(reflection))
		}

		if !needsReplan {
			break // proceed to synthesis
		}

		logging.L().Warn("supervisor_replan_needed",
			"session_id", sessionID,
			"replan_iter", replanIter,
			"max_replan", maxReplan,
		)

		state.Meta["replan_context"] = reflection
		// continue to next replan iteration
	}

	// --- REPLAN EXHAUSTED CHECK ---
	// If we exited the loop because the last replan round still needed replan,
	// warn the user that results may be incomplete. This prevents silent
	// progression to synthesis with partially-done work.
	// replanIter will equal maxReplan when the loop condition fails on the
	// last iteration (and no explicit break happened), meaning the final
	// round still returned needsReplan=true.
	if replanIter == maxReplan {
		ref, _ := state.Meta[metaKeyReflection].(string)
		logging.L().Warn("supervisor_replan_exhausted",
			"session_id", sessionID,
			"max_replan", maxReplan,
			"reflection_preview", truncate(ref, 200),
		)
		emitStatus(StatusSynthesizing, "重规划次数已达上限，综合现有结果...")
		if onStreamToken != nil {
			onStreamToken(prompts.MustRender("output_replan_exhausted.template.md", map[string]string{
				"maxReplan": fmt.Sprintf("%d", maxReplan),
			}))
		}
	}

	// --- GUARD: Check if ALL workers failed before attempting synthesis ---
	// If every single worker returned an error or was skipped, synthesizing
	// would produce a hallucinated answer (LLM filling gaps with imagination).
	// Instead, return an honest error to the user.
	plan, _ := state.Meta[metaKeyPlan].([]SubTask)
	workerResults, _ := state.Meta[metaKeyWorkerResults].(map[string]string)
	allFailed, failSummary := allWorkersFailed(plan, workerResults)
	if allFailed {
		logging.L().Error("supervisor_all_workers_failed",
			"session_id", sessionID,
			"num_workers", len(plan),
			"summary", truncate(failSummary, 500),
		)
		emitStatus(StatusCompleted, "所有Worker均执行失败，任务无法完成")
		if onStreamToken != nil {
			onStreamToken(prompts.MustRender("output_all_workers_failed.template.md", map[string]string{
				"failSummary": failSummary,
			}))
		}
		return failSummary, nil
	}

	// --- PHASE 4: SYNTHESIS ---
	emitStatus(StatusSynthesizing, "正在综合生成最终回答...")
	if onStreamToken != nil {
		onStreamToken(prompts.MustLoad("output_synthesis_phase.md"))
	}

	// plan and workerResults already extracted in the guard above
	reflection, _ := state.Meta[metaKeyReflection].(string)

	finalAnswer, err := s.runSynthesis(ctx, userInput, conversationHistory, plan, workerResults, reflection,
		toolList, toolDefs, nameToTool, onTrace, onStreamToken, emitStatus)
	if err != nil {
		return "", fmt.Errorf("synthesis: %w", err)
	}

	// Post-synthesis file verification
	postNote := postSynthesisFileVerify(userInput, finalAnswer, onStreamToken)
	if postNote != "" {
		finalAnswer = finalAnswer + "\n\n" + postNote
	}

	emitStatus(StatusCompleted, "任务处理完成")
	if onTrace != nil {
		onTrace(NewTrace(sessionID, TracePhaseFinalAnswer, true).
			setContent(fmt.Sprintf("Final answer (%d chars)", len(finalAnswer))))
	}

	return finalAnswer, nil
}

// runPlanner uses the LLM to decompose the task into sub-tasks.
func (s *SupervisorAgent) runPlanner(
	ctx context.Context,
	userInput string,
	toolList []tools.Tool,
	skillContext string,
	state State,
) ([]SubTask, error) {
	replanContext, _ := state.Meta["replan_context"].(string)
	replanIter, _ := state.Meta[metaKeyReplanIter].(int)
	logging.L().Info("supervisor_planner_start",
		"session_id", state.Meta[metaKeySessionID],
		"input_len", len(userInput),
		"is_replan", replanContext != "",
		"replan_iter", replanIter,
	)
	plan, err := runPlanner(ctx, s.llm, userInput, toolList, skillContext, replanContext)
	if err != nil {
		logging.L().Error("supervisor_planner_failed",
			"session_id", state.Meta[metaKeySessionID],
			"error", err,
		)
		return nil, err
	}
	logging.L().Info("supervisor_planner_done",
		"session_id", state.Meta[metaKeySessionID],
		"num_workers", len(plan),
	)
	return plan, nil
}

// buildPrevContext constructs context from previous worker results.
func (s *SupervisorAgent) buildPrevContext(plan []SubTask, results map[string]string) string {
	return buildPrevWorkerContext(plan, results)
}

// runWorker executes a single worker agent for a sub-task.
// deniedTargets is a shared map of operations denied by user or security policy
// across ALL workers. It is both read (to inject into the system prompt) and
// written (to record new denials discovered by this worker).
func (s *SupervisorAgent) runWorker(
	ctx context.Context,
	sessionID string,
	task SubTask,
	toolList []tools.Tool,
	toolDefs []llms.Tool,
	nameToTool map[string]tools.Tool,
	prevContext string,
	conversationHistory []llms.MessageContent,
	skillContext string,
	availableSkills string,
	onStreamToken func(string),
	onThink func(string),
	onStatus func(*StatusEvent),
	onTrace func(*TraceEvent),
	emitStatus func(StatusPhase, string),
	maxIters int,
	confirmCallback func(string, string, string) (bool, string),
	deniedTargets *map[string]bool,
	browserContextHint string,
	// Optional output: receives the worker's tool-call count map
	// (toolName → callCount). Used by reflection to know exactly which
	// tools were actually invoked, preventing false negatives.
	toolCallHistoryOut *map[string]int,
) (string, error) {
	workerSystemPrompt := buildWorkerSystemPrompt(task.Role, task.Description,
		prevContext, skillContext, availableSkills, browserContextHint, toolDefs)

	// Inject denied-targets context so the worker LLM knows what operations
	// are permanently off-limits and must not be attempted via any workaround.
	if deniedTargets != nil && len(*deniedTargets) > 0 {
		var targets []string
		for t := range *deniedTargets {
			targets = append(targets, t)
		}
		workerSystemPrompt += prompts.MustRender("permanent_block_rules.template.md", map[string]string{
			"targetList": strings.Join(targets, "、"),
		})
		logging.L().Info("supervisor_worker_denied_context",
			"session_id", sessionID,
			"worker_id", task.ID,
			"denied_count", len(*deniedTargets),
		)
	}

	logging.L().Info("supervisor_runWorker_start",
		"session_id", sessionID,
		"worker_id", task.ID,
		"worker_role", task.Role,
		"prev_context_len", len(prevContext),
		"history_msgs", len(conversationHistory),
		"max_iters", maxIters,
	)

	if onTrace != nil {
		onTrace(NewTrace(sessionID, TracePhaseWorkerSystemPrompt, true).
			setWorkerID(task.ID).setWorkerRole(task.Role).
			setContent(workerSystemPrompt))
	}

	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, workerSystemPrompt),
	}
	messages = append(messages, conversationHistory...)
	messages = append(messages, llms.TextParts(llms.ChatMessageTypeHuman, task.Description))

	result, err := runWorkerLoop(ctx, s.llm, toolDefs, nameToTool,
		workerSystemPrompt, task.Description, "",
		onStreamToken, onThink, onStatus, onTrace,
		sessionID, task.ID, task.Role,
		s.securityScan, confirmCallback, deniedTargets, maxIters, toolCallHistoryOut)

	logging.L().Info("supervisor_runWorker_complete",
		"session_id", sessionID,
		"worker_id", task.ID,
		"result_len", len(result),
		"error", err,
	)
	return result, err
}

// runReflection evaluates whether worker results are sufficient.
// workerToolCalls contains per-worker summaries of which tools were actually
// called (e.g. "browser_snapshot(2), browser_click(3)"). This is critical
// evidence — the LLM should never guess whether tools were called, it should
// use this data directly.
func (s *SupervisorAgent) runReflection(
	ctx context.Context,
	userInput string,
	plan []SubTask,
	workerResults map[string]string,
	workerToolCalls map[string]string,
	onTrace func(*TraceEvent),
	sessionID string,
) (string, bool) {
	var sb strings.Builder
	sb.WriteString("## Task Plan\n")
	for _, t := range plan {
		sb.WriteString(fmt.Sprintf("- [%s] %s: %s\n", t.ID, t.Role, t.Description))
	}
	sb.WriteString("\n## Worker Results\n")
	for _, t := range plan {
		result := workerResults[t.ID]
		sb.WriteString(fmt.Sprintf("\n### %s (%s):\n%s\n", t.ID, t.Role, truncate(result, 5000)))
	}

	// Include tool call evidence — this is the "ground truth" about which
	// tools each worker actually invoked. The reflection LLM MUST use this
	// instead of guessing from the text output.
	sb.WriteString("\n## 🔺 工具调用证据（系统自动采集，非 LLM 推断）\n")
	sb.WriteString("以下是每个 Worker 实际调用了哪些工具和次数。这些数据是系统截获的，是**铁证**。\n\n")
	for _, t := range plan {
		tcSummary := workerToolCalls[t.ID]
		if tcSummary == "" {
			tcSummary = "(未采集到)"
		}
		sb.WriteString(fmt.Sprintf("- [%s] %s: %s\n", t.ID, t.Role, tcSummary))
	}

	fileOutIntent := detectFileOutputIntent(userInput)
	fileCheckSection := ""
	// 🔧 检测是否为浏览器上传任务（从 plan 中判断，而非 fileIntent）
	isUploadTask := false
	for _, t := range plan {
		lowerRole := strings.ToLower(t.Role)
		lowerDesc := strings.ToLower(t.Description)
		if strings.Contains(lowerRole, "上传") || strings.Contains(lowerDesc, "上传") ||
			strings.Contains(lowerRole, "upload") || strings.Contains(lowerDesc, "upload") ||
			strings.Contains(lowerRole, "浏览器") || strings.Contains(lowerDesc, "浏览器") ||
			strings.Contains(lowerRole, "browser") || strings.Contains(lowerDesc, "browser") {
			isUploadTask = true
			break
		}
	}
	if fileOutIntent != "" && !isUploadTask {
		fileCheckSection = fmt.Sprintf("\n## 文件产出证据检查\n%s\n",
			evaluateFileCreationEvidence(plan, workerResults, fileOutIntent))
	}

	// 🔧 邮件附件任务证据检查
	attachmentCheckSection := ""
	if needsAttachmentCheck(userInput, plan) {
		hasAttachmentCall := false
		if evidence, ok := workerToolCalls["worker-attachment"]; ok && evidence != "" {
			hasAttachmentCall = true
		}
		if !hasAttachmentCall {
			// Check all workers for email_get_attachment or email_get_all_attachments
			for _, tc := range workerToolCalls {
				if strings.Contains(tc, "email_get_attachment") || strings.Contains(tc, "email_get_all_attachments") {
					hasAttachmentCall = true
					break
				}
			}
		}
		if !hasAttachmentCall {
			attachmentCheckSection = prompts.MustLoad("reflection_email_attachment_check.md")
		}
	}

	// 🔧 文件解析失败检测：如果 Worker 调用了 file_parse 但结果为空，且没有用 code_exec 兜底
	fileParseCheckSection := ""
	if needsParseCheck(userInput, plan) {
		hasFileParse := false
		hasCodeExec := false
		for _, evidence := range workerToolCalls {
			if strings.Contains(evidence, "file_parse") {
				hasFileParse = true
			}
			if strings.Contains(evidence, "code_exec") {
				hasCodeExec = true
			}
		}
		if hasFileParse && !hasCodeExec {
			// Check if any worker result indicates empty parse
			emptyParseDetected := false
			for _, r := range workerResults {
				if strings.Contains(r, "文档为空") || strings.Contains(r, "无法提取文本内容") ||
					strings.Contains(r, "文件内容为空") || strings.Contains(r, "未提取到可见文本") {
					emptyParseDetected = true
					break
				}
			}
			if emptyParseDetected {
				fileParseCheckSection = prompts.MustLoad("reflection_file_parse_fallback.md")
			}
		}
	}

	// 🔧 浏览器上传任务特殊证据说明
	uploadEvidenceSection := ""
	if isUploadTask {
		uploadEvidenceSection = prompts.MustLoad("reflection_browser_upload_evidence.md")
	}

	// 🔧 目录清空 vs 删除检测：用户说"清空目录内容"但 Worker 删除了目录本身
	dirClearCheckSection := ""
	lowerInput := strings.ToLower(userInput)
	if (strings.Contains(lowerInput, "清空") || strings.Contains(lowerInput, "清除") || strings.Contains(lowerInput, "清理")) &&
		strings.Contains(lowerInput, "里面") || strings.Contains(lowerInput, "内容") {
		for _, r := range workerResults {
			if strings.Contains(r, "删除目录") && strings.Contains(r, "及其所有") {
				dirClearCheckSection = prompts.MustLoad("reflection_dir_clear_vs_delete.md")
				break
			}
		}
	}

	reflectPrompt, err := prompts.Render("reflection.template.md", map[string]string{
		"userInput":              userInput,
		"workerResults":          sb.String(),
		"uploadEvidenceSection":  uploadEvidenceSection,
		"fileCheckSection":       fileCheckSection,
		"attachmentCheckSection": attachmentCheckSection,
		"fileParseCheckSection":  fileParseCheckSection,
		"dirClearCheckSection":   dirClearCheckSection,
	})
	if err != nil {
		return fmt.Sprintf("Reflection template error: %v", err), true
	}

	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, prompts.MustLoad("reflection_system_role.md")),
		llms.TextParts(llms.ChatMessageTypeHuman, reflectPrompt),
	}

	resp, err := s.llm.GenerateContent(ctx, messages, llms.WithTemperature(0.3), llms.WithJSONMode())
	if err != nil {
		return fmt.Sprintf("Reflection LLM error: %v", err), true
	}
	if len(resp.Choices) == 0 {
		return "No reflection response", true
	}

	logging.L().Info("perf_supervisor_reflection_input",
		"session_id", sessionID,
		"plan_size", len(plan),
		"worker_count", len(workerResults),
		"tool_call_evidence_len", len(workerToolCalls),
		"file_out_intent", fileOutIntent,
	)

	sufficient, feedback := parseReflectionJSON(resp.Choices[0].Content)

	// 🔍 埋点：记录反思结果详情
	logging.L().Info("perf_supervisor_reflection_result",
		"session_id", sessionID,
		"sufficient", sufficient,
		"needs_replan", !sufficient,
		"feedback_preview", truncate(feedback, 300),
	)
	logging.L().Info("supervisor_reflection",
		"session_id", sessionID,
		"sufficient", sufficient,
		"needs_replan", !sufficient,
	)

	return feedback, !sufficient
}

// runSynthesis combines all worker results into a final answer.
func (s *SupervisorAgent) runSynthesis(
	ctx context.Context,
	userInput string,
	conversationHistory []llms.MessageContent,
	plan []SubTask,
	workerResults map[string]string,
	reflection string,
	toolList []tools.Tool,
	toolDefs []llms.Tool,
	nameToTool map[string]tools.Tool,
	onTrace func(*TraceEvent),
	onStreamToken func(string),
	emitStatus func(StatusPhase, string),
) (string, error) {
	logging.L().Info("supervisor_synthesis_start",
		"session_id", "",
		"num_workers", len(plan),
		"reflection_len", len(reflection),
		"history_msgs", len(conversationHistory),
	)
	var sb strings.Builder
	sb.WriteString("## User Request\n" + userInput + "\n\n")
	sb.WriteString("## Worker Results\n")
	for _, t := range plan {
		result := workerResults[t.ID]
		sb.WriteString(fmt.Sprintf("\n### %s (%s):\n%s\n", t.ID, t.Role, result))
	}

	fileOutInstruction := buildFileOutInstruction(userInput, plan, workerResults)

	synthPrompt, err := prompts.Render("synthesis.template.md", map[string]string{
		"workerResults":    sb.String(),
		"reflection":       reflection,
		"fileOutInstruction": fileOutInstruction,
	})
	if err != nil {
		return "", fmt.Errorf("synthesis template: %w", err)
	}

	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, s.config.SystemPrompt),
	}
	messages = append(messages, conversationHistory...)
	messages = append(messages, llms.TextParts(llms.ChatMessageTypeHuman, synthPrompt))

	emitStatus(StatusGeneratingAnswer, "正在生成最终回答...")

	var synthBuf strings.Builder
	resp, err := s.llm.GenerateContent(ctx, messages,
		llms.WithTools(toolDefs),
		llms.WithToolChoice("auto"),
		llms.WithStreamingFunc(func(sCtx context.Context, chunk []byte) error {
			if len(chunk) > 0 {
				synthBuf.Write(chunk)
				if onStreamToken != nil {
					cleanChunk := sanitizeThinkOutput(string(chunk))
					trimmed := strings.TrimSpace(cleanChunk)
					// Skip raw tool-call JSON (both objects { and arrays [)
					if cleanChunk != "" && !strings.HasPrefix(trimmed, "{") &&
						!strings.HasPrefix(trimmed, "[") {
						onStreamToken(cleanChunk)
					}
				}
			}
			return nil
		}),
	)
	if err != nil {
		return "", fmt.Errorf("synthesis LLM: %w", err)
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("no synthesis response")
	}

	choice := resp.Choices[0]
	// If synthesizer issued tool calls, the streaming buffer is contaminated
	// with raw function-call JSON like [{"id":"call_00...","type":"function",...}].
	// We'll get the real answer from the second LLM call (after tool execution).
	// For non-tool-call responses, prefer streaming buffer (always complete) over
	// choice.Content which may be empty/partial in streaming mode.
	var answer string
	if len(choice.ToolCalls) == 0 {
		rawAnswer := synthBuf.String()
		if rawAnswer == "" {
			rawAnswer = choice.Content
		}
		answer = sanitizeLLMResponse(rawAnswer)
	}

	// If synthesizer wants to use tools
	if len(choice.ToolCalls) > 0 {
		for _, tc := range choice.ToolCalls {
			tool, ok := nameToTool[strings.ToUpper(tc.FunctionCall.Name)]
			var observation string
			if ok {
				obs, err := tool.Call(ctx, tc.FunctionCall.Arguments)
				if err != nil {
					logging.L().Error("supervisor_tool_error",
						"tool", tc.FunctionCall.Name,
						"input", tc.FunctionCall.Arguments,
						"error", err,
					)
					observation = fmt.Sprintf("Error: %v", err)
				} else {
					observation = obs
					logging.L().Info("supervisor_tool_success",
						"tool", tc.FunctionCall.Name,
						"result_len", len(observation),
					)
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

		var finalBuf strings.Builder
		resp2, err := s.llm.GenerateContent(ctx, messages,
			llms.WithStreamingFunc(func(sCtx context.Context, chunk []byte) error {
				if len(chunk) > 0 {
					finalBuf.Write(chunk)
				}
				return nil
			}),
		)
		if err == nil && len(resp2.Choices) > 0 {
				if finalBuf.Len() > 0 && onStreamToken != nil {
					onStreamToken(sanitizeLLMResponse(finalBuf.String()))
				}
				// Prefer streaming buffer over choice.Content (same reason as above)
				rawFinal := finalBuf.String()
				if rawFinal == "" {
					rawFinal = resp2.Choices[0].Content
				}
				answer = sanitizeLLMResponse(rawFinal)
			}
	}

	return cleanSynthOutput(answer), nil
}

// ====================================================================
// Browser Fast Path — single-agent optimized ReAct loop
// ====================================================================
//
// runBrowserFastPath implements the browser-optimized fast path that:
//  1. Programmatically pre-scans browser state (tabs + snapshot)
//  2. Builds an ultra-compact browser-only system prompt
//  3. Uses a SyhaStateGraph (agent ↔ tools) LangGraph loop
//  4. Limits to 8 iterations (browser tasks never need more)
//  5. Skips Planner, Reflection, and Synthesis overhead
//
// Expected performance: 10-20s vs 60-90s for the full multi-agent pipeline.
func (s *SupervisorAgent) runBrowserFastPath(
	ctx context.Context,
	sessionID, userInput string,
	toolList []tools.Tool,
	toolDefs []llms.Tool,
	nameToTool map[string]tools.Tool,
	conversationHistory []llms.MessageContent,
	onStreamToken func(string),
	onThinking func(string),
	onStatus func(*StatusEvent),
	onTrace func(*TraceEvent),
	emitStatus func(StatusPhase, string),
	confirmCallback func(string, string, string) (bool, string),
	deniedTargets *map[string]bool,
) (string, error) {

	// === Phase 0: Programmatic pre-scan ===
	// This eliminates 2-3 LLM thinking rounds (list_tabs → snapshot → understand).
	// The LLM starts with complete browser context already injected.
	scan := preScanBrowser(nameToTool)
	logging.L().Info("browser_fast_pre_scan",
		"session_id", sessionID,
		"tab_count", scan.TabCount,
		"snapshot_len", len(scan.SnapshotText),
	)

	// === Phase 1: Build messages with injected pre-scan ===
	fastPrompt := buildBrowserFastPrompt(userInput)

	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, fastPrompt),
	}

	// Inject pre-scan tab summary as first system message (highest priority)
	if scan.TabSummary != "" {
		messages = append([]llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeSystem, scan.TabSummary),
		}, messages...)
	}

	// Inject pre-scan snapshot as second system message
	if scan.SnapshotText != "" {
		messages = append([]llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeSystem, scan.SnapshotText),
		}, messages...)
	}

	// Add conversation history
	messages = append(messages, conversationHistory...)

	// Add user message with page context prefix
	messages = append(messages, llms.TextParts(llms.ChatMessageTypeHuman,
		prompts.MustRender("browser_user_message_prefix.template.md", map[string]string{
			"userInput": userInput,
		})))

	if onTrace != nil {
		onTrace(NewTrace(sessionID, TracePhaseBrowserStart, true).
			setContent(fmt.Sprintf("Browser fast path: pre-scanned %d tabs, snapshot %d chars",
				scan.TabCount, len(scan.SnapshotText))))
	}

	emitStatus(StatusBrowserOperating, "浏览器极速通道执行中...")

	// === Phase 2: Build SyhaStateGraph — agent ↔ tools loop ===
	g := NewSyhaStateGraph("browser_fast_path")

	// Agent node: LLM call with browser tools
	g.AddNode("agent", makeAgentNode(&agentNodeConfig{
		llm:           s.llm,
		toolDefs:      toolDefs,
		nameToTool:    nameToTool,
		systemPrompt:  fastPrompt,
		onStreamToken: onStreamToken,
		onThinking:    onThinking,
		onStatus:      onStatus,
		onTrace:       onTrace,
		sessionID:     sessionID,
		usage:         nil,
	}))

	// Tool node: executes browser tool calls
	g.AddNode("tools", makeToolNode(&toolNodeConfig{
		nameToTool:      nameToTool,
		onStatus:        onStatus,
		onTrace:         onTrace,
		sessionID:       sessionID,
		securityScan:    s.securityScan,
		confirmCallback: confirmCallback,
	}))

	// Edges
	g.SetEntryPoint("agent")
	g.AddConditionalEdges("agent", routeAfterAgent, map[string]string{
		"tools":  "tools",
		graphEnd: graphEnd,
	})
	g.AddEdge("tools", "agent")

	// Compile
	runnable, err := g.Compile()
	if err != nil {
		return "", fmt.Errorf("compile browser fast path graph: %w", err)
	}

	// === Phase 3: Execute with iteration limit ===
	maxIters := s.config.MaxBrowserIterations
	if maxIters <= 0 {
		maxIters = 8
	}
	state := newState(messages)
	state.Meta[metaKeyIteration] = 0
	state.Meta[metaKeyMaxIter] = maxIters
	state.Meta[metaKeyUserInput] = userInput
	state.Meta[metaKeySessionID] = sessionID

	execSteps := make([]execStep, 0, maxIters*2)
	repLimit := s.config.RepetitionLimit
	if repLimit <= 0 {
		repLimit = 3
	}

	var finalAnswer string
	for iter := 0; iter < maxIters; iter++ {
		select {
		case <-ctx.Done():
			return prompts.MustLoad("task_cancelled.md"), nil
		default:
		}

		if onStatus != nil {
			onStatus(NewStatus(sessionID, StatusBrowserOperating,
				fmt.Sprintf("浏览器极速通道执行中 (第%d轮)...", iter+1)))
		}

		logging.L().Info("browser_fast_iteration",
			"session_id", sessionID,
			"iteration", iter+1,
			"msg_count", len(state.Messages),
		)

		// Approach-limit hint
		if iter >= maxIters-2 {
			hintMsg := prompts.MustRender("approach_limit_hint_browser.template.md", map[string]string{
				"iteration":     fmt.Sprintf("%d", iter+1),
				"maxIterations": fmt.Sprintf("%d", maxIters),
			})
			state.Messages = append(state.Messages, llms.TextParts(llms.ChatMessageTypeHuman, hintMsg))
		}

		state.Meta[metaKeyIteration] = iter

		// Run agent node
		state, err = runnable.graph.nodes["agent"](ctx, state)
		if err != nil {
			return "", fmt.Errorf("browser agent iteration %d: %w", iter, err)
		}

		// Check for tool calls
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
					finalAnswer = sanitizeThinkOutput(sanitizeLLMResponse(tc.Text))
					break
				}
			}
			if finalAnswer == "" {
				finalAnswer = prompts.MustLoad("browser_done_default.md")
			}
			logging.L().Info("browser_fast_done",
				"session_id", sessionID,
				"iteration", iter+1,
				"answer_len", len(finalAnswer),
			)
			emitStatus(StatusCompleted, "浏览器任务极速完成")
			return finalAnswer, nil
		}

		// Denial check
		denialDetected := false
		for _, p := range lastMsg.Parts {
			if tc, ok := p.(llms.ToolCall); ok {
				targets := extractDenialTargets(tc.FunctionCall.Name, tc.FunctionCall.Arguments)
				for _, tgt := range targets {
					if (*deniedTargets)[tgt] {
						denialDetected = true
						break
					}
				}
				if denialDetected {
					break
				}
			}
		}
		if denialDetected {
			rejectionMsg := prompts.MustLoad("task_denied_retry.md")
			return rejectionMsg, nil
		}

		// Execute tools (capture message count before execution to locate
		// newly added tool-response messages afterwards).
		msgBeforeTools := len(state.Messages)
		state, err = runnable.graph.nodes["tools"](ctx, state)
		if err != nil {
			return "", fmt.Errorf("browser tools iteration %d: %w", iter, err)
		}

		// Collect tool outputs for loop detection
		for _, p := range lastMsg.Parts {
			if tc, ok := p.(llms.ToolCall); ok {
				found := false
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
								found = true
								break
							}
						}
					}
					if found {
						break
					}
				}
			}
		}

		// Loop detection: check if the execution history contains a
		// repeating cycle where every step has identical (tool, input, output).
		// Only flag a dead loop if the cycle has repeated >= repLimit times.
		if cycleLen, loop := detectExecLoop(execSteps); loop {
			cycles := len(execSteps) / cycleLen
			if cycles >= repLimit {
				logging.L().Warn("browser_exec_loop_detected",
					"session_id", sessionID,
					"cycle_len", cycleLen,
					"cycles", cycles,
					"rep_limit", repLimit,
				)
				// Truncate messages back to before the assistant(tool_calls)
				// that triggered this iteration, so the final LLM call below
				// sees a clean history.
				state.Messages = state.Messages[:msgBeforeTools]
				nag := prompts.MustLoad("loop_detected_browser.md")
				state.Messages = append(state.Messages, llms.TextParts(llms.ChatMessageTypeHuman, nag))
				break
			}
		}

		// Check for denied operations in tool responses
		for i := len(state.Messages) - 1; i >= 0; i-- {
			msg := state.Messages[i]
			if msg.Role != llms.ChatMessageTypeTool {
				break
			}
			for _, part := range msg.Parts {
				if tc, ok := part.(llms.ToolCallResponse); ok {
					if strings.Contains(tc.Content, "USER REJECTED:") ||
						strings.Contains(tc.Content, "SECURITY BLOCKED:") {
						rejectionMsg := prompts.MustLoad("task_blocked_browser.md")
						return rejectionMsg, nil
					}
				}
			}
		}
	}

	// Max iterations — force final answer
	finalMsg := llms.TextParts(llms.ChatMessageTypeHuman,
		prompts.MustLoad("max_iterations_browser.md"))
	state.Messages = append(state.Messages, finalMsg)

	resp, err := s.llm.GenerateContent(ctx, state.Messages)
	if err != nil || len(resp.Choices) == 0 {
		return prompts.MustLoad("browser_max_iters_no_result.md"), nil
	}
	answer := sanitizeLLMResponse(resp.Choices[0].Content)
	if answer == "" {
		answer = prompts.MustLoad("browser_no_summary.md")
	}
	emitStatus(StatusCompleted, "浏览器任务完成（已达最大轮次）")
	return answer, nil
}

// ====================================================================
// Email Fast Path — single-agent optimized ReAct loop for email tasks
// ====================================================================
//
// runEmailFastPath implements the email-optimized fast path that:
//  1. Uses a SyhaStateGraph (agent ↔ tools) LangGraph loop
//  2. Enforces a strict pipeline via system prompt (search → get → attachments → summarize)
//  3. Limits to 10 iterations (email tasks are bounded)
//  4. Skips Planner, Reflection, and Synthesis overhead
//
// This prevents the LLM Planner from creating overlapping workers that
// all independently search emails, which causes duplicated work and
// conflicting results.
func (s *SupervisorAgent) runEmailFastPath(
	ctx context.Context,
	sessionID, userInput string,
	toolList []tools.Tool,
	toolDefs []llms.Tool,
	nameToTool map[string]tools.Tool,
	conversationHistory []llms.MessageContent,
	onStreamToken func(string),
	onThinking func(string),
	onStatus func(*StatusEvent),
	onTrace func(*TraceEvent),
	emitStatus func(StatusPhase, string),
	confirmCallback func(string, string, string) (bool, string),
	deniedTargets *map[string]bool,
) (string, error) {

	// === Phase 1: Build email-specific system prompt ===
	fastPrompt := buildEmailFastPrompt(userInput)

	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, fastPrompt),
	}

	// Add conversation history
	messages = append(messages, conversationHistory...)

	// Add user message
	messages = append(messages, llms.TextParts(llms.ChatMessageTypeHuman, userInput))

	if onTrace != nil {
		onTrace(NewTrace(sessionID, TracePhaseBrowserStart, true).
			setContent("Email fast path: single-agent pipeline for email processing"))
	}

	emitStatus(StatusBrowserOperating, "邮件管线执行中...")

	// === Phase 2: Build SyhaStateGraph — agent ↔ tools loop ===
	g := NewSyhaStateGraph("email_fast_path")

	// Agent node: LLM call with email tools
	g.AddNode("agent", makeAgentNode(&agentNodeConfig{
		llm:           s.llm,
		toolDefs:      toolDefs,
		nameToTool:    nameToTool,
		systemPrompt:  fastPrompt,
		onStreamToken: onStreamToken,
		onThinking:    onThinking,
		onStatus:      onStatus,
		onTrace:       onTrace,
		sessionID:     sessionID,
		usage:         nil,
	}))

	// Tool node: executes email tool calls
	g.AddNode("tools", makeToolNode(&toolNodeConfig{
		nameToTool:      nameToTool,
		onStatus:        onStatus,
		onTrace:         onTrace,
		sessionID:       sessionID,
		securityScan:    s.securityScan,
		confirmCallback: confirmCallback,
	}))

	// Edges
	g.SetEntryPoint("agent")
	g.AddConditionalEdges("agent", routeAfterAgent, map[string]string{
		"tools":  "tools",
		graphEnd: graphEnd,
	})
	g.AddEdge("tools", "agent")

	// Compile
	runnable, err := g.Compile()
	if err != nil {
		return "", fmt.Errorf("compile email fast path graph: %w", err)
	}

	// === Phase 3: Execute with iteration limit ===
	maxIters := s.config.MaxEmailIterations
	if maxIters <= 0 {
		maxIters = 10
	}
	state := newState(messages)
	state.Meta[metaKeyIteration] = 0
	state.Meta[metaKeyMaxIter] = maxIters
	state.Meta[metaKeyUserInput] = userInput
	state.Meta[metaKeySessionID] = sessionID

	execSteps := make([]execStep, 0, maxIters*2)
	repLimit := s.config.RepetitionLimit
	if repLimit <= 0 {
		repLimit = 3
	}

	var finalAnswer string
	for iter := 0; iter < maxIters; iter++ {
		select {
		case <-ctx.Done():
			return prompts.MustLoad("task_cancelled.md"), nil
		default:
		}

		if onStatus != nil {
			onStatus(NewStatus(sessionID, StatusBrowserOperating,
				fmt.Sprintf("邮件处理中 (第%d轮)...", iter+1)))
		}

		logging.L().Info("email_fast_iteration",
			"session_id", sessionID,
			"iteration", iter+1,
			"msg_count", len(state.Messages),
		)

		// Approach-limit hint
		if iter >= maxIters-2 {
			hintMsg := prompts.MustRender("approach_limit_hint_email.template.md", map[string]string{
				"iteration":     fmt.Sprintf("%d", iter+1),
				"maxIterations": fmt.Sprintf("%d", maxIters),
			})
			state.Messages = append(state.Messages, llms.TextParts(llms.ChatMessageTypeHuman, hintMsg))
		}

		state.Meta[metaKeyIteration] = iter

		// Run agent node
		state, err = runnable.graph.nodes["agent"](ctx, state)
		if err != nil {
			return "", fmt.Errorf("email agent iteration %d: %w", iter, err)
		}

		// Check for tool calls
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
					finalAnswer = sanitizeThinkOutput(sanitizeLLMResponse(tc.Text))
					break
				}
			}
			if finalAnswer == "" {
				finalAnswer = prompts.MustLoad("email_done_default.md")
			}
			logging.L().Info("email_fast_done",
				"session_id", sessionID,
				"iteration", iter+1,
				"answer_len", len(finalAnswer),
			)
			emitStatus(StatusCompleted, "邮件任务完成")
			return finalAnswer, nil
		}

		// Denial check
		denialDetected := false
		for _, p := range lastMsg.Parts {
			if tc, ok := p.(llms.ToolCall); ok {
				targets := extractDenialTargets(tc.FunctionCall.Name, tc.FunctionCall.Arguments)
				for _, tgt := range targets {
					if (*deniedTargets)[tgt] {
						denialDetected = true
						break
					}
				}
				if denialDetected {
					break
				}
			}
		}
		if denialDetected {
			rejectionMsg := prompts.MustLoad("task_denied_retry.md")
			return rejectionMsg, nil
		}

		// Execute tools
		msgBeforeTools := len(state.Messages)
		state, err = runnable.graph.nodes["tools"](ctx, state)
		if err != nil {
			return "", fmt.Errorf("email tools iteration %d: %w", iter, err)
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

		// Loop detection
		if cycleLen, loop := detectExecLoop(execSteps); loop {
			cycles := len(execSteps) / cycleLen
			if cycles >= repLimit {
				logging.L().Warn("email_exec_loop_detected",
					"session_id", sessionID,
					"cycle_len", cycleLen,
					"cycles", cycles,
					"rep_limit", repLimit,
				)
				state.Messages = state.Messages[:msgBeforeTools]
				nag := prompts.MustLoad("loop_detected_email.md")
				state.Messages = append(state.Messages, llms.TextParts(llms.ChatMessageTypeHuman, nag))
				break
			}
		}

		// Check for denied operations in tool responses
		for i := len(state.Messages) - 1; i >= 0; i-- {
			msg := state.Messages[i]
			if msg.Role != llms.ChatMessageTypeTool {
				break
			}
			for _, part := range msg.Parts {
				if tc, ok := part.(llms.ToolCallResponse); ok {
					if strings.Contains(tc.Content, "USER REJECTED:") ||
						strings.Contains(tc.Content, "SECURITY BLOCKED:") {
						rejectionMsg := prompts.MustLoad("task_blocked_email.md")
						return rejectionMsg, nil
					}
				}
			}
		}
	}

	// Max iterations — force final answer
	finalMsg := llms.TextParts(llms.ChatMessageTypeHuman,
		prompts.MustLoad("max_iterations_email.md"))
	state.Messages = append(state.Messages, finalMsg)

	resp, err := s.llm.GenerateContent(ctx, state.Messages)
	if err != nil || len(resp.Choices) == 0 {
		return prompts.MustLoad("email_max_iters_no_result.md"), nil
	}
	answer := sanitizeLLMResponse(resp.Choices[0].Content)
	if answer == "" {
		answer = prompts.MustLoad("email_no_summary.md")
	}
	emitStatus(StatusCompleted, "邮件任务完成（已达最大轮次）")
	return answer, nil
}

// buildSkillContext matches user input against skills.
func (s *SupervisorAgent) buildSkillContext(userInput string) string {
	matchedSkills := s.skillManager.Match(userInput, 0.5)
	if len(matchedSkills) == 0 {
		return "未匹配到特定技能。使用 skill_list 查看可用技能。"
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("**已匹配 %d 个技能：**\n", len(matchedSkills)))
	for _, sk := range matchedSkills {
		sb.WriteString(fmt.Sprintf("- **%s** (id: %s): %s\n", sk.Name, sk.ID, sk.Description))
		if sk.PromptTemplate != "" {
			sb.WriteString(fmt.Sprintf("  指南: %s\n", truncate(sk.PromptTemplate, 500)))
		}
	}
	return sb.String()
}

// checkFunctionCallingCapability sends a minimal prompt with tools to verify
// the model can produce tool_calls. Returns true if tool calling works, false
// otherwise, with a diagnostic note.
func (s *SupervisorAgent) checkFunctionCallingCapability(
	ctx context.Context,
	toolDefs []llms.Tool,
) (bool, string) {
	if len(toolDefs) == 0 {
		return true, "" // no tools available, nothing to check
	}

	logging.L().Info("supervisor_fc_capability_check_start")
	// 30s timeout — must be generous enough for proxy chains and loaded APIs.
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	// Minimal prompt that exercises the tool-calling code path without
	// asking the model to do anything destructive.
	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem,
			prompts.MustLoad("fc_capability_check.md")),
		llms.TextParts(llms.ChatMessageTypeHuman,
			"请用 file_list 工具列出当前目录下的文件（参数 path=\".\"），不要输出文本说明。"),
	}

	resp, err := s.llm.GenerateContent(checkCtx, messages,
		llms.WithTools(toolDefs),
		// NOTE: do NOT set WithToolChoice("auto") — some API gateways reject
		// the tool_choice field or handle it incorrectly.  The OpenAI-compatible
		// default (auto when tools are present) is sufficient for this probe.
		llms.WithTemperature(0),
		llms.WithMaxTokens(64),
	)
	if err != nil {
		// CRITICAL: A network / timeout / infrastructure error does NOT mean
		// the model lacks function-calling support.  Treat it as "check
		// inconclusive" and allow the pipeline to proceed — the pipeline has
		// its own safeguards for genuinely unsupported models.
		logging.L().Warn("supervisor_fc_capability_check_inconclusive",
			"error", err,
			"note", "network/timeout/infra — assuming model supports FC, letting pipeline decide",
		)
		return true, ""
	}

	if len(resp.Choices) == 0 {
		logging.L().Warn("supervisor_fc_capability_check_empty_choices",
			"note", "empty choices — assuming model supports FC, letting pipeline decide",
		)
		return true, ""
	}

	if len(resp.Choices[0].ToolCalls) == 0 {
		content := resp.Choices[0].Content

		// Thinking / reasoning models (e.g. qwen3_32b, deepseek-r1) emit
		// <think>...</think> blocks BEFORE their tool calls.  In a non-streaming
		// single-turn probe the API may only return the <think> portion without
		// the subsequent tool_calls — but these models ALL support function
		// calling.  Treat <think>-only responses as "inconclusive → pass".
		if strings.Contains(content, "<think>") {
			logging.L().Warn("supervisor_fc_capability_check_thinking_model",
				"content_preview", truncate(content, 120),
				"note", "thinking-model <think> tag detected — assuming FC capable",
			)
			return true, ""
		}

		// We received a real LLM response with NO <think> tag and NO tool calls.
		// This is strong evidence the model does not support function calling.
		contentPreview := truncate(content, 120)
		logging.L().Warn("supervisor_fc_capability_check_no_tools",
			"content_preview", contentPreview,
		)
		return false, fmt.Sprintf(
			"模型未调用工具，仅返回了文本（前120字预览：%s）。\n"+
				"这表明模型不支持或未正确实现 Function Calling。",
			contentPreview,
		)
	}

	logging.L().Info("supervisor_fc_capability_check_passed",
		"num_tool_calls", len(resp.Choices[0].ToolCalls),
	)
	return true, ""
}

// isNoToolsEverError checks whether the error is a "worker never called any tool"
// error (i.e. LLM produced text without function calls). This error indicates
// the model may not support function calling at all.
func isNoToolsEverError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "未调用任何工具就结束") ||
		strings.Contains(msg, "doesn't support function calling") ||
		strings.Contains(msg, "产生了幻觉")
}

// allWorkersFailed checks whether every worker in the plan returned an error
// or was skipped. Returns true if ALL workers failed, along with a summary.
func allWorkersFailed(plan []SubTask, workerResults map[string]string) (bool, string) {
	if len(plan) == 0 {
		return false, ""
	}
	failCount := 0
	for _, t := range plan {
		result := workerResults[t.ID]
		if result == "" {
			// Empty result also counts as failure
			failCount++
			continue
		}
		if strings.Contains(result, "Worker 执行出错") ||
			strings.Contains(result, "Worker 被跳过") ||
			strings.Contains(result, "未调用任何工具") {
			failCount++
		}
	}
	if failCount < len(plan) {
		return false, ""
	}

	// Build a human-readable summary
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("所有 %d 个 Worker 均执行失败：\n", len(plan)))
	for _, t := range plan {
		r := workerResults[t.ID]
		if len(r) > 200 {
			r = r[:200] + "..."
		}
		sb.WriteString(fmt.Sprintf("\n- **%s**（%s）：%s\n", t.Role, t.ID, r))
	}
	return true, sb.String()
}
