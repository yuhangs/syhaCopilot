package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sync"

	"github.com/google/uuid"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/tools"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/syha/syha-app/internal/agent"
	"github.com/syha/syha-app/internal/browser"
	"github.com/syha/syha-app/internal/codeexec"
	"github.com/syha/syha-app/internal/config"
	"github.com/syha/syha-app/internal/db"
	"github.com/syha/syha-app/internal/dependency"
	syhamail "github.com/syha/syha-app/internal/email"
	"github.com/syha/syha-app/internal/enterprise"
	"github.com/syha/syha-app/internal/filesys"
	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/mcp"
	"github.com/syha/syha-app/internal/memory"
	"github.com/syha/syha-app/internal/models"
	"github.com/syha/syha-app/internal/prompts"
	"github.com/syha/syha-app/internal/proxy"
	"github.com/syha/syha-app/internal/security"
	"github.com/syha/syha-app/internal/skill"
	syhatool "github.com/syha/syha-app/internal/tool"
)

// Handler is the primary Wails JS Bridge binding.
// All public methods are exposed to the React frontend via Wails v2.
type Handler struct {
	ctx            context.Context
	db             *db.DB
	config         *config.Config
	dataRoot       string
	logDir         string
	fileManager    *filesys.FileManager
	memoryMgr      *memory.Manager
	skillMgr       *skill.Manager
	agentMgr       *agent.AgentManager
	securityScan   *security.Scanner
	mcpClient      *mcp.Client
	codeExec       *codeexec.Executor
	toolRegistry   *syhatool.Registry
	reactAgent    *agent.ReactAgent
	supervisor    *agent.SupervisorAgent
	scheduleTool   *syhatool.ScheduleTaskTool
	depManager     *dependency.Manager
	proxyMgr       *proxy.Manager
	browserMgr     *browser.BrowserManager
	browserTools   *browser.BrowserTools
	emailMgr       *syhamail.Manager

	// activeSessionID is set when an agent task is running. It allows the browser
	// OnStatusChange callback to also emit agent:status events so the chat placeholder
	// can show browser launch progress during agent tool execution.
	activeSessionID string

	// sessionCancels stores cancel functions for active agent tasks, keyed by
	// session ID. StopTask calls the cancel function to interrupt execution.
	sessionCancels   map[string]context.CancelFunc
	sessionCancelsMu sync.Mutex

	// pendingConfirmations maps callID → chan bool for blocking tool execution
	// until the user responds to a security confirmation dialog.
	pendingConfirmations sync.Map

	// 🔍 浏览器启动延迟埋点：记录前端首次 poll 和后端首次 status emit 的时间
	browserFirstPollLogged bool
	browserFirstEventLogged bool
}

// NewHandler creates the API handler and initializes all subsystems.
func NewHandler(database *db.DB, cfg *config.Config, dataRoot, logDir string) *Handler {
	if cfg == nil {
		cfg = config.DefaultConfig()
	}

	h := &Handler{
		db:             database,
		config:         cfg,
		dataRoot:       dataRoot,
		logDir:         logDir,
		fileManager:    filesys.NewFileManager(filepath.Join(dataRoot, "tmp")),
		toolRegistry:   syhatool.NewRegistry(),
		mcpClient:      mcp.NewClient(),
		sessionCancels: make(map[string]context.CancelFunc),
	}

	// Memory system
	h.memoryMgr = memory.NewManager(database)

	// Skill system
	h.skillMgr = skill.NewManager(filepath.Join(dataRoot, "skills"))

	// Agent system (LangChain-compatible persistent storage)
	h.agentMgr = agent.NewAgentManager(filepath.Join(dataRoot, "agents"))

	// Security scanner
	riskOverrides := make(map[string]security.RiskLevel)
	for k, v := range cfg.Security.RiskOverrides {
		riskOverrides[k] = security.RiskLevel(v)
	}
	h.securityScan = security.NewScanner(
		cfg.Security.CommandBlacklist,
		cfg.Security.PathBlacklist,
		cfg.Security.PackageWhitelist,
		riskOverrides,
		security.RiskLevel(cfg.Security.DefaultRiskLevel),
	)

	// Proxy manager — initialize before code executor and tools
	if cfg.Proxy.Enabled && cfg.Proxy.URL != "" {
		h.proxyMgr = proxy.NewManager(proxy.Config{
			Enabled:        cfg.Proxy.Enabled,
			URL:            cfg.Proxy.URL,
			Username:       cfg.Proxy.Username,
			Password:       cfg.Proxy.Password,
			NoProxy:        cfg.Proxy.NoProxy,
			PipMirrorURL:   cfg.Proxy.PipMirrorURL,
			NpmRegistryURL: cfg.Proxy.NpmRegistryURL,
		})
		logging.L().Info("proxy enabled",
			"url", h.proxyMgr.MaskedURL(),
			"no_proxy", cfg.Proxy.NoProxy,
			"pip_mirror", cfg.Proxy.PipMirrorURL,
			"npm_registry", cfg.Proxy.NpmRegistryURL,
		)
	}

	// Code executor — pass proxy env vars so subprocesses can reach external networks.
	// Temporary execution sandboxes live under syha-data/tmp/exec/ and are cleaned up after each run.
	execWorkDir := filepath.Join(dataRoot, "tmp", "exec")
	codeTimeout := time.Duration(cfg.Execution.CodeTimeoutSeconds) * time.Second
	maxOutput := cfg.Execution.MaxOutputBytes
	if maxOutput <= 0 {
		maxOutput = 1 << 20
	}
	var proxyEnv []string
	var depEnv []string
	if h.proxyMgr != nil {
		proxyEnv = h.proxyMgr.SubprocessEnv()
		depEnv = h.proxyMgr.DepEnv()
	}
	h.codeExec = codeexec.NewExecutor(execWorkDir, codeTimeout, maxOutput, proxyEnv)

	// Dependency manager — tracks installed packages persistently via DB
	h.depManager = dependency.NewManager(
		cfg.Security.PackageWhitelist,
		database.ListInstalledPackages,
		database.InsertInstalledPackage,
		depEnv,
	)
	if err := h.depManager.Init(); err != nil {
		logging.L().Error("dep manager init failed", "error", err)
	}

	// Tool registry with all built-in tools
	// Wire proxy-aware HTTP client if proxy is enabled (MCP client does NOT use proxy)
	var proxyClient *http.Client
	if h.proxyMgr != nil {
		proxyClient = h.proxyMgr.HTTPClient()
	}
	// Email manager — always created, tools registered conditionally
	h.emailMgr = syhamail.NewManager(&cfg.Email)

	syhatool.RegisterBuiltinTools(h.toolRegistry, &syhatool.ToolOptions{
		FileManager:  h.fileManager,
		Executor:     h,
		CodeExecutor: h.codeExec,
		Scheduler:    nil,
		DepManager:   h.depManager,
		SkillManager: h.skillMgr,
		SkillsDir:    dataRoot + "/skills",
		AgentStore:   h.agentMgr,
		HTTPClient:   proxyClient,
		EmailManager: h.emailMgr,
	})

	// Browser automation — initialized lazily on first use, but config is read now
	if cfg.Execution.EnableBrowser {
		h.browserMgr = browser.New(browser.Config{
			Enabled:             cfg.Execution.EnableBrowser,
			Headless:            cfg.Execution.BrowserHeadless,
			TimeoutSeconds:      cfg.Execution.BrowserTimeout,
			LoginTimeoutSeconds: cfg.Execution.BrowserLoginTimeout,
			Width:               1280,
			Height:              900,
			StealthMode:         true,
		})
		// Set up login callback to notify frontend
		h.browserMgr.OnLoginRequired = func(url string) {
			logging.L().Info("browser_login_required_event", "url", url)
			runtime.EventsEmit(h.ctx, "agent:login_required", url)
		}
		// Set up status-change callback to notify frontend during browser launch.
		// The frontend can subscribe to "browser:status" events to show real-time
		// progress like "浏览器正在读取配置信息..." instead of a frozen UI.
		// When an agent task is active (activeSessionID is set), also emit
		// agent:status so the chat message placeholder shows the progress.
		h.browserMgr.OnStatusChange = func(phase, message string) {
			ts := time.Now().UnixMilli()
			// 🔍 首次状态变更事件标记
			if !h.browserFirstEventLogged {
				h.browserFirstEventLogged = true
				logging.L().Info("perf_browser_backend_first_emit",
					"phase", phase,
					"message", message,
					"timestamp_unix_ms", ts,
				)
			}
			logging.L().Info("browser_status_change",
				"phase", phase,
				"message", message,
				"timestamp_unix_ms", ts,
			)
			if h.ctx != nil {
				// Global browser status event (for BrowserToolbar)
				runtime.EventsEmit(h.ctx, "browser:status", map[string]string{
					"phase":   phase,
					"message": message,
				})
				// If an agent task is running, also emit agent:status so the
				// chat placeholder shows "浏览器正在读取配置信息..." etc.
				if h.activeSessionID != "" {
					agentPhase := "browser_starting"
					if phase == "browser_ready" {
						agentPhase = "browser_operating"
					} else if phase == "browser_error" {
						agentPhase = "error"
					}
					statusData := map[string]interface{}{
						"status":     agentPhase,
						"message":    message,
						"session_id": h.activeSessionID,
					}
					statusJSON, _ := json.Marshal(statusData)
					runtime.EventsEmit(h.ctx, "agent:status", string(statusJSON))
				}
			}
		}
		h.browserTools = browser.NewBrowserTools(h.browserMgr)
		// Register browser tools into the tool registry
		for _, t := range h.browserTools.All() {
			h.toolRegistry.Register(t)
		}
		logging.L().Info("browser_tools_registered",
			"count", 10,
			"headless", cfg.Execution.BrowserHeadless,
		)
	}

	return h
}

