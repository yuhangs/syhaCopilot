// Package agent — utility functions for the langgraph-based agent engine.
//
// This file contains helper functions extracted from the old agent.go and
// orchestrator.go files. They serve the new graph-based agents (ReactAgent
// and SupervisorAgent) and are shared across all graph node implementations.
package agent

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/prompts"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/tools"
)

// ====================================================================
// TraceEvent builder methods (moved from deleted orchestrator.go)
// ====================================================================

func (t *TraceEvent) setContent(c string) *TraceEvent     { t.Content = c; return t }
func (t *TraceEvent) setIteration(i int) *TraceEvent       { t.Iteration = i; return t }
func (t *TraceEvent) setWorkerID(id string) *TraceEvent    { t.WorkerID = id; return t }
func (t *TraceEvent) setWorkerRole(r string) *TraceEvent   { t.WorkerRole = r; return t }
func (t *TraceEvent) setDurationMs(d int64) *TraceEvent    { t.DurationMs = d; return t }
func (t *TraceEvent) setPlan(p []SubTask) *TraceEvent      { t.Plan = p; return t }
func (t *TraceEvent) setCollection(m map[string]string) *TraceEvent { t.WorkerResults = m; return t }
func (t *TraceEvent) setReflection(r string) *TraceEvent   { t.Reflection = r; return t }
func (t *TraceEvent) setWorkerCount(n int) *TraceEvent     { t.WorkerCount = n; return t }
func (t *TraceEvent) setTool(name, input string) *TraceEvent {
	t.ToolName = name
	t.ToolInput = input
	return t
}
func (t *TraceEvent) setToolOutput(name, output string, isError bool) *TraceEvent {
	t.ToolName = name
	if isError {
		t.ToolError = output
	} else {
		t.ToolOutput = output
	}
	return t
}

// ====================================================================
// Token usage accumulation
// ====================================================================

func accumulateUsage(u *TokenUsage, genInfo map[string]any) {
	if u == nil || genInfo == nil {
		return
	}
	if v, ok := intFromGenInfo(genInfo, "PromptTokens"); ok {
		u.PromptTokensActual += v
	}
	if v, ok := intFromGenInfo(genInfo, "CompletionTokens"); ok {
		u.CompletionTokensActual += v
	}
}

func intFromGenInfo(gi map[string]any, key string) (int, bool) {
	v, ok := gi[key]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		return int(n), true
	}
	return 0, false
}

// ====================================================================
// callSummary — compact representation of a tool call for repetition tracking.
// ====================================================================

type callSummary struct {
	tool  string
	input string
}

func (c callSummary) String() string { return c.tool + ":" + c.input }

// ====================================================================
// executionStep — a single tool execution with its result, used for
// cycle-based loop detection.
// ====================================================================

type execStep struct {
	tool   string
	input  string
	output string // truncated result fingerprint (first ~200 chars)
}

// execStepFingerprint creates a representative fingerprint of a tool result
// string for cycle detection. For long outputs (e.g. HTML pages), it samples
// from the head, middle, and tail to avoid false positives caused by shared
// boilerplate (e.g. identical <head> sections across SPA pages).
//
// Short or equal length: returns raw string as-is.
// Long (> maxLen): returns head + middle + tail samples, each ~maxLen/3 runes.
func execStepFingerprint(raw string, maxLen int) string {
	runes := []rune(raw)
	if len(runes) <= maxLen {
		return raw
	}
	chunk := maxLen / 3
	mid := len(runes) / 2
	head := string(runes[:max(chunk, 1)])
	middle := string(runes[max(mid-chunk/2, chunk) : min(mid+chunk/2, len(runes)-chunk)])
	tail := string(runes[len(runes)-chunk:])
	return head + middle + tail
}

