package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tmc/langchaingo/llms/openai"

	"github.com/syha/syha-app/internal/codeexec"
	"github.com/syha/syha-app/internal/config"
	"github.com/syha/syha-app/internal/db"
	"github.com/syha/syha-app/internal/filesys"
	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/memory"
	"github.com/syha/syha-app/internal/skill"
	"github.com/syha/syha-app/internal/tool"
)

// TestMultiAgentPPTX runs the full integration test for the PPTX task.
// Usage: go test -v -run TestMultiAgentPPTX -timeout 600s ./internal/agent/
func TestMultiAgentPPTX(t *testing.T) {
	// Load config from user's home directory
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("cannot get home dir: %v", err)
	}
	cfgPath := filepath.Join(home, ".syha", "config", "settings.json")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Skipf("no config found at %s, skipping (requires API key)", cfgPath)
	}

	activeModel := cfg.GetActiveModel()
	if activeModel == nil || activeModel.APIKey == "" {
		t.Skipf("no API key in config, skipping integration test")
	}

	// Setup logging
	logDir := filepath.Join(os.TempDir(), "syha-test-logs")
	os.MkdirAll(logDir, 0755)
	logging.InitLogger(logDir)

	// Force multi-agent mode for this test
	cfg.Agent.EnableMultiAgent = true
	cfg.Agent.MaxIterations = 15
	cfg.Agent.TimeoutSeconds = 600

	// Create LLM client
	llm, err := openai.New(
		openai.WithToken(activeModel.APIKey),
		openai.WithModel(activeModel.Model),
		openai.WithBaseURL(activeModel.BaseURL),
	)
	if err != nil {
		t.Fatalf("create LLM client: %v", err)
	}

	// Setup temp DB
	tmpDir := filepath.Join(os.TempDir(), "syha-test-db")
	os.MkdirAll(tmpDir, 0755)
	database, err := db.New(tmpDir)
	if err != nil {
		t.Fatalf("create db: %v", err)
	}
	defer database.Close()

	// Setup memory manager
	memMgr := memory.NewManager(database)

	// Setup skill manager
	skillsDir := filepath.Join(home, ".syha", "skills")
	skillMgr := skill.NewManager(skillsDir)

	// Setup tool registry with real executors
	fileMgr := filesys.NewFileManager(filepath.Join(os.TempDir(), "syha-test-tmp"))
	execWorkDir := filepath.Join(os.TempDir(), "syha-test-exec")
	os.MkdirAll(execWorkDir, 0755)
	codeExec := codeexec.NewExecutor(execWorkDir, 30*time.Second, 1<<20, nil)

	registry := tool.NewRegistry()
	tool.RegisterBuiltinTools(registry, &tool.ToolOptions{
		FileManager:  fileMgr,
		Executor:     &testShellExecutor{},
		CodeExecutor: codeExec,
		DepManager:   nil, // skip dependency manager for test
	})
	toolList := registry.ToLangchainTools()

	// Create supervisor agent (langgraph-based)
	supervisor := NewSupervisorAgent(
		llm,
		activeModel,
		&cfg.Agent,
		skillMgr,
		memMgr,
		database,
		nil, // no security scan for test
	)

	// The test input
	testInput := `你分析一下d:\1.pptx文件，提炼出1000字小结，然后生成一个单页的ppt`

	t.Logf("===== MULTI-AGENT INTEGRATION TEST =====")
	t.Logf("Model: %s @ %s", activeModel.Model, activeModel.BaseURL)
	t.Logf("Test input: %s", testInput)
	t.Logf("Multi-agent: %v", cfg.Agent.EnableMultiAgent)
	t.Logf("")

	// Collect all traces
	var traces []*TraceEvent
	onTrace := func(trace *TraceEvent) {
		if trace != nil {
			traces = append(traces, trace)
			t.Logf("[TRACE] %s | %s", trace.Phase, truncate(trace.Content, 120))
		}
	}

	// Verify the test file exists
	if _, err := os.Stat(`d:\1.pptx`); err != nil {
		t.Logf("WARNING: test file d:\\1.pptx not found: %v", err)
		t.Logf("Test will still run - LLM may try to create it or report it missing")
	}

	// Run orchestrator
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	sessionID := "test-session-" + time.Now().Format("150405")
	t.Logf("Session: %s", sessionID)
	t.Logf("Running orchestrator...")

	t0 := time.Now()
	result, err := supervisor.Run(ctx, sessionID, testInput, toolList, onTrace, nil, nil, nil, nil, nil, "")
	elapsed := time.Since(t0)

	if err != nil {
		t.Logf("ERROR: orchestrator failed: %v", err)
	}

	t.Logf("")
	t.Logf("===== TEST RESULTS =====")
	t.Logf("Total time: %v", elapsed.Round(time.Second))
	t.Logf("Answer length: %d chars", len(result))
	t.Logf("Answer preview: %s", truncate(result, 500))
	t.Logf("Total traces: %d", len(traces))

	// ---- Analysis ----
	phases := make(map[TracePhase]int)
	var isMultiAgent bool
	var planCount int
	var workerIDs = make(map[string]bool)
	var toolCalls int
	var iterations int
	var hasReflection bool
	var hasFinalAnswer bool
	var errors []string

	for _, tr := range traces {
		phases[tr.Phase]++
		if tr.IsMultiAgent {
			isMultiAgent = true
		}
		if tr.Plan != nil {
			planCount = len(tr.Plan)
		}
		if tr.WorkerID != "" {
			workerIDs[tr.WorkerID] = true
		}
		if tr.Phase == TracePhaseToolCall || tr.Phase == TracePhaseWorkerToolCall {
			toolCalls++
		}
		if tr.Phase == TracePhaseIteration || tr.Phase == TracePhaseWorkerStart {
			iterations++
		}
		if tr.Phase == TracePhaseReflection {
			hasReflection = true
		}
		if tr.Phase == TracePhaseFinalAnswer {
			hasFinalAnswer = true
		}
		if tr.Phase == TracePhaseError || tr.ToolError != "" {
			errors = append(errors, tr.ToolError)
		}
	}

	t.Logf("")
	t.Logf("===== VERIFICATION =====")
	t.Logf("1. Multi-agent created:      %v (workers: %d)", isMultiAgent, len(workerIDs))
	t.Logf("2. Plan (plan_created):      %v (subtasks: %d)", phases[TracePhasePlanCreated] > 0, planCount)
	t.Logf("3. Execute (tool calls):     %v (tool_calls: %d)", toolCalls > 0, toolCalls)
	t.Logf("4. Reflect (reflection):     %v", hasReflection)
	t.Logf("5. Task delegation:          %v (workers: %d)", len(workerIDs) > 1, len(workerIDs))
	t.Logf("6. Final answer:             %v (len: %d)", hasFinalAnswer, len(result))
	t.Logf("7. Errors:                   %d", len(errors))

	// Print all phases seen
	phaseNames := make([]string, 0, len(phases))
	for p, c := range phases {
		phaseNames = append(phaseNames, fmt.Sprintf("%s:%d", p, c))
	}
	t.Logf("All phases: %s", strings.Join(phaseNames, " "))

	for _, e := range errors {
		t.Logf("  Error: %s", truncate(e, 100))
	}

	// Assertions (non-fatal - report but don't fail)
	if !isMultiAgent {
		t.Errorf("❌ FAIL: Multi-agent mode was not activated")
	} else {
		t.Logf("✅ PASS: Multi-agent mode activated")
	}

	if phases[TracePhasePlanCreated] == 0 {
		t.Errorf("❌ FAIL: No plan was created (no plan_created phase)")
	} else {
		t.Logf("✅ PASS: Plan created with %d subtasks", planCount)
	}

	if toolCalls == 0 {
		t.Errorf("❌ FAIL: No tool calls were made")
	} else {
		t.Logf("✅ PASS: %d tool calls executed", toolCalls)
	}

	if !hasReflection {
		t.Logf("⚠️  WARN: No explicit reflection phase detected")
	} else {
		t.Logf("✅ PASS: Reflection phase detected")
	}

	if len(workerIDs) < 2 {
		t.Logf("⚠️  WARN: Fewer than 2 workers (%d) — task may not have been delegated to multiple agents", len(workerIDs))
	} else {
		t.Logf("✅ PASS: %d workers participated", len(workerIDs))
	}

	if !hasFinalAnswer || len(result) < 100 {
		t.Errorf("❌ FAIL: No meaningful final answer (len: %d)", len(result))
	} else {
		t.Logf("✅ PASS: Final answer received (%d chars)", len(result))
	}

	// Check if the PPTX file was actually generated (user's ultimate goal)
	pptOutput := `d:\1_summary.pptx`
	if _, err := os.Stat(pptOutput); err == nil {
		t.Logf("✅ PPTX output file found: %s", pptOutput)
	} else {
		t.Logf("⚠️  PPTX output not found at %s (may have been saved elsewhere)", pptOutput)
	}

	// Print full traces for debugging
	t.Logf("")
	t.Logf("===== COMPLETE TRACE =====")
	for i, tr := range traces {
		t.Logf("[%03d] %s | iter=%d worker=%s role=%s | %s",
			i, tr.Phase, tr.Iteration, tr.WorkerID, tr.WorkerRole,
			truncate(tr.Content, 100))
		if tr.ToolName != "" {
			t.Logf("       tool=%s input=%s", tr.ToolName, truncate(tr.ToolInput, 80))
		}
	}

	// Print the full answer
	t.Logf("")
	t.Logf("===== FINAL ANSWER =====")
	t.Logf("%s", result)
}

// testShellExecutor implements tool.ShellExecutor for testing.
type testShellExecutor struct{}

func (e *testShellExecutor) Execute(cmd string, args []string, workDir string, timeout int) (string, string, int, error) {
	// Use code executor with "shell" language
	execWorkDir := filepath.Join(os.TempDir(), "syha-test-exec")
	codeExec := codeexec.NewExecutor(execWorkDir, time.Duration(timeout)*time.Second, 1<<20, nil)
	return codeExec.Execute("shell", cmd, timeout)
}