// Startup is called by Wails when the application starts.
func (h *Handler) Startup(ctx context.Context) {
	t0 := time.Now()
	h.ctx = ctx
	logging.L().Info("syha handler started",
		"timestamp_unix_ms", t0.UnixMilli(),
	)

	// Load and connect MCP servers
	mcpStart := time.Now()
	h.loadMCPServers()
	logging.L().Info("perf_browser_mcp_loaded",
		"elapsed_ms", time.Since(mcpStart).Milliseconds(),
	)

	// Launch browser if enabled
	if h.browserMgr != nil && h.browserMgr.IsEnabled() {
		// 🔧 立即推送 browser_starting 状态到前端，避免 UI 显示"未启动"长达 14 秒
		runtime.EventsEmit(ctx, "browser:status", map[string]string{
			"phase":   "browser_starting",
			"message": "浏览器正在启动...",
		})
		logging.L().Info("perf_browser_launch_goroutine_spawn",
			"elapsed_since_startup_ms", time.Since(t0).Milliseconds(),
		)
		go func() {
			logging.L().Info("perf_browser_goroutine_started",
				"elapsed_since_startup_ms", time.Since(t0).Milliseconds(),
			)
			if err := h.browserMgr.Launch(); err != nil {
				logging.L().Error("browser_auto_launch_failed", "error", err)
			}
		}()
	} else {
		logging.L().Info("perf_browser_skipped",
			"browserMgr_nil", h.browserMgr == nil,
			"browserMgr_enabled", h.browserMgr != nil && h.browserMgr.IsEnabled(),
		)
	}
}

// loadMCPServers loads MCP server configs and connects to auto-start servers.
func (h *Handler) loadMCPServers() {
	servers, err := config.LoadMCPServers(config.MCPConfigPath(h.dataRoot))
	if err != nil {
		logging.L().Error("load MCP servers failed", "error", err)
		return
	}
	for _, srv := range servers {
		if srv.AutoStart && srv.Enabled {
			if _, err := h.mcpClient.Connect(srv); err != nil {
				logging.L().Error("MCP connect failed", "server", srv.ServerName, "error", err)
			}
		}
	}

	// Register MCP tools into the tool registry
	mcpTools := h.mcpClient.ListTools()
	for _, t := range mcpTools {
		h.toolRegistry.Register(t)
	}
}

// ---- Session Management ----

// CreateSession creates a new conversation session.
func (h *Handler) CreateSession(title string) (*models.Session, error) {
	now := time.Now()
	session := &models.Session{
		SessionID: uuid.New().String(),
		Title:     title,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := h.db.CreateSession(session); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	logging.L().Info("session created", "session_id", session.SessionID, "title", title)
	return session, nil
}

// GetSessions returns all active sessions.
func (h *Handler) GetSessions() ([]models.SessionSummary, error) {
	return h.db.ListSessions()
}

// GetSession retrieves a single session.
func (h *Handler) GetSession(sessionID string) (*models.Session, error) {
	return h.db.GetSession(sessionID)
}

// UpdateSessionTitle updates the session title.
func (h *Handler) UpdateSessionTitle(sessionID, title string) error {
	return h.db.UpdateSessionTitle(sessionID, title)
}

// ArchiveSession archives a session.
func (h *Handler) ArchiveSession(sessionID string) error {
	return h.db.ArchiveSession(sessionID)
}

// DeleteSession deletes a session and its messages.
func (h *Handler) DeleteSession(sessionID string) error {
	return h.db.DeleteSession(sessionID)
}

// DeleteAllSessions performs a complete workspace reset:
//   - Deletes all sessions and messages from the database
//   - Clears all long-term memories
//   - Clears short-term/working memory
//   - Cleans up workspace temporary files
//   - Resets pending security confirmations
//   - Re-initializes security scanner to default state
//
// This returns the workspace to its initial "factory" state while
// preserving user configuration (model settings, proxy, etc.).
func (h *Handler) DeleteAllSessions() string {
	var results []string

	// 1. Delete all sessions and messages from database
	n, err := h.db.DeleteAllSessions()
	if err != nil {
		logging.L().Error("delete_all_sessions_error", "error", err)
		return "删除失败"
	}
	results = append(results, fmt.Sprintf("已删除 %d 个会话", n))
	logging.L().Info("delete_all_sessions", "count", n)

	// 2. Clear all long-term memories
	if err := h.memoryMgr.ForgetAll(); err != nil {
		logging.L().Error("delete_all_memories_error", "error", err)
	} else {
		results = append(results, "已清除所有长期记忆")
		logging.L().Info("all_memories_cleared")
	}

	// 3. Clear short-term and working memory (in-memory only)
	h.memoryMgr.ClearWorking()
	results = append(results, "已清除工作记忆")
	logging.L().Info("working_memory_cleared")

	// 4. Clean up workspace temporary files
	tmpDir := filepath.Join(h.dataRoot, "tmp")
	if err := cleanWorkspaceTmp(tmpDir); err != nil {
		logging.L().Warn("clean_workspace_tmp_error", "error", err)
	} else {
		results = append(results, "已清理工作区临时文件")
		logging.L().Info("workspace_tmp_cleaned", "dir", tmpDir)
	}

	// 5. Clear all pending security confirmations
	h.pendingConfirmations.Range(func(key, value interface{}) bool {
		h.pendingConfirmations.Delete(key)
		return true
	})
	results = append(results, "已重置安全确认状态")
	logging.L().Info("security_confirmations_reset")

	// 6. Reset browser login state if browser is running
	if h.browserMgr != nil && h.browserMgr.IsRunning() {
		h.browserMgr.ResetLoginState()
	}

	return strings.Join(results, "；")
}

// cleanWorkspaceTmp removes all files in the workspace tmp directory
// but preserves the directory structure itself (exec/ subdir).
func cleanWorkspaceTmp(tmpDir string) error {
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return fmt.Errorf("read tmp dir: %w", err)
	}
	for _, entry := range entries {
		path := filepath.Join(tmpDir, entry.Name())
		if err := os.RemoveAll(path); err != nil {
			logging.L().Warn("failed to remove tmp entry", "path", path, "error", err)
		}
	}
	// Re-create exec subdirectory for code execution sandbox
	execDir := filepath.Join(tmpDir, "exec")
	if err := os.MkdirAll(execDir, 0755); err != nil {
		return fmt.Errorf("re-create exec dir: %w", err)
	}
	return nil
}

// GetMessages returns all messages for a session.
func (h *Handler) GetMessages(sessionID string) ([]models.Message, error) {
	return h.db.GetMessages(sessionID)
}

// DeleteMessage removes a single message from a session.
func (h *Handler) DeleteMessage(sessionID, messageID string) error {
	return h.db.DeleteMessage(sessionID, messageID)
}

// ClearHistory removes all messages for a session (but preserves the session itself).
// Also clears short-term memory so the LLM context is fully reset.
func (h *Handler) ClearHistory(sessionID string) error {
	if err := h.db.ClearMessages(sessionID); err != nil {
		return err
	}
	// Clear short-term conversation memory so old context won't leak into new messages
	if h.memoryMgr != nil {
		_ = h.memoryMgr.Clear(context.Background(), sessionID)
	}
	return nil
}

// ---- Chat / Agent Interaction ----

// SendMessage sends a user message and runs the agent.
// Returns the agent's response text.
func (h *Handler) SendMessage(sessionID, input string) (string, error) {
	if input == "" {
		return "", fmt.Errorf("empty input")
	}

	// Track the active session so browser OnStatusChange can also emit
	// agent:status events during lazy browser launch inside tool calls.
	h.activeSessionID = sessionID
	defer func() { h.activeSessionID = "" }()

	logging.L().Info("user_send_message",
		"session_id", sessionID,
		"input_len", len(input),
		"input", input,
	)

	// Get all active tools
	allTools := h.toolRegistry.ToLangchainTools()

	// Initialize the agent if needed
	if h.reactAgent == nil {
		if err := h.initAgent(); err != nil {
			logging.L().Error("agent init failed", "error", err)
			return "", fmt.Errorf("agent initialization failed: %w", err)
		}
	}

	// Determine if we should use multi-agent mode
	useMultiAgent := h.config.Agent.EnableMultiAgent

	// Notify frontend that a new task is starting (resets task panel state)
	logging.L().Info("emit_agent_task_reset", "session_id", sessionID, "mode", map[bool]string{true: "multi", false: "single"}[useMultiAgent])
	runtime.EventsEmit(h.ctx, "agent:task_reset", sessionID)

	// Log the system prompt to the log file for debugging
	logging.L().Info("agent_system_prompt_full",
		"session_id", sessionID,
		"prompt", h.buildSystemPrompt(input),
	)

	// Run the agent with a cancellable context so StopTask can interrupt it.
	ctx, cancel := context.WithCancel(context.Background())
	h.sessionCancelsMu.Lock()
	h.sessionCancels[sessionID] = cancel
	h.sessionCancelsMu.Unlock()
	defer func() {
		h.sessionCancelsMu.Lock()
		delete(h.sessionCancels, sessionID)
		h.sessionCancelsMu.Unlock()
		cancel()
	}()

	var result string
	var err error

	// Accumulators for rich metadata to persist alongside the message.
	var traceEvents []*agent.TraceEvent
	var reasoningBuf strings.Builder
	var usage agent.TokenUsage

	if useMultiAgent {
		// Multi-agent orchestration mode
		logging.L().Info("agent_mode_selected",
			"session_id", sessionID,
			"mode", "multi_agent",
		)
		result, err = h.runMultiAgent(ctx, sessionID, input, allTools, &traceEvents, &reasoningBuf, &usage)
	} else {
		// Single-agent mode
		logging.L().Info("agent_mode_selected",
			"session_id", sessionID,
			"mode", "single_agent",
		)
		result, err = h.runSingleAgent(ctx, sessionID, input, allTools, &traceEvents, &reasoningBuf, &usage)
	}

	if err != nil {
		logging.L().Error("agent run failed",
			"session_id", sessionID,
			"error", err,
			"error_type", fmt.Sprintf("%T", err),
		)
		// Save user message + error as assistant message
		h.saveMessage(sessionID, models.RoleUser, input, "", 0, "", "", "")
		errMsg := fmt.Sprintf("Sorry, an error occurred: %v", err)
		h.saveMessage(sessionID, models.RoleAssistant, errMsg, "", 0, "", "", "")
		runtime.EventsEmit(h.ctx, "agent:error", err.Error())
		return "", err
	}

	// Estimate output tokens if not already counted
	if usage.CompletionTokensEstimate == 0 {
		usage.CompletionTokensEstimate = agent.EstimateTokens(result)
	}
	// Also estimate input if not estimated by the agent
	if usage.PromptTokensEstimate == 0 {
		usage.PromptTokensEstimate = agent.EstimateTokens(input) + agent.EstimateTokens(h.config.Agent.SystemPrompt)
	}

	tokenCount := usage.BestTotal()

	logging.L().Info("agent_token_usage",
		"session_id", sessionID,
		"prompt_est", usage.PromptTokensEstimate,
		"completion_est", usage.CompletionTokensEstimate,
		"prompt_actual", usage.PromptTokensActual,
		"completion_actual", usage.CompletionTokensActual,
		"final_count", tokenCount,
	)

	// Serialize accumulated trace events and reasoning for persistent storage
	traceJSON := serializeTraces(traceEvents)
	reasoningText := reasoningBuf.String()

	// Save user message + assistant response to DB with full metadata
	h.saveMessage(sessionID, models.RoleUser, input, "", tokenCount/2, "", "", "")
	h.saveMessage(sessionID, models.RoleAssistant, result, "", tokenCount, traceJSON, reasoningText, "")

	// Update session timestamp
	h.db.UpdateSessionTitle(sessionID, h.generateTitle(input))

	// --- Extract and persist memories from this conversation turn ---
	// Use a standalone context so the goroutine is not cancelled when
	// SendMessage returns and the request-scoped ctx is cancelled.
	go h.extractMemories(context.Background(), sessionID)

	// Notify frontend that the task completed normally
	runtime.EventsEmit(h.ctx, "agent:stopped", sessionID)
	logging.L().Info("send_message_complete",
		"session_id", sessionID,
		"result_len", len(result),
		"trace_count", len(traceEvents),
		"multi_agent", useMultiAgent,
	)

	return result, nil
}