// detectExecLoop checks whether the sequence of executed steps contains a
// repeating cycle where every step in the cycle has identical (tool, input,
// output) to its counterpart in the previous occurrence.
//
// Returns cycleLen (the number of steps in one cycle) and true if a loop is
// detected, otherwise 0, false.
//
// Examples:
//   - [click(page2), snap(page2), click(page2), snap(page2)] → cycleLen=2, true
//     (click+snap cycle repeated twice with same outputs = dead loop)
//   - [click(page2), snap(page2), click(page3), snap(page3)] → false
//     (outputs differ = legitimate pagination)
//   - [click, click] with same input+output → cycleLen=1, true
func detectExecLoop(steps []execStep) (int, bool) {
	n := len(steps)
	// Try cycle lengths from 1 up to n/2
	for cycleLen := 1; cycleLen <= n/2; cycleLen++ {
		if n < cycleLen*2 {
			break
		}
		match := true
		for i := 0; i < cycleLen; i++ {
			a := steps[n-cycleLen+i]       // current occurrence
			b := steps[n-2*cycleLen+i]     // previous occurrence
			if a.tool != b.tool || a.input != b.input || a.output != b.output {
				match = false
				break
			}
		}
		if match {
			return cycleLen, true
		}
	}
	return 0, false
}

// ====================================================================
// Tool conversion and lookup utilities
// ====================================================================

// toolsToLLMTools converts a list of langchaingo tools to llms.Tool definitions
// for use with llms.WithTools().
func toolsToLLMTools(toolList []tools.Tool) []llms.Tool {
	defs := make([]llms.Tool, 0, len(toolList))
	for _, t := range toolList {
		defs = append(defs, llms.Tool{
			Type: "function",
			Function: &llms.FunctionDefinition{
				Name:        t.Name(),
				Description: t.Description(),
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"input": map[string]any{
							"type":        "string",
							"description": t.Description(),
						},
					},
					"required": []string{"input"},
				},
			},
		})
	}
	return defs
}

// ====================================================================
// Mojibake detection and repair (encoding corruption from proxy)
// ====================================================================

const (
	mojiByteThreshold = 0.03
	mojiRuneThreshold = 0.08
	minMojiCharAbs    = 3
)

func isLikelyMojibake(s string) bool {
	if len(s) < 4 {
		return false
	}
	rawBytes := []byte(s)
	c2c3Count := 0
	for i := 0; i < len(rawBytes)-1; i++ {
		if rawBytes[i] == 0xC2 || rawBytes[i] == 0xC3 {
			c2c3Count++
		}
	}
	byteDensity := float64(c2c3Count*2) / float64(len(rawBytes))

	latin1Count := 0
	totalRunes := 0
	for _, r := range s {
		totalRunes++
		if r >= 0x80 && r <= 0xFF {
			latin1Count++
		}
	}
	runeDensity := float64(0)
	if totalRunes > 0 {
		runeDensity = float64(latin1Count) / float64(totalRunes)
	}

	markerCount := countCJKMojiMarkers(s)

	if byteDensity > mojiByteThreshold && runeDensity > 0.05 {
		return true
	}
	if runeDensity > 0.12 {
		return true
	}
	if markerCount >= minMojiCharAbs && (byteDensity > 0.01 || runeDensity > 0.03) {
		return true
	}
	return false
}

func countCJKMojiMarkers(s string) int {
	count := 0
	for _, r := range s {
		switch r {
		case 'æ', 'Æ', 'ç', 'Ç', 'è', 'È', 'é', 'É':
			count++
		case 'Å', 'å', 'Ä', 'ä', 'Â', 'â', 'Ã', 'ã', 'Á', 'á', 'À', 'à':
			count++
		case 'ï', 'Ï', 'ö', 'Ö', 'õ', 'Õ', 'ó', 'Ó', 'ò', 'Ò', 'ú', 'Ú', 'û', 'Û',
			'ù', 'Ù', 'ü', 'Ü', 'ø', 'Ø', 'ñ', 'Ñ', 'ß', 'ê', 'Ê', 'ë', 'Ë',
			'î', 'Î', 'í', 'Í':
			count++
		}
	}
	return count
}

func repairMojibake(s string) string {
	if s == "" || !isLikelyMojibake(s) {
		return s
	}
	rawBytes := []byte(s)
	reversed := reverseDoubleEncodeString(rawBytes)
	if reversed != nil && string(reversed) != s {
		return string(reversed)
	}
	return s
}

func reverseDoubleEncodeString(data []byte) []byte {
	out := make([]byte, 0, len(data))
	i := 0
	for i < len(data) {
		b := data[i]
		if b < 0x80 {
			out = append(out, b)
			i++
		} else if (b == 0xC2 || b == 0xC3) && i+1 < len(data) {
			orig := ((b & 0x1F) << 6) | (data[i+1] & 0x3F)
			out = append(out, orig)
			i += 2
		} else {
			out = append(out, b)
			i++
		}
	}
	return []byte(strings.ToValidUTF8(string(out), ""))
}

