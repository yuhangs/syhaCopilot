package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/codeexec"
)

// CodeExecTool provides code execution capability for Python, Bash, and JavaScript.
type CodeExecTool struct {
	executor *codeexec.Executor
}

func NewCodeExecTool(executor *codeexec.Executor) *CodeExecTool {
	return &CodeExecTool{executor: executor}
}

func (t *CodeExecTool) Name() string { return "code_exec" }

func (t *CodeExecTool) Description() string {
	return `在沙箱环境中执行 Python/Bash/JavaScript 代码。
输入格式：{"language": "python", "code": "你的代码"} 或 "python\n代码内容"
支持语言：python、bash、javascript
代码在临时目录中运行，超时 30 秒。输出 stdout、stderr 和退出码。Python 已预装 openpyxl、python-docx、PyPDF2、python-pptx 等文档解析库。

典型用途：
- 🔺 当内置工具（如 file_parse）失败时，编写 Python 代码直接解析文件
- 数据分析、文件处理、文本提取、格式转换等编程任务
- .xlsx 解析示例：{"language":"python","code":"from openpyxl import load_workbook\nwb = load_workbook(r'文件路径', data_only=True)\nfor sn in wb.sheetnames:\n    ws = wb[sn]\n    for row in ws.iter_rows(values_only=True):\n        print('|'+'|'.join([str(c or '') for c in row])+'|')"}`
}

func (t *CodeExecTool) Call(ctx context.Context, input string) (string, error) {
	// Try structured JSON first: {"language": "python", "code": "..."}
	// This handles the case where the LLM sends natural key-value pairs
	// instead of using the {"input": "language\\ncode"} wrapper.
	language, code := parseCodeExecInput(input)
	if code == "" {
		return "", fmt.Errorf("input must be 'language\\ncode' or {\"language\":\"...\",\"code\":\"...\"}")
	}

	validLangs := map[string]bool{"python": true, "bash": true, "javascript": true, "js": true}
	if !validLangs[language] {
		return "", fmt.Errorf("unsupported language '%s'. Supported: python, bash, javascript", language)
	}
	if language == "js" {
		language = "javascript"
	}

	if t.executor != nil {
		stdout, stderr, exitCode, err := t.executor.Execute(language, code, 30)
		if err != nil {
			return fmt.Sprintf("Error: %v\nStderr: %s", err, stderr), nil
		}
		return formatShellResult(stdout, stderr, exitCode), nil
	}

	return "", fmt.Errorf("code executor not configured")
}

// parseCodeExecInput parses the tool input for code_exec.
// It handles two formats:
//
//  1. Wrapped format (via parseArg2):  {"input": "python\ncode..."}  → splits by \n
//  2. Structured JSON (LLM may send): {"language": "python", "code": "..."}
//
// This prevents the "input must be 'language\ncode'" error when the LLM
// ignores the single-"input" schema and sends key-value pairs instead.
func parseCodeExecInput(raw string) (language, code string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}

	// Not JSON → use the legacy parseArg2 split-by-newline approach
	if raw[0] != '{' {
		return parseArg2(raw)
	}

	// Try to parse as structured JSON with language/code or lang/code keys
	if lang, cod, ok := tryStructuredJSON(raw); ok {
		return lang, cod
	}

	// Fall back to parseArg2 (treats entire JSON as {"input": "lang\ncode"})
	return parseArg2(raw)
}

// tryStructuredJSON attempts to parse raw as a JSON object with separate
// "language"/"lang" and "code" keys. Returns (language, code, true) on success.
func tryStructuredJSON(raw string) (string, string, bool) {
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return "", "", false
	}

	// Try "language" or "lang" key
	var lang string
	if v, ok := m["language"]; ok {
		if s, ok := v.(string); ok {
			lang = s
		}
	}
	if lang == "" {
		if v, ok := m["lang"]; ok {
			if s, ok := v.(string); ok {
				lang = s
			}
		}
	}

	// Try "code" key
	var cod string
	if v, ok := m["code"]; ok {
		if s, ok := v.(string); ok {
			cod = s
		}
	}

	if lang != "" && cod != "" {
		return lang, cod, true
	}
	return "", "", false
}

var _ tools.Tool = (*CodeExecTool)(nil)