// buildSystemPrompt constructs the full system prompt including matched skills and agents.
func (h *Handler) buildSystemPrompt(userInput string) string {
	sysMsg := h.config.Agent.SystemPrompt

	// 1. Inject matched skills based on trigger keywords
	matchedSkills := h.skillMgr.Match(userInput, 0.5)
	if len(matchedSkills) > 0 {
		for _, sk := range matchedSkills {
			if sysMsg != "" {
				sysMsg += "\n\n"
			}
			sysMsg += fmt.Sprintf("## Matched Skill: %s\n", sk.Name)
			if sk.PromptTemplate != "" {
				sysMsg += sk.PromptTemplate
			} else {
				sysMsg += sk.SystemPrompt
			}
		}
	}

	// 2. Append full skill inventory so the agent knows what exists
	availableSkills := h.skillMgr.GetAvailableSkills()
	if availableSkills != "" {
		sysMsg += availableSkills
	}

	// 3. Active injection: agents with auto_inject=true have their prompts injected
	injectedAgents := h.agentMgr.GetAutoInjectAgents()
	if len(injectedAgents) > 0 {
		sysMsg += "\n\n## 主动注入的 Agent 指令\n"
		for _, a := range injectedAgents {
			sysMsg += fmt.Sprintf("\n### Agent「%s」: %s\n", a.Name, a.Description)
			if a.PromptTemplate != "" {
				sysMsg += a.PromptTemplate + "\n"
			}
		}
	}

	// 4. Passive trigger: agents whose trigger_keywords match the user input
	triggeredAgents := h.agentMgr.MatchTriggerAgents(userInput)
	if len(triggeredAgents) > 0 {
		sysMsg += "\n\n## 被动触发的 Agent（用户输入匹配了触发关键词）\n"
		for _, a := range triggeredAgents {
			sysMsg += fmt.Sprintf("\n### Agent「%s」已激活: %s\n", a.Name, a.Description)
			if a.PromptTemplate != "" {
				sysMsg += a.PromptTemplate + "\n"
			}
		}
		logging.L().Info("passive_agent_triggered",
			"input", trunc(userInput, 80),
			"agents", len(triggeredAgents),
		)
	}

	// 5. Inject retrieved long-term memories relevant to the current input
	relevantMemories, err := h.memoryMgr.Retrieve(context.Background(), userInput, 5)
	if err == nil && len(relevantMemories) > 0 {
		sysMsg += "\n\n## 相关历史记忆 (Relevant Memories from Past Conversations)\n"
		for i, m := range relevantMemories {
			sysMsg += fmt.Sprintf("%d. [%s] %s\n", i+1, m.Memory.MemoryType, m.Memory.Content)
		}
		logging.L().Info("memory_injected_into_prompt",
			"num_memories", len(relevantMemories),
		)
	}

	return sysMsg
}

// StopTask cancels the currently running agent task.
func (h *Handler) StopTask(sessionID string) {
	h.sessionCancelsMu.Lock()
	cancel, ok := h.sessionCancels[sessionID]
	if ok {
		delete(h.sessionCancels, sessionID)
	}
	h.sessionCancelsMu.Unlock()

	if ok {
		logging.L().Info("task_cancelled_by_user",
			"session_id", sessionID,
		)
		cancel()
	}
	runtime.EventsEmit(h.ctx, "agent:stopped", sessionID)
}

// ConfirmRequest holds the details of a tool call that requires user confirmation.
type ConfirmRequest struct {
	CallID    string `json:"call_id"`
	ToolName  string `json:"tool_name"`
	ToolInput string `json:"tool_input"`
	Reason    string `json:"reason"`
}

// ConfirmToolCall is called by the frontend when the user approves or denies
// a high-risk tool operation. It unblocks the waiting tool node.
func (h *Handler) ConfirmToolCall(callID string, approved bool) error {
	chRaw, ok := h.pendingConfirmations.LoadAndDelete(callID)
	if !ok {
		return fmt.Errorf("no pending confirmation for call %s", callID)
	}
	ch, ok := chRaw.(chan bool)
	if !ok {
		return fmt.Errorf("invalid pending confirmation for call %s", callID)
	}
	ch <- approved
	return nil
}

// newConfirmCallback returns a blocking callback function that:
//  1. Emits "agent:confirm_required" to the frontend via Wails Events
//  2. Blocks on a channel until ConfirmToolCall is invoked
//  3. Returns the user's decision (approved, reason)
//
// This is bound to the tool execution node so high-risk operations
// (file_delete, file_write on critical paths) pause and wait for the user.
func (h *Handler) newConfirmCallback(sessionID string) func(toolName, toolInput, reason string) (bool, string) {
	return func(toolName, toolInput, reason string) (bool, string) {
		callID := uuid.New().String()
		ch := make(chan bool, 1)
		h.pendingConfirmations.Store(callID, ch)

		req := ConfirmRequest{
			CallID:    callID,
			ToolName:  toolName,
			ToolInput: toolInput,
			Reason:    reason,
		}
		data, _ := json.Marshal(req)
		runtime.EventsEmit(h.ctx, "agent:confirm_required", string(data))
		logging.L().Info("confirm_required_emitted",
			"session_id", sessionID,
			"call_id", callID,
			"tool", toolName,
			"reason", reason,
		)

		// Block indefinitely waiting for user response.
		// No timeout — user must explicitly approve or deny.
		approved := <-ch
		if approved {
			return true, ""
		}
		return false, "user denied the operation"
	}
}

// StreamAnswer streams the agent's answer via Wails Events.
func (h *Handler) StreamAnswer(sessionID string) {
	// This is handled via Wails Events emitted from the callback handler.
	// The frontend subscribes to "agent:answer", "agent:progress", "agent:error" events.
}

// runSingleAgent executes the task using the single-agent tool-calling loop.
func (h *Handler) runSingleAgent(ctx context.Context, sessionID, input string, allTools []tools.Tool, traceAcc *[]*agent.TraceEvent, reasoningAcc *strings.Builder, usage *agent.TokenUsage) (string, error) {
	logging.L().Info("run_single_agent_start", "session_id", sessionID, "input_len", len(input))

	// Generate browser context hint — tells the LLM what page the browser is on
	browserCtx := h.browserMgr.BuildBrowserContextHint()

	traceCount := 0
	confirmCB := h.newConfirmCallback(sessionID)
	result, err := h.reactAgent.Run(ctx, sessionID, input, allTools,
		func(trace *agent.TraceEvent) {
			if trace != nil {
				traceCount++
				if traceAcc != nil {
					*traceAcc = append(*traceAcc, trace)
				}
				data := trace.ToJSON()
				runtime.EventsEmit(h.ctx, "agent:trace", data)
				logging.L().Info("agent_trace_single",
					"session_id", sessionID,
					"phase", string(trace.Phase),
					"iteration", trace.Iteration,
					"worker_id", trace.WorkerID,
					"tool_name", trace.ToolName,
					"duration_ms", trace.DurationMs,
				)
			}
		},
		// Status callback — emits lightweight status updates for UI placeholder
		func(status *agent.StatusEvent) {
			if status != nil {
				data := status.ToJSON()
				runtime.EventsEmit(h.ctx, "agent:status", data)
				logging.L().Info("agent_status_emitted",
					"session_id", sessionID,
					"status", string(status.Status),
					"message", status.Message,
				)
			}
		},
		// Reasoning callback
		func(reasoning string) {
			runtime.EventsEmit(h.ctx, "agent:reasoning", reasoning)
			if reasoningAcc != nil {
				reasoningAcc.WriteString(reasoning)
				reasoningAcc.WriteByte('\n')
			}
		},
		// Answer callback — streams answer chunks to frontend
		func(answer string) {
			runtime.EventsEmit(h.ctx, "agent:answer", answer)
		},
		usage,
		confirmCB,
		browserCtx,
	)
	logging.L().Info("run_single_agent_done", "session_id", sessionID, "trace_count", traceCount)
	return result, err
}