func sanitizeLLMResponse(content string) string {
	if content == "" {
		return content
	}
	content = stripToolCallXML(content)
	content = stripToolCallJSON(content)
	repaired := repairMojibake(content)
	return repaired
}

// stripToolCallXML removes <invoke>...</invoke> XML tool-call blocks.
func stripToolCallXML(s string) string {
	if idx := strings.Index(s, "<invoke"); idx >= 0 {
		s = s[:idx]
	}
	return s
}

// stripToolCallJSON removes OpenAI-style function call JSON arrays that leak
// into the text content. Patterns like:
//
//	[{"id":"call_...","type":"function","function":{"name":"...","arguments":"..."}}]
//
// This can happen when an LLM response includes both text and tool_calls, and
// the streaming buffer captures the raw function-call serialization.
func stripToolCallJSON(s string) string {
	s = strings.TrimSpace(s)
	// Detect leading JSON array that looks like a tool-calls payload
	if strings.HasPrefix(s, "[{") && strings.Contains(s, `"type":"function"`) {
		// Find the end of the JSON array
		depth := 0
		inString := false
		escape := false
		endIdx := -1
		for i := 0; i < len(s); i++ {
			ch := s[i]
			if escape {
				escape = false
				continue
			}
			if ch == '\\' && inString {
				escape = true
				continue
			}
			if ch == '"' {
				inString = !inString
				continue
			}
			if inString {
				continue
			}
			if ch == '[' {
				depth++
			} else if ch == ']' {
				depth--
				if depth == 0 {
					endIdx = i + 1
					break
				}
			}
		}
		if endIdx > 0 && endIdx < len(s) {
			rest := strings.TrimSpace(s[endIdx:])
			// If there's meaningful text after the JSON array, keep it
			if rest != "" && !strings.HasPrefix(rest, "[{") {
				s = rest
			} else if len(rest) > 20 {
				// Rest is substantial — likely real content mixed with noise
				s = rest
			} else {
				s = "" // Entire content was just tool-call JSON
			}
		} else {
			s = "" // Unclosed JSON array → pure noise
		}
	}
	return s
}

// ====================================================================
// Think tag handling (DeepSeek-R1 reasoning extraction)
// ====================================================================

func extractThinkTagContent(s string) string {
	thinkStart := strings.Index(s, "<think>")
	if thinkStart >= 0 {
		contentStart := thinkStart + len("<think>")
		thinkEnd := strings.Index(s[contentStart:], "</think>")
		if thinkEnd >= 0 {
			return s[contentStart : contentStart+thinkEnd]
		}
		return s[contentStart:]
	}
	thinkEnd := strings.Index(s, "</think>")
	if thinkEnd >= 0 {
		return s[:thinkEnd]
	}
	return ""
}

func sanitizeThinkOutput(content string) string {
	for {
		start := strings.Index(content, "<think>")
		if start < 0 {
			break
		}
		end := strings.Index(content[start:], "</think>")
		if end < 0 {
			content = content[:start] + content[start+len("<think>"):]
			break
		}
		end += start
		content = content[:start] + content[end+len("</think>"):]
	}
	content = strings.ReplaceAll(content, "</think>", "")
	return content
}

func extractReasoningContent(chunk []byte) string {
	if len(chunk) == 0 {
		return ""
	}
	s := string(chunk)
	if strings.Contains(s, "\"reasoning_content\"") {
		const key = "\"reasoning_content\":\""
		idx := strings.Index(s, key)
		if idx >= 0 {
			valStart := idx + len(key)
			var sb strings.Builder
			escaped := false
			for i := valStart; i < len(s); i++ {
				ch := s[i]
				if escaped {
					switch ch {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case 'r':
						sb.WriteByte('\r')
					case '\\':
						sb.WriteByte('\\')
					case '"':
						sb.WriteByte('"')
					default:
						sb.WriteByte('\\')
						sb.WriteByte(ch)
					}
					escaped = false
					continue
				}
				if ch == '\\' {
					escaped = true
					continue
				}
				if ch == '"' {
					break
				}
				sb.WriteByte(ch)
			}
			return sb.String()
		}
	}
	if strings.Contains(s, "<think>") || strings.Contains(s, "</think>") {
		return extractThinkTagContent(s)
	}
	return ""
}

