package tool

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/tmc/langchaingo/tools"
)

// ShellExecTool executes shell commands.
type ShellExecTool struct {
	executor ShellExecutor
}

func NewShellExecTool(executor ShellExecutor) *ShellExecTool {
	return &ShellExecTool{executor: executor}
}

func (t *ShellExecTool) Name() string { return "shell_exec" }

func (t *ShellExecTool) Description() string {
	return `执行 Shell 命令。
输入：要执行的命令（如 "dir"、"pip install requests"、"python script.py"）。
在 Windows 上通过 cmd.exe /c 执行，在 Unix 上通过 /bin/sh -c 执行。
输出：stdout、stderr 和退出码。
用于系统操作、包管理或运行脚本。`
}

func (t *ShellExecTool) Call(ctx context.Context, input string) (string, error) {
	cmd := parseArg1(input)
	if cmd == "" {
		return "", fmt.Errorf("empty command")
	}

	timeout := 60 // default 60s

	if t.executor != nil {
		stdout, stderr, exitCode, err := t.executor.Execute(cmd, nil, "", timeout)
		if err != nil {
			return fmt.Sprintf("Error: %v\nStderr: %s", err, stderr), nil
		}
		return formatShellResult(stdout, stderr, exitCode), nil
	}

	// Fallback: execute directly via cmd.exe
	ctx2, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	exe := exec.CommandContext(ctx2, "cmd", "/c", cmd)
	exe.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	output, err := exe.CombinedOutput()
	if err != nil {
		return fmt.Sprintf("Error: %v\n%s", err, string(output)), nil
	}
	return string(output), nil
}

func formatShellResult(stdout, stderr string, exitCode int) string {
	var b strings.Builder
	if exitCode != 0 {
		b.WriteString(fmt.Sprintf("Exit code: %d\n", exitCode))
	}
	if stdout != "" {
		b.WriteString(stdout)
	}
	if stderr != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("[stderr]\n")
		b.WriteString(stderr)
	}
	if b.Len() == 0 {
		return "(no output)"
	}
	return b.String()
}

var _ tools.Tool = (*ShellExecTool)(nil)