// runMultiAgent executes the task using the multi-agent orchestrator.
func (h *Handler) runMultiAgent(ctx context.Context, sessionID, input string, allTools []tools.Tool, traceAcc *[]*agent.TraceEvent, reasoningAcc *strings.Builder, usage *agent.TokenUsage) (string, error) {
	logging.L().Info("multi_agent_mode", "session_id", sessionID)

	// Generate browser context hint — tells workers what page the browser is on
	browserCtx := h.browserMgr.BuildBrowserContextHint()

	traceCount := 0
	progressCount := 0
	confirmCB := h.newConfirmCallback(sessionID)
	result, err := h.supervisor.Run(ctx, sessionID, input, allTools,
		func(trace *agent.TraceEvent) {
			if trace == nil {
				return
			}
			traceCount++
			if traceAcc != nil {
				*traceAcc = append(*traceAcc, trace)
			}
			data := trace.ToJSON()
			runtime.EventsEmit(h.ctx, "agent:trace", data)

			// Emit agent:reasoning for LLM thinking content
			if trace.Phase == agent.TracePhaseWorkerReasoning || trace.Phase == agent.TracePhasePlanning {
				runtime.EventsEmit(h.ctx, "agent:reasoning", trace.Content)
				if reasoningAcc != nil {
					reasoningAcc.WriteString(trace.Content)
					reasoningAcc.WriteByte('\n')
				}
			}

			// Emit agent:progress for tool calls (TaskTab compatibility)
			if trace.Phase == agent.TracePhaseWorkerToolCall {
				progressCount++
				progressData, _ := json.Marshal(schema.AgentAction{
					Tool:      trace.ToolName,
					ToolInput: trace.ToolInput,
					Log:       fmt.Sprintf("[%s] %s calling tool: %s", trace.WorkerRole, trace.WorkerID, trace.ToolName),
				})
				runtime.EventsEmit(h.ctx, "agent:progress", string(progressData))
				logging.L().Info("emit_agent_progress_multi",
					"session_id", sessionID,
					"tool", trace.ToolName,
					"worker_id", trace.WorkerID,
				)
			}

			// Emit agent:task_info for ALL multi-agent worker phases so the
			// frontend TaskTab can render the full worker tree regardless of
			// whether agent:trace events are delivered by Wails runtime.
			switch trace.Phase {
			case agent.TracePhasePlanCreated,
				agent.TracePhaseWorkerStart,
				agent.TracePhaseWorkerComplete,
				agent.TracePhaseWorkerReasoning,
				agent.TracePhaseWorkerToolCall,
				agent.TracePhaseWorkerToolResult:
				logging.L().Info("emit_agent_task_info",
					"session_id", sessionID,
					"phase", string(trace.Phase),
					"worker_id", trace.WorkerID,
					"worker_role", trace.WorkerRole,
					"tool", trace.ToolName,
					"iteration", trace.Iteration,
				)
				runtime.EventsEmit(h.ctx, "agent:task_info", data)
			}
		},
		// Streaming token callback — emits each token as an answer chunk
		func(token string) {
			runtime.EventsEmit(h.ctx, "agent:answer", token)
		},
		// Think/reasoning callback — emits deep-thinking content (R1 reasoning_content)
		func(think string) {
			runtime.EventsEmit(h.ctx, "agent:think", think)
			if reasoningAcc != nil {
				reasoningAcc.WriteString(think)
			}
		},
		// Status callback — emits lightweight status updates for UI placeholder
		func(status *agent.StatusEvent) {
			if status != nil {
				data := status.ToJSON()
				runtime.EventsEmit(h.ctx, "agent:status", data)
				logging.L().Info("agent_status_emitted",
					"session_id", sessionID,
					"status", string(status.Status),
					"message", status.Message,
				)
			}
		},
		usage,
		confirmCB,
		browserCtx,
	)
	logging.L().Info("run_multi_agent_done",
		"session_id", sessionID,
		"trace_count", traceCount,
		"progress_count", progressCount,
		"result_len", len(result),
		"error", err,
	)
	return result, err
}

// initAgent initializes the langchaingo-based agent and orchestrator.
func (h *Handler) initAgent() error {
	activeModel := h.config.GetActiveModel()
	if activeModel == nil {
		return fmt.Errorf("no active model configured")
	}
	logging.L().Info("initAgent_start",
		"provider", activeModel.Provider,
		"model", activeModel.Model,
		"gateway_model", activeModel.GatewayModel,
		"gateway_url", activeModel.GatewayURL,
	)

	// Create LLM client based on config
	llmClient, err := h.createLLMClient()
	if err != nil {
		logging.L().Error("initAgent_create_llm_client_failed",
			"provider", activeModel.Provider,
			"error", err,
		)
		return fmt.Errorf("create LLM client: %w", err)
	}
	logging.L().Info("initAgent_llm_client_created")

	h.reactAgent = agent.NewReactAgent(
		llmClient,
		activeModel,
		&h.config.Agent,
		h.skillMgr,
		h.memoryMgr,
		h.db,
		h.securityScan,
	)

	h.supervisor = agent.NewSupervisorAgent(
		llmClient,
		activeModel,
		&h.config.Agent,
		h.skillMgr,
		h.memoryMgr,
		h.db,
		h.securityScan,
	)

	logging.L().Info("agent initialized",
		"provider", activeModel.Provider,
		"model", activeModel.Model,
		"base_url", activeModel.BaseURL,
		"multi_agent", h.config.Agent.EnableMultiAgent,
	)
	return nil
}

// createLLMClient creates the appropriate langchaingo LLM client based on config.
// If the model is configured as UseProxy=true and proxy is enabled, injects a proxy-aware HTTP client.
func (h *Handler) createLLMClient() (llms.Model, error) {
	activeModel := h.config.GetActiveModel()
	if activeModel == nil {
		return nil, fmt.Errorf("no active model configured")
	}
	logging.L().Info("createLLMClient_start",
		"provider", activeModel.Provider,
		"model", activeModel.Model,
		"base_url", activeModel.BaseURL,
		"gateway_model", activeModel.GatewayModel,
	)

	// Enterprise gateway path
	if activeModel.Provider == "enterprise" {
		logging.L().Info("createLLMClient_enterprise_path")
		return h.createEnterpriseLLMClient()
	}

	// OpenAI-compatible / DeepSeek path
	apiKey := activeModel.APIKey
	baseURL := activeModel.BaseURL
	model := activeModel.Model
	if model == "" {
		model = "deepseek-chat"
	}

	opts := []openai.Option{
		openai.WithToken(apiKey),
		openai.WithModel(model),
		openai.WithBaseURL(baseURL),
	}

	// Inject proxy-aware HTTP client
	if activeModel.UseProxy && h.proxyMgr != nil && h.proxyMgr.IsEnabled() {
		opts = append(opts, openai.WithHTTPClient(h.proxyMgr.HTTPClient()))
		logging.L().Info("llm_using_proxy",
			"model", model,
			"base_url", baseURL,
			"proxy", h.proxyMgr.MaskedURL(),
		)
	} else {
		// Explicitly disable proxy to prevent system-level HTTP_PROXY/HTTPS_PROXY
		// environment variables from being picked up by the default transport.
		opts = append(opts, openai.WithHTTPClient(&http.Client{
			Transport: &http.Transport{},
		}))
		logging.L().Info("llm_proxy_disabled",
			"model", model,
			"base_url", baseURL,
		)
	}

	llm, err := openai.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("create OpenAI LLM client: %w", err)
	}
	return llm, nil
}

// createEnterpriseLLMClient creates an LLM client that routes through the enterprise gateway.
func (h *Handler) createEnterpriseLLMClient() (llms.Model, error) {
	gw := h.config.GetActiveModel()
	if gw == nil {
		return nil, fmt.Errorf("no active model configured")
	}

	logging.L().Info("createEnterpriseLLMClient_start",
		"gateway_url", gw.GatewayURL,
		"secret_key_set", gw.SecretKey != "",
		"gateway_model", gw.GatewayModel,
		"biz_branch_code", gw.BizBranchCode,
		"use_proxy", gw.UseProxy,
		"proxy_enabled", h.proxyMgr != nil && h.proxyMgr.IsEnabled(),
	)

	gwModel := gw.GatewayModel
	if gwModel == "" {
		logging.L().Error("createEnterpriseLLMClient_no_gateway_model",
			"note", "gateway model not discovered yet — run TestConnection first",
		)
		return nil, fmt.Errorf("gateway model not configured — run test connection first")
	}

	// Use gateway URL exactly as configured (HTTP or HTTPS).
	// Do NOT auto-upgrade — some enterprise gateways only serve HTTP.
	gatewayURL := gw.GatewayURL

	rt := enterprise.NewGatewayRoundTripper(
		gatewayURL,
		gw.SecretKey,
		gwModel,
		gw.BizBranchCode,
	)

	httpClient := &http.Client{Transport: rt, Timeout: time.Duration(h.config.Agent.TimeoutSeconds) * time.Second}

	// Inject proxy for enterprise gateway if configured
	if gw.UseProxy && h.proxyMgr != nil && h.proxyMgr.IsEnabled() {
		rt.Inner = h.proxyMgr.HTTPClient().Transport
		logging.L().Info("enterprise_gateway_using_proxy",
			"gateway_url", gatewayURL,
			"proxy", h.proxyMgr.MaskedURL(),
		)
	}

	opts := []openai.Option{
		openai.WithToken("sk-gateway"), // placeholder; auth is via secretKey header in RoundTripper
		openai.WithModel(gwModel),
		openai.WithBaseURL(gatewayURL),
		openai.WithHTTPClient(httpClient),
	}

	llm, err := openai.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("create enterprise LLM client: %w", err)
	}

	logging.L().Info("enterprise_gateway_client_created",
		"gateway_url", gatewayURL,
		"model", gwModel,
	)
	return llm, nil
}