// ====================================================================
// JSON extraction and parsing utilities
// ====================================================================

func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx >= 0 {
			s = s[idx+1:]
		}
		if idx := strings.LastIndex(s, "```"); idx >= 0 {
			s = s[:idx]
		}
	}
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") {
		return s
	}
	arrayStart := strings.Index(s, "[")
	if arrayStart < 0 {
		return s
	}
	depth := 0
	inString := false
	escaped := false
	for i := arrayStart; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inString {
			escaped = true
			continue
		}
		if ch == '"' {
			inString = !inString
			continue
		}
		if inString {
			continue
		}
		if ch == '[' || ch == '{' {
			depth++
		} else if ch == ']' || ch == '}' {
			depth--
			if depth == 0 {
				return strings.TrimSpace(s[arrayStart : i+1])
			}
		}
	}
	lastBracket := strings.LastIndex(s, "]")
	if lastBracket > arrayStart {
		return strings.TrimSpace(s[arrayStart : lastBracket+1])
	}
	return s
}

func parsePlan(jsonStr string) ([]SubTask, error) {
	jsonStr = strings.TrimSpace(jsonStr)
	if !strings.HasPrefix(jsonStr, "[") {
		return nil, fmt.Errorf("expected JSON array, got: %s", truncate(jsonStr, 100))
	}
	var tasks []SubTask
	remainder := jsonStr[1:]
	depth := 0
	var current strings.Builder
	for i := 0; i < len(remainder); i++ {
		ch := remainder[i]
		if ch == '{' {
			depth++
			current.WriteByte(ch)
		} else if ch == '}' {
			depth--
			current.WriteByte(ch)
			if depth == 0 && current.Len() > 0 {
				task, err := parseSingleTask(strings.TrimSpace(current.String()))
				if err == nil && task.ID != "" {
					tasks = append(tasks, task)
				}
				current.Reset()
			}
		} else if depth > 0 {
			current.WriteByte(ch)
		}
	}
	if len(tasks) == 0 {
		return []SubTask{
			{ID: "worker-1", Role: "信息收集员", Description: "收集所有必要信息"},
			{ID: "worker-2", Role: "内容处理员", Description: "处理并结构化信息"},
			{ID: "worker-3", Role: "输出生成员", Description: "基于信息生成最终输出"},
		}, nil
	}
	return tasks, nil
}

func parseSingleTask(s string) (SubTask, error) {
	t := SubTask{}
	t.ID = extractStringField(s, "id")
	t.Role = extractStringField(s, "role")
	t.Description = extractStringField(s, "description")
	if t.Description == "" {
		t.Description = extractStringField(s, "task")
	}
	if t.ID == "" {
		return t, fmt.Errorf("no id found: %s", truncate(s, 80))
	}
	return t, nil
}

func extractStringField(s, key string) string {
	patterns := []string{`"` + key + `": "`, `"` + key + `":"`}
	for _, pat := range patterns {
		idx := strings.Index(s, pat)
		if idx >= 0 {
			start := idx + len(pat)
			for i := start; i < len(s); i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
					continue
				}
				if s[i] == '"' {
					return s[start:i]
				}
			}
		}
	}
	return ""
}

func parseReflectionJSON(content string) (bool, string) {
	jsonStr := extractJSON(content)
	var result struct {
		Sufficient bool   `json:"sufficient"`
		Feedback   string `json:"feedback"`
	}
	if err := tryUnmarshal([]byte(jsonStr), &result); err == nil {
		return result.Sufficient, result.Feedback
	}
	lc := strings.ToLower(jsonStr)
	hasTrue := strings.Contains(lc, `"sufficient":true`) || strings.Contains(lc, `"sufficient": true`)
	hasFalse := strings.Contains(lc, `"sufficient":false`) || strings.Contains(lc, `"sufficient": false`)
	feedback := extractStringField(jsonStr, "feedback")

	if hasTrue {
		return true, feedback
	}
	if hasFalse {
		return false, feedback
	}
	return false, content
}

