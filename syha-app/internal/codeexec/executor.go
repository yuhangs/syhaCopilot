package codeexec

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
)

// Result holds the output of a code execution.
type Result struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
	WorkDir  string `json:"work_dir"`
	Elapsed  string `json:"elapsed"`
}

// Executor executes code in a sandboxed temporary directory.
type Executor struct {
	mu          sync.Mutex
	workDirBase string
	timeout     time.Duration
	maxOutput   int64
	proxyEnv    []string // injected proxy environment variables for subprocesses
}

// NewExecutor creates a code executor with the given working directory base.
// proxyEnv is an optional set of environment variables (HTTP_PROXY, HTTPS_PROXY, NO_PROXY)
// that will be injected into subprocesses so they can access external networks via proxy.
func NewExecutor(workDirBase string, timeout time.Duration, maxOutput int64, proxyEnv []string) *Executor {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if maxOutput <= 0 {
		maxOutput = 1 << 20 // 1MB
	}
	return &Executor{
		workDirBase: workDirBase,
		timeout:     timeout,
		maxOutput:   maxOutput,
		proxyEnv:    proxyEnv,
	}
}

// Execute runs code in a sandboxed temporary directory.
func (e *Executor) Execute(language, code string, timeout int) (stdout, stderr string, exitCode int, err error) {
	workDir := filepath.Join(e.workDirBase, uuid.New().String())
	if err := os.MkdirAll(workDir, 0755); err != nil {
		return "", "", -1, fmt.Errorf("create work dir: %w", err)
	}
	defer os.RemoveAll(workDir) // clean up after execution

	t := time.Duration(timeout) * time.Second
	if timeout <= 0 {
		t = e.timeout
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), t)
	defer cancel()

	switch language {
	case "python":
		s, st, ec, er := e.runPython(ctx, code, workDir)
		stdout, stderr, exitCode, err = s, st, ec, er
	case "bash", "shell":
		// On Windows, route shell commands through cmd.exe /c
		// On Unix, use bash
		s, st, ec, er := e.runShell(ctx, code, workDir)
		stdout, stderr, exitCode, err = s, st, ec, er
	case "javascript":
		s, st, ec, er := e.runJavaScript(ctx, code, workDir)
		stdout, stderr, exitCode, err = s, st, ec, er
	default:
		return "", "", -1, fmt.Errorf("unsupported language: %s", language)
	}

	_ = start
	return
}

func (e *Executor) runPython(ctx context.Context, code, workDir string) (string, string, int, error) {
	scriptPath := filepath.Join(workDir, "script.py")
	if err := os.WriteFile(scriptPath, []byte(code), 0644); err != nil {
		return "", "", -1, fmt.Errorf("write script: %w", err)
	}
	// Try python3 first, fall back to python (Windows uses 'python')
	return e.runCommand(ctx, workDir, "python", scriptPath)
}

// runShell executes a shell command directly via cmd.exe /c on Windows or /bin/sh -c on Unix.
func (e *Executor) runShell(ctx context.Context, code, workDir string) (string, string, int, error) {
	// Use cmd.exe /c on Windows, /bin/sh -c on Unix
	exe := exec.CommandContext(ctx, "cmd", "/c", code)
	exe.Dir = workDir
	exe.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	var stdoutBuf, stderrBuf bytes.Buffer
	exe.Stdout = &stdoutBuf
	exe.Stderr = &stderrBuf

	// Keep PATH and TEMP so installed tools (python, node, etc.) are found
	exe.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"USERPROFILE=" + os.Getenv("USERPROFILE"),
		"TEMP=" + os.Getenv("TEMP"),
		"TMP=" + os.Getenv("TMP"),
		"SystemRoot=" + os.Getenv("SystemRoot"),
		"LANG=en_US.UTF-8",
	}
	// Inject proxy environment variables for external network access
	if len(e.proxyEnv) > 0 {
		exe.Env = append(exe.Env, e.proxyEnv...)
	}

	err := exe.Run()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return stdoutBuf.String(), stderrBuf.String(), -1, err
		}
	}

	stdout := stdoutBuf.String()
	stderr := stderrBuf.String()
	if int64(len(stdout)) > e.maxOutput {
		stdout = stdout[:e.maxOutput] + "\n... (output truncated)"
	}
	if int64(len(stderr)) > e.maxOutput {
		stderr = stderr[:e.maxOutput] + "\n... (output truncated)"
	}
	return stdout, stderr, exitCode, nil
}

func (e *Executor) runJavaScript(ctx context.Context, code, workDir string) (string, string, int, error) {
	scriptPath := filepath.Join(workDir, "script.js")
	if err := os.WriteFile(scriptPath, []byte(code), 0644); err != nil {
		return "", "", -1, fmt.Errorf("write script: %w", err)
	}
	return e.runCommand(ctx, workDir, "node", scriptPath)
}

func (e *Executor) runCommand(ctx context.Context, workDir, name string, args ...string) (string, string, int, error) {
	exe := exec.CommandContext(ctx, name, args...)
	exe.Dir = workDir
	exe.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	var stdoutBuf, stderrBuf bytes.Buffer
	exe.Stdout = &stdoutBuf
	exe.Stderr = &stderrBuf

	// Strip sensitive env vars, keep minimal set
	exe.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"USER=" + os.Getenv("USER"),
		"TEMP=" + workDir,
		"TMP=" + workDir,
		"LANG=en_US.UTF-8",
	}
	// Inject proxy environment variables for external network access
	if len(e.proxyEnv) > 0 {
		exe.Env = append(exe.Env, e.proxyEnv...)
	}

	err := exe.Run()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return stdoutBuf.String(), stderrBuf.String(), -1, err
		}
	}

	// Truncate output if too large
	stdout := stdoutBuf.String()
	stderr := stderrBuf.String()
	if int64(len(stdout)) > e.maxOutput {
		stdout = stdout[:e.maxOutput] + "\n... (output truncated)"
	}
	if int64(len(stderr)) > e.maxOutput {
		stderr = stderr[:e.maxOutput] + "\n... (output truncated)"
	}

	return stdout, stderr, exitCode, nil
}