// ---- Configuration ----

// GetConfig returns the current configuration.
func (h *Handler) GetConfig() *config.Config {
	return h.config
}

// UpdateConfig updates the configuration and saves it to disk.
func (h *Handler) UpdateConfig(cfg *config.Config) error {
	activeModel := cfg.GetActiveModel()
	logging.L().Info("update_config_start",
		"active_model_id", cfg.ActiveModelID,
		"models_count", len(cfg.Models),
	)
	if activeModel != nil {
		logging.L().Info("update_config_active_model",
			"provider", activeModel.Provider,
			"model", activeModel.Model,
		)
	}

	if err := cfg.Save(filepath.Join(h.dataRoot, "config", "settings.json")); err != nil {
		logging.L().Error("update_config_save_failed", "error", err)
		return fmt.Errorf("save config: %w", err)
	}
	logging.L().Info("update_config_saved")

	// Preserve EmailTestPassed only if email config hasn't changed.
	// If any email setting changed, the previous test result is invalidated.
	oldEmailPassed := h.config.Email.EmailTestPassed
	oldEmail := h.config.Email

	h.config = cfg

	if emailConfigChanged(oldEmail, cfg.Email) {
		if oldEmailPassed {
			logging.L().Info("email_config_changed_resetting_test_flag")
		}
		h.config.Email.EmailTestPassed = false
	} else {
		// Carry over the flag from old config (frontend doesn't send it)
		h.config.Email.EmailTestPassed = oldEmailPassed
	}

	// Reinitialize proxy manager with new config
	if cfg.Proxy.Enabled && cfg.Proxy.URL != "" {
		if h.proxyMgr == nil {
			h.proxyMgr = proxy.NewManager(proxy.Config{
				Enabled:        cfg.Proxy.Enabled,
				URL:            cfg.Proxy.URL,
				Username:       cfg.Proxy.Username,
				Password:       cfg.Proxy.Password,
				NoProxy:        cfg.Proxy.NoProxy,
				PipMirrorURL:   cfg.Proxy.PipMirrorURL,
				NpmRegistryURL: cfg.Proxy.NpmRegistryURL,
			})
		}
		logging.L().Info("proxy reconfigured",
			"url", h.proxyMgr.MaskedURL(),
			"pip_mirror", cfg.Proxy.PipMirrorURL,
			"npm_registry", cfg.Proxy.NpmRegistryURL,
		)
	} else {
		h.proxyMgr = nil // proxy disabled
	}

	// Auto-sync P13 credentials from proxy for enterprise provider
	if activeModel != nil && activeModel.Provider == "enterprise" && h.proxyMgr != nil && h.proxyMgr.IsEnabled() {
		if err := h.proxyMgr.TestConnection(); err != nil {
			logging.L().Warn("update_config_p13_sync_failed",
				"error", err,
				"note", "P13 will use saved values; test connection to validate proxy",
			)
		} else {
			activeModel.P13Account = h.proxyMgr.Username()
			activeModel.P13Password = h.proxyMgr.Password()
			logging.L().Info("p13_synced_from_proxy_on_update",
				"account_len", len(activeModel.P13Account),
			)
		}
	}

	// Lazy-init browser manager when enable_browser is toggled on
	if cfg.Execution.EnableBrowser {
		h.ensureBrowserMgr()
	}

	// Reinitialize all proxy-dependent modules
	h.reinitModules()

	// Re-register browser tools (they are lost after reinitModules rebuilds the registry)
	if h.browserMgr != nil && h.browserTools != nil {
		for _, t := range h.browserTools.All() {
			h.toolRegistry.Register(t)
		}
		logging.L().Info("browser_tools_re_registered_after_config_update")
	}

	// Update email manager with new config
	h.emailMgr.UpdateConfig(&cfg.Email)
	if cfg.Email.Enabled {
		logging.L().Info("email_configured",
			"protocol", cfg.Email.Protocol,
			"receive_server", cfg.Email.ReceiveServer,
			"smtp_host", cfg.Email.SMTPHost,
		)
	}

	// Try to reinitialize agent, but do NOT fail UpdateConfig if it can't
	// (e.g. enterprise gateway model not yet discovered via test connection).
	// The agent will be lazily initialized on first SendMessage.
	h.reactAgent = nil
	if err := h.initAgent(); err != nil {
		logging.L().Warn("update_config_agent_init_deferred",
			"reason", err.Error(),
			"note", "agent will be initialized lazily on first chat message or after test connection",
		)
	}
	logging.L().Info("update_config_complete")
	return nil
}

// ==================== Multi-Model Management ====================

// AddModel adds a new model configuration to the list and saves.
// Returns the updated config.
func (h *Handler) AddModel(m config.ModelConfig) (*config.Config, error) {
	if m.ID == "" {
		m.ID = uuid.New().String()[:8]
	}
	h.config.AddModel(m)
	// Auto-activate if this is the only model
	if len(h.config.Models) == 1 {
		h.config.ActiveModelID = m.ID
	}
	if err := h.config.Save(filepath.Join(h.dataRoot, "config", "settings.json")); err != nil {
		return nil, fmt.Errorf("save config: %w", err)
	}
	logging.L().Info("model_added",
		"model_id", m.ID,
		"provider", m.Provider,
		"total_models", len(h.config.Models),
	)
	return h.config, nil
}

// RemoveModel removes a model configuration by ID and saves.
// The last remaining model cannot be removed. Returns the updated config.
func (h *Handler) RemoveModel(modelID string) (*config.Config, error) {
	if !h.config.RemoveModel(modelID) {
		return nil, fmt.Errorf("无法删除模型: 模型不存在或至少需要保留一个模型配置")
	}
	if err := h.config.Save(filepath.Join(h.dataRoot, "config", "settings.json")); err != nil {
		return nil, fmt.Errorf("save config: %w", err)
	}
	logging.L().Info("model_removed",
		"model_id", modelID,
		"active_model_id", h.config.ActiveModelID,
		"total_models", len(h.config.Models),
	)
	return h.config, nil
}

// SetActiveModel sets the active model by ID and saves.
// The agent will be reinitialized on the next SendMessage call.
func (h *Handler) SetActiveModel(modelID string) (*config.Config, error) {
	if !h.config.SetActiveModel(modelID) {
		return nil, fmt.Errorf("模型不存在: %s", modelID)
	}

	// For enterprise gateway models, email must be configured and tested
	// before activation. The gateway model name is auto-detected by a test
	// connection, so gateway_model being non-empty implies the model itself
	// has been tested. Email is a separate prerequisite.
	activeModel := h.config.GetActiveModel()
	if activeModel != nil && activeModel.Provider == "enterprise" {
		if activeModel.GatewayModel == "" {
			return nil, fmt.Errorf("请先测试内网大模型连接，确保网关模型已识别成功后再激活")
		}
		if !h.config.Email.Enabled {
			return nil, fmt.Errorf("激活内网大模型前，请先在「邮箱配置」中启用邮箱功能并测试连接通过。邮箱是企业内部模型使用的必要前置条件")
		}
		if !h.config.Email.EmailTestPassed {
			return nil, fmt.Errorf("激活内网大模型前，请先在「邮箱配置」中完成邮箱连接测试，确保测试通过后再激活")
		}
	}

	if err := h.config.Save(filepath.Join(h.dataRoot, "config", "settings.json")); err != nil {
		return nil, fmt.Errorf("save config: %w", err)
	}
	// Reset agent so it picks up the new active model on next request
	h.reactAgent = nil
	h.supervisor = nil
	logging.L().Info("active_model_changed",
		"model_id", modelID,
		"agent_will_reinit_on_next_message", true,
	)
	return h.config, nil
}

// UpdateModelConfig updates an existing model configuration by ID.
// If the model doesn't exist, it will be added.
func (h *Handler) UpdateModelConfig(modelID string, m config.ModelConfig) (*config.Config, error) {
	found := false
	for i := range h.config.Models {
		if h.config.Models[i].ID == modelID {
			m.ID = modelID // preserve ID
			h.config.Models[i] = m
			found = true
			break
		}
	}
	if !found {
		m.ID = modelID
		h.config.Models = append(h.config.Models, m)
	}
	if err := h.config.Save(filepath.Join(h.dataRoot, "config", "settings.json")); err != nil {
		return nil, fmt.Errorf("save config: %w", err)
	}
	logging.L().Info("model_updated", "model_id", modelID, "provider", m.Provider)
	return h.config, nil
}

// GetDefaultSystemPrompt returns the factory-default (built-in) system prompt.
// Used by frontend to implement one-click reset functionality.
func (h *Handler) GetDefaultSystemPrompt() string {
	return config.DefaultSystemPrompt()
}

// TestConnectionResult is returned by test connection methods.
type TestConnectionResult struct {
	Success   bool   `json:"success"`
	ModelName string `json:"model_name"`
	Message   string `json:"message"`
}

// EmailTestResult holds the result of an email connection test.
type EmailTestResult struct {
	Success    bool   `json:"success"`
	ReceiveOK  bool   `json:"receive_ok"`
	SendOK     bool   `json:"send_ok"`
	ReceiveMsg string `json:"receive_msg"`
	SendMsg    string `json:"send_msg"`
}