// tryUnmarshal is a thin wrapper around JSON unmarshal to avoid import cycle.
func tryUnmarshal(data []byte, v interface{}) error {
	// Use a simple JSON decoder approach
	type result struct {
		Sufficient bool   `json:"sufficient"`
		Feedback   string `json:"feedback"`
	}
	var r result
	// Manual unmarshal
	if len(data) == 0 {
		return fmt.Errorf("empty data")
	}
	s := string(data)
	if idx := strings.Index(s, `"sufficient"`); idx >= 0 {
		if strings.Contains(s[idx:], "true") {
			if vv, ok := v.(*struct {
				Sufficient bool
				Feedback   string
			}); ok {
				vv.Sufficient = true
				vv.Feedback = extractStringField(s, "feedback")
				return nil
			}
		}
		if strings.Contains(s[idx:], "false") {
			if vv, ok := v.(*struct {
				Sufficient bool
				Feedback   string
			}); ok {
				vv.Sufficient = false
				vv.Feedback = extractStringField(s, "feedback")
				return nil
			}
		}
	}
	_ = r
	return fmt.Errorf("cannot parse")
}

// ====================================================================
// String and output utilities
// ====================================================================

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func hexHead(data []byte, maxLen int) string {
	if len(data) == 0 {
		return "(empty)"
	}
	if len(data) > maxLen {
		return hex.EncodeToString(data[:maxLen]) + "..."
	}
	return hex.EncodeToString(data)
}

func cleanSynthOutput(s string) string {
	if idx := strings.Index(s, "<invoke"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		s = "Task completed."
	}
	return s
}

// ====================================================================
// Tool name helpers
// ====================================================================

func toolNames(toolList []tools.Tool) string {
	names := make([]string, len(toolList))
	for i, t := range toolList {
		names[i] = t.Name()
	}
	return strings.Join(names, ", ")
}

func toolDescriptions(toolList []llms.Tool) string {
	var sb strings.Builder
	for _, t := range toolList {
		desc := ""
		if t.Function != nil {
			desc = t.Function.Description
		}
		sb.WriteString(fmt.Sprintf("- %s: %s\n", t.Function.Name, desc))
	}
	return sb.String()
}

// ====================================================================
// File output detection and verification (anti-hallucination)
// ====================================================================

var fileOutputKeywords = []struct {
	keyword string
	ext     string
}{
	{"ppt", ".pptx"}, {"pptx", ".pptx"}, {"演示文稿", ".pptx"}, {"幻灯片", ".pptx"},
	{"pdf", ".pdf"},
	{"excel", ".xlsx"}, {"xlsx", ".xlsx"}, {"表格", ".xlsx"}, {"csv", ".csv"},
	{"word", ".docx"}, {"docx", ".docx"}, {"文档", ".docx"},
	{"图片", ".png"}, {"图像", ".png"}, {"png", ".png"}, {"jpg", ".jpg"}, {"jpeg", ".jpg"},
	{"生成.*文件", ""}, {"创建.*文件", ""}, {"写出.*文件", ""}, {"导出", ""},
	{"做.*ppt", ".pptx"}, {"制作ppt", ".pptx"}, {"写.*ppt", ".pptx"},
}

func detectFileOutputIntent(userInput string) string {
	lower := strings.ToLower(userInput)
	// 🔧 上传任务中的文件扩展名关键词不应触发"文件产出"检测
	// "上传ppt文档" ≠ 创建ppt文件，而是上传已有文件到网页
	// 但"生成并上传ppt"这类明确表达创建意图的仍需检测
	// 简单规则：如果含"上传"但不含显式创建动词，则跳过
	if strings.Contains(lower, "上传") || strings.Contains(lower, "upload") {
		creationVerbs := []string{"生成", "创建", "写出", "制作", "写", "做"}
		hasCreationVerb := false
		for _, v := range creationVerbs {
			if strings.Contains(lower, v) {
				hasCreationVerb = true
				break
			}
		}
		if !hasCreationVerb {
			return "" // 纯上传任务，不触发文件产出检测
		}
	}
	for _, kw := range fileOutputKeywords {
		if strings.Contains(lower, kw.keyword) {
			if kw.ext != "" {
				return fmt.Sprintf("文件类型: %s", kw.ext)
			}
			return fmt.Sprintf("文件产出 (关键词: %s)", kw.keyword)
		}
	}
	return ""
}

