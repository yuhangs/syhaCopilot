package tool

import (
	"context"
	"fmt"

	"github.com/atotto/clipboard"
	"github.com/tmc/langchaingo/tools"
)

// ---- Clipboard Read Tool ----

type ClipboardReadTool struct{}

func NewClipboardReadTool() *ClipboardReadTool { return &ClipboardReadTool{} }

func (t *ClipboardReadTool) Name() string { return "clipboard_read" }

func (t *ClipboardReadTool) Description() string {
	return `读取系统剪贴板中的文本内容。
输入：无需输入（输入参数会被忽略）。
输出：当前剪贴板中的文本内容。
用于获取用户已复制的内容。`
}

func (t *ClipboardReadTool) Call(ctx context.Context, input string) (string, error) {
	text, err := clipboard.ReadAll()
	if err != nil {
		return "", fmt.Errorf("read clipboard: %w", err)
	}
	if text == "" {
		return "(clipboard is empty)", nil
	}
	return text, nil
}

var _ tools.Tool = (*ClipboardReadTool)(nil)

// ---- Clipboard Write Tool ----

type ClipboardWriteTool struct{}

func NewClipboardWriteTool() *ClipboardWriteTool { return &ClipboardWriteTool{} }

func (t *ClipboardWriteTool) Name() string { return "clipboard_write" }

func (t *ClipboardWriteTool) Description() string {
	return `将文本写入系统剪贴板。
输入：要复制到剪贴板的文本内容。
输出：确认消息。
用于为用户设置剪贴板内容。`
}

func (t *ClipboardWriteTool) Call(ctx context.Context, input string) (string, error) {
	content := parseArg1(input)
	if content == "" {
		return "", fmt.Errorf("no content to copy")
	}
	if err := clipboard.WriteAll(content); err != nil {
		return "", fmt.Errorf("write clipboard: %w", err)
	}
	return fmt.Sprintf("Copied %d characters to clipboard.", len(content)), nil
}

var _ tools.Tool = (*ClipboardWriteTool)(nil)