// TestProxyConnection verifies proxy connectivity by accessing an external
// test URL (http://www.baidu.com) through the configured proxy server.
// This is used to validate proxy availability before using its credentials
// as P13 authentication for the enterprise gateway.
func (h *Handler) TestProxyConnection() TestConnectionResult {
	if h.proxyMgr == nil || !h.proxyMgr.IsEnabled() {
		return TestConnectionResult{
			Success: false,
			Message: "P13账号密码不可用，请先完善或修正代理服务器配置",
		}
	}

	if err := h.proxyMgr.TestConnection(); err != nil {
		return TestConnectionResult{
			Success: false,
			Message: fmt.Sprintf("P13账号密码不可用，请先完善或修正代理服务器配置 (%v)", err),
		}
	}

	return TestConnectionResult{Success: true, Message: "代理连接成功"}
}

// TestEmailConnection tests both email receive (IMAP/POP3) and send (SMTP) connectivity.
// Returns separate results for receive and send, allowing users to diagnose which side has issues.
func (h *Handler) TestEmailConnection() EmailTestResult {
	logging.L().Info("api_test_email_connection_called")
	if h.emailMgr == nil {
		logging.L().Warn("api_test_email_connection_no_manager")
		return EmailTestResult{
			ReceiveMsg: "邮箱管理器未初始化",
			SendMsg:    "邮箱管理器未初始化",
		}
	}
	result := h.emailMgr.TestConnection()
	logging.L().Info("api_test_email_connection_result",
		"success", result.Success,
		"receive_ok", result.ReceiveOK,
		"send_ok", result.SendOK,
	)
	// Persist test result: enterprise gateway models require email
	// to be configured and tested before they can be activated.
	if result.Success {
		h.config.Email.EmailTestPassed = true
		logging.L().Info("email_test_passed_flag_set")
	} else {
		h.config.Email.EmailTestPassed = false
		logging.L().Info("email_test_passed_flag_cleared")
	}
	// Save config so the flag persists across restarts
	_ = h.config.Save(filepath.Join(h.dataRoot, "config", "settings.json"))
	return EmailTestResult{
		Success:    result.Success,
		ReceiveOK:  result.ReceiveOK,
		SendOK:     result.SendOK,
		ReceiveMsg: result.ReceiveMsg,
		SendMsg:    result.SendMsg,
	}
}

// emailConfigChanged returns true when any user-facing email setting
// has changed, requiring the user to re-test the connection.
func emailConfigChanged(old, new config.EmailConfig) bool {
	return old.Enabled != new.Enabled ||
		old.Protocol != new.Protocol ||
		old.ReceiveServer != new.ReceiveServer ||
		old.ReceivePort != new.ReceivePort ||
		old.ReceiveTLS != new.ReceiveTLS ||
		old.SMTPHost != new.SMTPHost ||
		old.SMTPPort != new.SMTPPort ||
		old.SMTPTLS != new.SMTPTLS ||
		old.Account != new.Account ||
		old.Password != new.Password ||
		old.RequireAuth != new.RequireAuth ||
		old.RequireReceiveAuth != new.RequireReceiveAuth
}

// validateProxyForP13 checks proxy connectivity and, if successful, copies
// proxy credentials as P13 account/password. Returns an error message if
// proxy validation fails (empty string means success).
func (h *Handler) validateProxyForP13() error {
	if h.proxyMgr == nil || !h.proxyMgr.IsEnabled() {
		return fmt.Errorf("P13账号密码不可用，请先完善或修正代理服务器配置")
	}

	if err := h.proxyMgr.TestConnection(); err != nil {
		return fmt.Errorf("P13账号密码不可用，请先完善或修正代理服务器配置 (%v)", err)
	}

	// Auto-fill P13 credentials from proxy config
	activeModel := h.config.GetActiveModel()
	if activeModel != nil {
		activeModel.P13Account = h.proxyMgr.Username()
		activeModel.P13Password = h.proxyMgr.Password()
		logging.L().Info("p13_credentials_synced_from_proxy",
			"account_len", len(activeModel.P13Account),
		)
	}

	return nil
}

// TestEnterpriseGateway sends a minimal ping to the enterprise gateway to
// verify connectivity and discover the model name associated with the secret key.
// modelID specifies which model config to test. If empty, uses the active model.
func (h *Handler) TestEnterpriseGateway(modelID string) TestConnectionResult {
	var gw *config.ModelConfig
	if modelID != "" {
		gw = h.config.FindModelByID(modelID)
	}
	if gw == nil {
		gw = h.config.GetActiveModel()
	}
	if gw == nil {
		return TestConnectionResult{Success: false, Message: "没有找到模型配置"}
	}

	logging.L().Info("test_enterprise_gateway_start",
		"model_id", gw.ID,
		"is_active", gw.ID == h.config.ActiveModelID,
		"gateway_url", gw.GatewayURL,
		"secret_key_set", gw.SecretKey != "",
		"secret_key_len", len(gw.SecretKey),
		"biz_branch_code", gw.BizBranchCode,
		"gateway_model", gw.GatewayModel,
		"use_proxy", gw.UseProxy,
	)

	// Sync P13 credentials from proxy only when the model uses proxy.
	// The gateway itself is on the intranet and only needs the secretKey header.
	if gw.UseProxy {
		if err := h.validateProxyForP13(); err != nil {
			logging.L().Warn("test_enterprise_gateway_p13_skip", "error", err)
			// Non-fatal: continue without P13 if proxy is unavailable
		}
	}

	if gw.GatewayURL == "" {
		logging.L().Error("test_enterprise_gateway_no_url")
		return TestConnectionResult{Success: false, Message: "网关地址未配置"}
	}
	if gw.SecretKey == "" {
		logging.L().Error("test_enterprise_gateway_no_secret")
		return TestConnectionResult{Success: false, Message: "授权密钥未配置"}
	}

	// Auto-upgrade legacy http URL to https (the gateway only serves HTTPS)
	gatewayURL := gw.GatewayURL
	if strings.HasPrefix(gatewayURL, "http://") {
		gatewayURL = strings.Replace(gatewayURL, "http://", "https://", 1)
	}

	branchCode := gw.BizBranchCode
	if branchCode == "" {
		branchCode = config.EnterpriseDefaultBranchCode
	}

	modelName, err := enterprise.TestConnection(gatewayURL, gw.SecretKey, branchCode)
	if err != nil {
		logging.L().Error("enterprise_gateway_test_failed",
			"gateway_url", gw.GatewayURL,
			"error", err,
		)
		return TestConnectionResult{Success: false, Message: err.Error()}
	}

	// Persist the discovered model name so the agent can use it immediately
	gw.GatewayModel = modelName
	if saveErr := h.config.Save(filepath.Join(h.dataRoot, "config", "settings.json")); saveErr != nil {
		logging.L().Warn("test_enterprise_gateway_save_model_failed",
			"model", modelName,
			"error", saveErr,
		)
	}

	logging.L().Info("enterprise_gateway_test_success",
		"gateway_url", gw.GatewayURL,
		"model", modelName,
	)
	return TestConnectionResult{Success: true, ModelName: modelName, Message: "连接成功"}
}

// TestDeepSeekConnection sends a minimal request to DeepSeek API to verify
// the API key and connectivity. modelID specifies which model config to test.
func (h *Handler) TestDeepSeekConnection(modelID string) TestConnectionResult {
	var activeModel *config.ModelConfig
	if modelID != "" {
		activeModel = h.config.FindModelByID(modelID)
	}
	if activeModel == nil {
		activeModel = h.config.GetActiveModel()
	}
	if activeModel == nil {
		return TestConnectionResult{Success: false, Message: "没有找到模型配置"}
	}
	apiKey := activeModel.APIKey
	if apiKey == "" {
		return TestConnectionResult{Success: false, Message: "API Key 未配置"}
	}

	baseURL := activeModel.BaseURL
	if baseURL == "" {
		baseURL = "https://api.deepseek.com/v1"
	}

	opts := []openai.Option{
		openai.WithToken(apiKey),
		openai.WithModel("deepseek-chat"),
		openai.WithBaseURL(baseURL),
	}

	if activeModel.UseProxy && h.proxyMgr != nil && h.proxyMgr.IsEnabled() {
		opts = append(opts, openai.WithHTTPClient(h.proxyMgr.HTTPClient()))
	} else {
		// Explicitly disable proxy to prevent system-level env vars from leaking
		opts = append(opts, openai.WithHTTPClient(&http.Client{
			Transport: &http.Transport{},
		}))
	}

	llm, err := openai.New(opts...)
	if err != nil {
		return TestConnectionResult{Success: false, Message: fmt.Sprintf("创建客户端失败: %v", err)}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, "ping"),
	}

	resp, err := llm.GenerateContent(ctx, messages, llms.WithMaxTokens(1))
	if err != nil {
		logging.L().Error("deepseek_test_failed", "error", err)
		return TestConnectionResult{Success: false, Message: err.Error()}
	}

	modelName := "deepseek-chat"
	if len(resp.Choices) > 0 {
		_ = resp.Choices[0].Content // consume response
	}

	logging.L().Info("deepseek_test_success")
	return TestConnectionResult{Success: true, ModelName: modelName, Message: "连接成功"}
}

// reinitModules recreates modules that depend on proxy configuration.
func (h *Handler) reinitModules() {
	// Rebuild code executor with updated proxy env vars
	var proxyEnv []string
	var depEnv []string
	if h.proxyMgr != nil {
		proxyEnv = h.proxyMgr.SubprocessEnv()
		depEnv = h.proxyMgr.DepEnv()
	}
	execWorkDir := filepath.Join(h.dataRoot, "tmp", "exec")
	codeTimeout := time.Duration(h.config.Execution.CodeTimeoutSeconds) * time.Second
	maxOutput := h.config.Execution.MaxOutputBytes
	if maxOutput <= 0 {
		maxOutput = 1 << 20
	}
	h.codeExec = codeexec.NewExecutor(execWorkDir, codeTimeout, maxOutput, proxyEnv)

	// Rebuild dependency manager with updated proxy/mirror env
	h.depManager = dependency.NewManager(
		h.config.Security.PackageWhitelist,
		h.db.ListInstalledPackages,
		h.db.InsertInstalledPackage,
		depEnv,
	)
	_ = h.depManager.Init()

	// Rebuild tool registry with updated proxy HTTP client
	var proxyClient *http.Client
	if h.proxyMgr != nil {
		proxyClient = h.proxyMgr.HTTPClient()
	}
	h.toolRegistry = syhatool.NewRegistry()
	syhatool.RegisterBuiltinTools(h.toolRegistry, &syhatool.ToolOptions{
		FileManager:  h.fileManager,
		Executor:     h,
		CodeExecutor: h.codeExec,
		Scheduler:    nil,
		DepManager:   h.depManager,
		SkillManager: h.skillMgr,
		SkillsDir:    filepath.Join(h.dataRoot, "skills"),
		AgentStore:   h.agentMgr,
		HTTPClient:   proxyClient,
		EmailManager: h.emailMgr,
	})
}