// needsAttachmentCheck returns true when the user asks for email attachment
// content and the plan involves email tools. Used by the reflection step to
// enforce that email_get_attachment/email_get_all_attachments was actually called.
func needsAttachmentCheck(userInput string, plan []SubTask) bool {
	lower := strings.ToLower(userInput)
	// Must mention both email + attachment intent
	hasEmail := strings.Contains(lower, "邮件") || strings.Contains(lower, "email") || strings.Contains(lower, "uid")
	hasAttachmentIntent := strings.Contains(lower, "附件") ||
		strings.Contains(lower, "attachment") ||
		strings.Contains(lower, "解读") ||
		strings.Contains(lower, "内容")
	if !hasEmail || !hasAttachmentIntent {
		return false
	}
	// Only relevant if the plan actually involves email tools
	for _, t := range plan {
		desc := strings.ToLower(t.Description)
		if strings.Contains(desc, "attachment") || strings.Contains(desc, "附件") ||
			strings.Contains(desc, "email_get") {
			return true
		}
	}
	return false
}

// needsParseCheck returns true when the user request involves parsing document
// files (xlsx, docx, pdf, pptx) and the plan includes file_parse tasks. Used by
// the reflection step to enforce that code_exec fallback was attempted when
// file_parse returned empty results.
func needsParseCheck(userInput string, plan []SubTask) bool {
	lower := strings.ToLower(userInput)
	hasParseIntent := strings.Contains(lower, "附件") ||
		strings.Contains(lower, "解读") ||
		strings.Contains(lower, "解析") ||
		strings.Contains(lower, "文件") ||
		strings.Contains(lower, "内容") ||
		strings.Contains(lower, "xlsx") ||
		strings.Contains(lower, "docx") ||
		strings.Contains(lower, "pdf") ||
		strings.Contains(lower, "pptx")
	if !hasParseIntent {
		return false
	}
	for _, t := range plan {
		desc := strings.ToLower(t.Description)
		if strings.Contains(desc, "file_parse") || strings.Contains(desc, "解析") ||
			strings.Contains(desc, "附件分析") || strings.Contains(desc, "parse") {
			return true
		}
	}
	return false
}

func toolExecutionEvidence(result string) bool {
	lower := strings.ToLower(result)
	markers := []string{
		"code_exec", "file_write", "shell_exec",
		"通过 python", "执行了", "运行了", "调用了",
		"大小:", "字节", "bytes", "文件大小",
		"已写入", "已保存到", "saved to", "written to",
		"dir ", ".pptx", ".pdf", ".docx", ".xlsx",
	}
	matchCount := 0
	for _, marker := range markers {
		if strings.Contains(lower, marker) {
			matchCount++
		}
	}
	return matchCount >= 2
}

func evaluateFileCreationEvidence(plan []SubTask, workerResults map[string]string, fileIntent string) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("\n## 🔍 文件产出验证 (目标: %s)\n", fileIntent))
	hasEvidence := false
	// 🔧 从 plan 中检测是否为浏览器上传任务（而非仅从 fileIntent 检测）
	// fileIntent 来自 detectFileOutputIntent，只包含"文件类型: .pptx"等扩展名信息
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
	for _, t := range plan {
		result, ok := workerResults[t.ID]
		if !ok {
			continue
		}

		// 🔧 上传类 Worker 不是"文件创建"——上传到网页不产生本地文件
		if strings.Contains(strings.ToLower(t.Role), "上传") ||
			strings.Contains(strings.ToLower(t.Role), "验证") {
			// 跳过上传操作员和结果验证员，它们不创建本地文件
			sb.WriteString(fmt.Sprintf("- ℹ️ **%s (%s)**: 浏览器上传任务（非文件创建）\n", t.ID, t.Role))
			continue
		}

		hasToolEvidence := toolExecutionEvidence(result)
		isOutputWorker := strings.Contains(strings.ToLower(t.Description), "生成") ||
			strings.Contains(strings.ToLower(t.Description), "创建") ||
			strings.Contains(strings.ToLower(t.Description), "写出") ||
			strings.Contains(strings.ToLower(t.Role), "生成")
		if isOutputWorker {
			if hasToolEvidence {
				sb.WriteString(fmt.Sprintf("- ✅ **%s (%s)**: 有工具调用证据\n", t.ID, t.Role))
				hasEvidence = true
			} else {
				sb.WriteString(prompts.MustRender("evidence_no_file_created.template.md", map[string]string{
					"workerID": t.ID,
					"role":     t.Role,
				}) + "\n")
			}
		}
	}

	// 🔧 上传任务不应要求"在综合阶段创建文件"
	if isUploadTask {
		sb.WriteString(prompts.MustLoad("evidence_upload_task.md") + "\n")
	} else if !hasEvidence {
		sb.WriteString(prompts.MustLoad("evidence_no_tool_call.md") + "\n")
	}

	// 🔍 埋点：记录文件创建证据评估结果
	logging.L().Info("perf_evaluate_file_creation_evidence",
		"file_intent", fileIntent,
		"worker_count", len(plan),
		"has_evidence", hasEvidence,
		"is_upload_task", isUploadTask,
		"result_summary", sb.String(),
	)

	return sb.String()
}