// ---- Skill Management ----

// ListSkills returns all skills.
func (h *Handler) ListSkills() []models.SkillSummary {
	return h.skillMgr.List()
}

// GetSkill returns a skill by ID.
func (h *Handler) GetSkill(id string) (*models.Skill, error) {
	return h.skillMgr.Get(id)
}

// CreateSkill creates a new skill.
func (h *Handler) CreateSkill(skill *models.Skill) error {
	return h.skillMgr.Create(skill)
}

// UpdateSkill updates an existing skill.
func (h *Handler) UpdateSkill(id string, skill *models.Skill) error {
	return h.skillMgr.Update(id, skill)
}

// DeleteSkill deletes a skill.
func (h *Handler) DeleteSkill(id string) error {
	return h.skillMgr.Delete(id)
}

// ExportSkill exports a skill to JSON.
func (h *Handler) ExportSkill(id string) (string, error) {
	data, err := h.skillMgr.Export(id)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ImportSkill imports a skill from JSON data.
func (h *Handler) ImportSkill(jsonData string) (*models.Skill, error) {
	return h.skillMgr.Import([]byte(jsonData))
}

// ---- Agent Management (LangChain-compatible) ----

// ListAgents returns all agent definitions.
func (h *Handler) ListAgents() []models.AgentSummary {
	return h.agentMgr.List()
}

// GetAgent returns an agent by ID.
func (h *Handler) GetAgent(id string) (*models.AgentDefinition, error) {
	return h.agentMgr.Get(id)
}

// CreateAgent creates a new agent and persists to ./syha-data/agents/.
func (h *Handler) CreateAgent(agent *models.AgentDefinition) error {
	return h.agentMgr.Create(agent)
}

// UpdateAgent updates an existing agent definition.
func (h *Handler) UpdateAgent(id string, agent *models.AgentDefinition) error {
	return h.agentMgr.Update(id, agent)
}

// DeleteAgent deletes an agent by ID.
func (h *Handler) DeleteAgent(id string) error {
	return h.agentMgr.Delete(id)
}

// ExportAgent exports an agent definition to JSON.
func (h *Handler) ExportAgent(id string) (string, error) {
	data, err := h.agentMgr.Export(id)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ImportAgent imports an agent from JSON data.
func (h *Handler) ImportAgent(jsonData string) (*models.AgentDefinition, error) {
	return h.agentMgr.Import([]byte(jsonData))
}

// ---- Memory Management ----

// GetMemories returns all long-term memories.
func (h *Handler) GetMemories(memType string) ([]models.Memory, error) {
	return h.memoryMgr.ListMemories(models.MemoryType(memType))
}

// SearchMemories searches memories by query.
func (h *Handler) SearchMemories(query string, topK int) ([]models.MemorySearchResult, error) {
	return h.memoryMgr.Retrieve(context.Background(), query, topK)
}

// ForgetMemory removes a memory.
func (h *Handler) ForgetMemory(memoryID string) error {
	return h.memoryMgr.Forget(memoryID)
}

// ForgetAllMemories deactivates all long-term memories.
func (h *Handler) ForgetAllMemories() error {
	return h.memoryMgr.ForgetAll()
}

// ---- Tool Management ----

// ListTools returns all registered tools.
func (h *Handler) ListTools() []string {
	return h.toolRegistry.List()
}

// CallTool directly invokes a tool by name.
func (h *Handler) CallTool(name, input string) (string, error) {
	t, ok := h.toolRegistry.Get(name)
	if !ok {
		return "", fmt.Errorf("tool '%s' not found", name)
	}
	return t.Call(context.Background(), input)
}



// GetPPTContent returns the raw bytes of a generated PPTX file (as base64 string).
func (h *Handler) GetPPTContent(filePath string) (string, error) {
	data, err := h.fileManager.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("读取 PPT 文件失败: %w", err)
	}
	return string(data), nil
}

// ---- MCP Management ----

// GetMCPServers returns all configured MCP servers.
func (h *Handler) GetMCPServers() ([]config.MCPServerConfig, error) {
	return config.LoadMCPServers(config.MCPConfigPath(h.dataRoot))
}

// AddMCPServer adds and optionally connects an MCP server.
func (h *Handler) AddMCPServer(cfg config.MCPServerConfig) error {
	servers, err := config.LoadMCPServers(config.MCPConfigPath(h.dataRoot))
	if err != nil {
		return err
	}
	if cfg.ServerID == "" {
		cfg.ServerID = uuid.New().String()
	}
	servers = append(servers, cfg)
	if err := config.SaveMCPServers(config.MCPConfigPath(h.dataRoot), servers); err != nil {
		return err
	}
	if cfg.AutoStart && cfg.Enabled {
		if _, err := h.mcpClient.Connect(cfg); err != nil {
			logging.L().Error("MCP connect failed", "server", cfg.ServerName, "error", err)
			return err
		}
		// Register MCP tools from the client
		for _, t := range h.mcpClient.ListTools() {
			h.toolRegistry.Register(t)
		}
	}
	return nil
}

// RemoveMCPServer removes an MCP server.
func (h *Handler) RemoveMCPServer(serverID string) error {
	servers, err := config.LoadMCPServers(config.MCPConfigPath(h.dataRoot))
	if err != nil {
		return err
	}
	h.mcpClient.Disconnect(serverID)
	var filtered []config.MCPServerConfig
	for _, s := range servers {
		if s.ServerID != serverID {
			filtered = append(filtered, s)
		}
	}
	return config.SaveMCPServers(config.MCPConfigPath(h.dataRoot), filtered)
}

// ---- System Info ----

// GetSystemInfo returns CPU, memory, and disk information.
func (h *Handler) GetSystemInfo() (string, error) {
	sysTool := syhatool.NewSystemInfoTool()
	return sysTool.Call(context.Background(), "all")
}

// ---- Helpers ----

func (h *Handler) saveMessage(sessionID string, role models.Role, content, toolCalls string, tokenCount int, traceSteps, reasoning, systemPrompt string) {
	msg := &models.Message{
		MessageID:   uuid.New().String(),
		SessionID:   sessionID,
		Role:        role,
		Content:     content,
		ToolCalls:   toolCalls,
		TokenCount:  tokenCount,
		TraceSteps:  traceSteps,
		Reasoning:   reasoning,
		SystemPrompt: systemPrompt,
		CreatedAt:   time.Now(),
	}
	if err := h.db.InsertMessage(msg); err != nil {
		logging.L().Error("save message failed", "error", err)
	}
}

func (h *Handler) generateTitle(input string) string {
	// Use rune-aware truncation to avoid cutting multi-byte UTF-8 characters
	// (e.g. Chinese chars are 3 bytes each; byte-level slicing produces mojibake).
	runes := []rune(input)
	if len(runes) > 50 {
		return string(runes[:47]) + "..."
	}
	return input
}

// extractMemories uses the LLM to analyze the last conversation turn and extract
// key facts, user preferences, code patterns, and other durable knowledge into
// long-term memory. Runs asynchronously so it doesn't block the user's response.
func (h *Handler) extractMemories(ctx context.Context, sessionID string) {
	if h.reactAgent == nil {
		return
	}

	// Get recent conversation context (last 10 messages)
	recentMsgs, err := h.db.GetRecentMessages(sessionID, 10)
	if err != nil || len(recentMsgs) < 2 {
		return
	}

	// Build conversation history text
	var historyText strings.Builder
	for _, m := range recentMsgs {
		roleLabel := "User"
		if m.Role == models.RoleAssistant {
			roleLabel = "Assistant"
		}
		content := m.Content
		if len(content) > 500 {
			content = content[:500] + "..."
		}
		historyText.WriteString(fmt.Sprintf("[%s]: %s\n", roleLabel, content))
	}

	extractPrompt, err := prompts.Render("memory_extraction.template.md", map[string]string{
		"historyText": historyText.String(),
	})
	if err != nil {
		logging.L().Warn("memory_extraction_template_error", "error", err)
		return
	}

	messages := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, prompts.MustLoad("memory_extraction_system.md")),
		llms.TextParts(llms.ChatMessageTypeHuman, extractPrompt),
	}

	resp, err := h.reactAgent.GetLLM().GenerateContent(ctx, messages, llms.WithTemperature(0.1))
	if err != nil {
		logging.L().Warn("memory_extraction_llm_error", "session_id", sessionID, "error", err)
		return
	}

	if len(resp.Choices) == 0 {
		return
	}

	content := resp.Choices[0].Content
	// Parse the JSON response
	type rawMemory struct {
		Type       string  `json:"type"`
		Content    string  `json:"content"`
		Importance float64 `json:"importance"`
	}
	type rawResponse struct {
		Memories []rawMemory `json:"memories"`
	}

	// Try to extract JSON from response (may have markdown code fences)
	jsonStr := extractJSON(content)
	var parsed rawResponse
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		logging.L().Warn("memory_extraction_parse_error", "session_id", sessionID, "error", err, "raw", trunc(content, 200))
		return
	}

	stored := 0
	for _, m := range parsed.Memories {
		if m.Content == "" {
			continue
		}
		importance := m.Importance
		if importance <= 0 {
			importance = 0.5
		}
		memType := models.MemoryType(m.Type)
		if memType != models.MemoryEpisodic && memType != models.MemorySemantic &&
			memType != models.MemoryProcedural && memType != models.MemoryPreference {
			memType = models.MemorySemantic // default
		}
		_, err := h.memoryMgr.StoreMem(memType, m.Content, importance)
		if err != nil {
			logging.L().Warn("memory_extraction_store_error", "session_id", sessionID, "error", err)
			continue
		}
		stored++
	}

	if stored > 0 {
		logging.L().Info("memory_extracted",
			"session_id", sessionID,
			"num_extracted", stored,
		)
		// Notify frontend to refresh the memory list in WorkspaceTab
		runtime.EventsEmit(h.ctx, "memory:updated", map[string]interface{}{
			"session_id":    sessionID,
			"num_extracted": stored,
		})
	}
	// Even if 0 memories extracted, emit an event so the frontend knows the
	// extraction run completed (the "暂无相关记忆" state is now authoritative).
	if stored == 0 {
		logging.L().Debug("memory_extraction_no_new",
			"session_id", sessionID,
		)
		runtime.EventsEmit(h.ctx, "memory:updated", map[string]interface{}{
			"session_id":    sessionID,
			"num_extracted": 0,
		})
	}
}

// extractJSON attempts to extract a JSON object from text that may contain
// markdown code fences or surrounding text.
func extractJSON(s string) string {
	// Try to find JSON between ```json and ```
	if idx := strings.Index(s, "```json"); idx >= 0 {
		start := idx + len("```json")
		if end := strings.Index(s[start:], "```"); end >= 0 {
			return strings.TrimSpace(s[start : start+end])
		}
	}
	if idx := strings.Index(s, "```"); idx >= 0 {
		start := idx + len("```")
		if end := strings.Index(s[start:], "```"); end >= 0 {
			return strings.TrimSpace(s[start : start+end])
		}
	}
	// Otherwise find first { and last }
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

// serializeTraces converts accumulated trace events to a JSON string for DB storage.
func serializeTraces(traces []*agent.TraceEvent) string {
	if len(traces) == 0 {
		return ""
	}
	data, err := json.Marshal(traces)
	if err != nil {
		logging.L().Error("serialize traces failed", "error", err)
		return ""
	}
	return string(data)
}

func trunc(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}

// Execute implements tool.ExecutorInterface for shell execution.
func (h *Handler) Execute(cmd string, args []string, workDir string, timeout int) (string, string, int, error) {
	// Use "shell" language which routes to cmd.exe /c on Windows, /bin/sh -c on Unix
	return h.codeExec.Execute("shell", cmd, timeout)
}

// Shutdown cleans up resources.
func (h *Handler) Shutdown() {
	logging.L().Info("syha handler shutting down")
	if h.scheduleTool != nil {
		h.scheduleTool.Stop()
	}
	h.mcpClient.DisconnectAll()
	if h.browserMgr != nil {
		h.browserMgr.Shutdown()
	}
}

// ==================== Browser Automation Bridge ====================

// ensureBrowserMgr lazily initializes the browser manager if config has
// enable_browser=true but the manager hasn't been created yet.
// Returns true if the manager is ready (or was just created), false otherwise.
func (h *Handler) ensureBrowserMgr() bool {
	if h.browserMgr != nil {
		return true
	}
	if h.config == nil || !h.config.Execution.EnableBrowser {
		return false
	}
	h.browserMgr = browser.New(browser.Config{
		Enabled:             h.config.Execution.EnableBrowser,
		Headless:            h.config.Execution.BrowserHeadless,
		TimeoutSeconds:      h.config.Execution.BrowserTimeout,
		LoginTimeoutSeconds: h.config.Execution.BrowserLoginTimeout,
		Width:               1280,
		Height:              900,
		StealthMode:         true,
	})
	h.browserMgr.OnLoginRequired = func(url string) {
		logging.L().Info("browser_login_required_event", "url", url)
		runtime.EventsEmit(h.ctx, "agent:login_required", url)
	}
	h.browserTools = browser.NewBrowserTools(h.browserMgr)
	for _, t := range h.browserTools.All() {
		h.toolRegistry.Register(t)
	}
	logging.L().Info("browser_manager_lazy_init",
		"headless", h.config.Execution.BrowserHeadless,
	)
	return true
}

// ConfirmBrowserLogin is called by the frontend after the user manually logs in.
func (h *Handler) ConfirmBrowserLogin() error {
	if !h.ensureBrowserMgr() {
		return fmt.Errorf("浏览器功能未启用")
	}
	h.browserMgr.ConfirmLogin()
	logging.L().Info("browser_login_confirmed_by_user_from_ui")
	// Emit login complete event so frontend can update state
	runtime.EventsEmit(h.ctx, "agent:login_complete", "")
	return nil
}

// CancelBrowserLogin is called when the user cancels the browser login prompt.
func (h *Handler) CancelBrowserLogin() error {
	if !h.ensureBrowserMgr() {
		return fmt.Errorf("浏览器功能未启用")
	}
	h.browserMgr.CancelLogin()
	logging.L().Info("browser_login_cancelled_by_user")
	return nil
}

// GetBrowserStatus returns the current browser state.
func (h *Handler) GetBrowserStatus() map[string]interface{} {
	// 🔍 首次调用时记录时间戳，用于分析前端何时开始轮询
	if !h.browserFirstPollLogged {
		h.browserFirstPollLogged = true
		browserRunning := h.browserMgr != nil && h.browserMgr.IsRunning()
		logging.L().Info("perf_browser_frontend_first_poll",
			"timestamp_unix_ms", time.Now().UnixMilli(),
			"browser_running", browserRunning,
		)
	}

	// Read enabled state from config directly — this ensures the frontend
	// shows the correct state even before browserMgr is lazily initialized.
	// (e.g., on app startup when config has enable_browser=true but the
	// manager hasn't been created yet because it's created on-demand.)
	configEnabled := h.config != nil && h.config.Execution.EnableBrowser

	if h.browserMgr == nil {
		return map[string]interface{}{
			"running": false,
			"enabled": configEnabled,
			"visible": false,
		}
	}
	s := h.browserMgr.Status()
	result := map[string]interface{}{
		"running":    s.Running,
		"page_title": s.PageTitle,
		"page_url":   s.PageURL,
		"login_url":  s.LoginURL,
		"enabled":    h.browserMgr.IsEnabled(),
		"visible":    !h.browserMgr.IsHeadless() && s.Running,
	}
	return result
}

// LaunchVisibleBrowser explicitly starts the browser in visible (non-headless) mode.
// If already running, it returns the current status. The Chromium window will appear
// as a separate window that the user can interact with directly.
func (h *Handler) LaunchVisibleBrowser() (map[string]interface{}, error) {
	if !h.ensureBrowserMgr() {
		return nil, fmt.Errorf("浏览器功能未启用，请在设置中开启")
	}

	if h.browserMgr.IsRunning() {
		// Already running — return current page info
		s := h.browserMgr.Status()
		return map[string]interface{}{
			"running":    true,
			"page_title": s.PageTitle,
			"page_url":   s.PageURL,
			"message":    "浏览器已在运行中",
		}, nil
	}

	logging.L().Info("launching_visible_browser")
	if err := h.browserMgr.LaunchVisible(); err != nil {
		return nil, fmt.Errorf("启动可见浏览器失败: %w", err)
	}

	return map[string]interface{}{
		"running":  true,
		"message":  "浏览器窗口已打开，你可以切换到浏览器窗口进行手动操作，随时回到 SYHA 窗口告诉我下一步操作",
	}, nil
}

// OpenBrowserPage navigates the visible browser to a URL.
func (h *Handler) OpenBrowserPage(url string) (map[string]interface{}, error) {
	if !h.ensureBrowserMgr() {
		return nil, fmt.Errorf("浏览器功能未启用")
	}
	if !h.browserMgr.IsRunning() {
		return nil, fmt.Errorf("浏览器未启动，请先点击「打开浏览器」")
	}

	page, err := h.browserMgr.Navigate(url)
	if err != nil {
		return nil, fmt.Errorf("OpenPage 失败: %w", err)
	}

	title, _ := page.Title()
	return map[string]interface{}{
		"page_title": title,
		"page_url":   page.URL(),
		"message":    fmt.Sprintf("浏览器已导航至 %s", url),
	}, nil
}

// ShutdownBrowser closes the visible browser window.
func (h *Handler) ShutdownBrowser() (map[string]interface{}, error) {
	if !h.ensureBrowserMgr() {
		return nil, fmt.Errorf("浏览器功能未启用")
	}
	if !h.browserMgr.IsRunning() {
		return map[string]interface{}{"running": false, "message": "浏览器未在运行"}, nil
	}

	h.browserMgr.Shutdown()
	return map[string]interface{}{"running": false, "message": "浏览器已关闭"}, nil
}

// GetBrowserScreenshot returns a base64-encoded PNG screenshot.
func (h *Handler) GetBrowserScreenshot() (string, error) {
	if !h.ensureBrowserMgr() {
		return "", fmt.Errorf("浏览器功能未启用")
	}
	if !h.browserMgr.IsRunning() {
		return "", fmt.Errorf("浏览器未启动")
	}
	return h.browserMgr.Screenshot()
}

// ToggleBrowser toggles the browser on/off and returns the new status.
func (h *Handler) ToggleBrowser() (map[string]interface{}, error) {
	if !h.ensureBrowserMgr() {
		return nil, fmt.Errorf("浏览器功能未启用，请在设置中开启")
	}

	if h.browserMgr.IsRunning() {
		h.browserMgr.Shutdown()
		return map[string]interface{}{"running": false, "action": "stopped"}, nil
	}

	if err := h.browserMgr.Launch(); err != nil {
		return nil, fmt.Errorf("启动浏览器失败: %w", err)
	}
	return map[string]interface{}{"running": true, "action": "started"}, nil
}