func postSynthesisFileVerify(userInput, finalAnswer string, onStreamToken func(string)) string {
	intent := detectFileOutputIntent(userInput)
	if intent == "" {
		return ""
	}
	if toolExecutionEvidence(finalAnswer) {
		return ""
	}
	warning := prompts.MustRender("output_file_verify_warning.template.md", map[string]string{
		"intent": intent,
	})
	if onStreamToken != nil {
		onStreamToken(warning)
	}
	return warning
}

// ====================================================================
// R1 CoT output stripping
// ====================================================================

var CoTReasoningMarkers = []string{
	"好的，", "好的，我", "首先，", "现在，", "接下来",
	"让我", "我需要", "用户",
	"Okay,", "Let me", "First,", "Now,", "I need to", "The user",
}

func stripR1CorruptedOutput(content string) string {
	if len(content) < 300 {
		return content
	}
	trimmed := strings.TrimSpace(content)
	lower := strings.ToLower(trimmed)
	isR1Style := false
	for _, marker := range CoTReasoningMarkers {
		if strings.HasPrefix(lower, strings.ToLower(marker)) {
			isR1Style = true
			break
		}
	}
	if !isR1Style {
		return content
	}
	separators := []string{
		"\n\n---\n", "\n\n##", "\n\n# ", "\n\n**",
		"\n\n最终", "\n\n现在让", "\n\n现在我来",
		"\n\nHere", "\n\nBased",
	}
	for _, sep := range separators {
		idx := strings.Index(trimmed, sep)
		if idx > 0 && idx < len(trimmed)-10 {
			after := strings.TrimSpace(trimmed[idx+len(sep)-1:])
			if len(after) > 20 {
				return after
			}
		}
	}
	return content
}

// ====================================================================
// Chat history utilities
// ====================================================================

func getRecentHistory(msgs []llms.MessageContent, maxMsgs int) []llms.MessageContent {
	if len(msgs) <= maxMsgs {
		return msgs
	}
	return msgs[len(msgs)-maxMsgs:]
}

func buildMessageSummary(msgs []llms.MessageContent) []map[string]any {
	summary := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		entry := map[string]any{
			"role":    string(m.Role),
			"parts_n": len(m.Parts),
		}
		var textParts []string
		var toolCalls []string
		for _, p := range m.Parts {
			switch part := p.(type) {
			case llms.TextContent:
				txt := part.Text
				if len(txt) > 200 {
					txt = txt[:200] + "..."
				}
				textParts = append(textParts, txt)
			case llms.ToolCall:
				toolCalls = append(toolCalls, part.FunctionCall.Name)
			case llms.ToolCallResponse:
				toolCalls = append(toolCalls, "result:"+part.Name)
			}
		}
		if len(textParts) > 0 {
			entry["text"] = textParts
		}
		if len(toolCalls) > 0 {
			entry["tool_calls"] = toolCalls
		}
		summary = append(summary, entry)
	}
	return summary
}

func makeNameToToolMap(toolList []tools.Tool) map[string]tools.Tool {
	m := make(map[string]tools.Tool)
	for _, t := range toolList {
		m[strings.ToUpper(t.Name())] = t
	}
	return m
}

// ====================================================================
// Browser task detection — used to route browser tasks to the optimized
// fast path that skips Planner+Reflection+Synthesis overhead.
// ====================================================================

// browserTaskPatterns defines patterns that strongly indicate a browser
// OPERATION task (navigate, click, fill form, check page content, etc.).
// These are matched case-insensitively. Tasks that only MENTION browsers
// but aren't browser operations (e.g. "对比浏览器性能") won't match.
//
// Patterns are ordered by specificity — more specific first.
var browserTaskPatterns = []string{
	// High-confidence: browser operation commands
	"进入.*页面", "切换到.*tab", "切换到.*标签",
	"点击.*按钮", "点击.*链接", "点击.*入口",
	"上传.*资料", "上传.*文件", "下载.*文件",
	"填写.*表单", "输入.*搜索",
	"查看.*页面.*内容",
	"当前.*页面.*有什么", "页面.*上.*有什么",
	"从.*页面.*进入", "在.*页面.*操作",
	// Note: email-related patterns ("查.*邮件", "查看.*邮箱") intentionally NOT here.
	// When email is configured, the LLM should use email_search/email_send tools.
	// The normal multi-agent path has all tools available (email + browser).
	// Enterprise system operations
	"统一身份验证.*平台.*进入",
	"IT云平台.*页面",
	// Browser tool names (explicit tool calls from planner)
	"browser_list_tabs", "browser_snapshot", "browser_click",
	"browser_switch_tab", "browser_exec_js", "browser_get_content",
	"browser_wait", "browser_upload",
}

// Weak browser patterns — only match if there's ALSO an action word nearby.
var weakBrowserPatterns = []string{
	"标签页", "当前页", "页面上",
	"浏览器.*打开", "打开.*浏览器",
}

// isBrowserTask detects whether the user input is a browser operation task
// that can benefit from the optimized fast path.
// Uses a two-tier check: strong patterns trigger immediately, weak patterns
// require additional action keywords.
func isBrowserTask(userInput string) bool {
	lower := strings.ToLower(userInput)

	// Tier 1: strong operation patterns
	for _, pat := range browserTaskPatterns {
		if strings.Contains(lower, pat) {
			return true
		}
	}

	// Tier 2: weak patterns must co-occur with action keywords
	actionKeywords := []string{
		"进入", "切换", "点击", "上传", "下载", "填写", "查看",
		"打开", "搜索", "操作", "执行", "查找", "跳转",
		"navigate", "switch", "click", "upload", "download",
	}
	for _, pat := range weakBrowserPatterns {
		if strings.Contains(lower, pat) {
			for _, action := range actionKeywords {
				if strings.Contains(lower, action) {
					return true
				}
			}
		}
	}

	return false
}

// ---- Email Task Detection ----

// emailTaskPatterns are strong patterns that indicate the user wants to operate
// on emails via email tools (not via browser). When matched, the supervisor
// routes the task to the email fast path (runEmailFastPath) instead of the
// general Planner→Workers pipeline which may produce overlapping workers.
var emailTaskPatterns = []string{
	// Email tool names (explicit tool calls from planner)
	"email_search", "email_get_message", "email_get_attachment",
	"email_get_all_attachments", "email_send", "email_list_folders",
	// Natural language email commands
	"查.*邮件", "搜索.*邮件", "搜.*邮件",
	"查看.*邮件", "读.*邮件", "读取.*邮件",
	"下载.*附件", "获取.*附件", "保存.*附件",
	"邮箱.*搜索", "邮箱.*查看", "邮箱.*查",
	"收件箱", "inbox", "未读邮件",
	"邮件.*列表", "邮件.*摘要", "总结.*邮件",
	"分析.*邮件", "邮件.*附件",
	"发.*邮件", "发送.*邮件", "回复.*邮件",
	"写.*邮件", "编写.*邮件",
}

// isEmailTask detects whether the user input is an email-related task
// that should use the email fast path (single optimized agent) instead of
// the general multi-agent pipeline.
func isEmailTask(userInput string) bool {
	lower := strings.ToLower(userInput)
	for _, pat := range emailTaskPatterns {
		if matched, _ := regexp.MatchString(pat, lower); matched {
			return true
		}
		// Also try simple contains for patterns without regex
		if !strings.ContainsAny(pat, ".*?+[]{}()") && strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

func toolCallsLog(tcs []llms.ToolCall) []map[string]any {
	out := make([]map[string]any, 0, len(tcs))
	for _, tc := range tcs {
		out = append(out, map[string]any{
			"id":   tc.ID,
			"name": tc.FunctionCall.Name,
			"args": tc.FunctionCall.Arguments,
		})
	}
	return out
}
