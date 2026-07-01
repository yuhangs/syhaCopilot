package tool

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/filesys"
)

// ---- File Read Tool ----

type FileReadTool struct {
	fm *filesys.FileManager
}

func NewFileReadTool(fm *filesys.FileManager) *FileReadTool {
	return &FileReadTool{fm: fm}
}

func (t *FileReadTool) Name() string { return "file_read" }

func (t *FileReadTool) Description() string {
	return `读取指定路径的文件内容。
输入：文件路径（绝对路径或相对路径）。
输出：文件内容的文本。
当你需要查看文件内容时使用此工具。`
}

func (t *FileReadTool) Call(ctx context.Context, input string) (string, error) {
	path := parseArg1(input)
	data, err := t.fm.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read file '%s': %w", path, err)
	}
	return string(data), nil
}

var _ tools.Tool = (*FileReadTool)(nil)

// ---- File Write Tool ----

type FileWriteTool struct {
	fm *filesys.FileManager
}

func NewFileWriteTool(fm *filesys.FileManager) *FileWriteTool {
	return &FileWriteTool{fm: fm}
}

func (t *FileWriteTool) Name() string { return "file_write" }

func (t *FileWriteTool) Description() string {
	return `将内容写入指定路径的文件。
输入格式："路径\n内容"——第一行为文件路径，其余为文件内容。
如文件已存在则覆盖，如父目录不存在则自动创建。
当你需要将数据保存到文件时使用此工具。`
}

func (t *FileWriteTool) Call(ctx context.Context, input string) (string, error) {
	path, content := parseArg2(input)
	if content == "" {
		return "", fmt.Errorf("input must be 'path\\ncontent'")
	}
	// ResolveWritePath ensures the LLM cannot scatter files in arbitrary
	// locations: absolute paths pass through, relative paths land in tmpDir.
	safePath, err := t.fm.ResolveWritePath(path)
	if err != nil {
		return "", fmt.Errorf("resolve write path '%s': %w", path, err)
	}
	if err := t.fm.WriteFile(safePath, []byte(content), 0644); err != nil {
		return "", fmt.Errorf("write file '%s': %w", path, err)
	}
	return fmt.Sprintf("Successfully wrote %d bytes to %s", len(content), safePath), nil
}

var _ tools.Tool = (*FileWriteTool)(nil)

// ---- File List Tool ----

type FileListTool struct {
	fm *filesys.FileManager
}

func NewFileListTool(fm *filesys.FileManager) *FileListTool {
	return &FileListTool{fm: fm}
}

func (t *FileListTool) Name() string { return "file_list" }

func (t *FileListTool) Description() string {
	return `列出指定路径下的文件和目录。
输入：目录路径。
输出：文件/目录名称列表及元数据（大小、修改时间）。
当你需要浏览目录内容时使用此工具。`
}

func (t *FileListTool) Call(ctx context.Context, input string) (string, error) {
	path := parseArg1(input)
	entries, err := t.fm.ListDir(path)
	if err != nil {
		return "", fmt.Errorf("list dir '%s': %w", path, err)
	}
	if len(entries) == 0 {
		return "(empty directory)", nil
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Contents of %s:\n", input))
	for _, e := range entries {
		dir := ""
		if e.IsDir {
			dir = "/"
		}
		b.WriteString(fmt.Sprintf("  %s%s  (%d bytes, %s)\n", e.Name, dir, e.Size, e.ModTime.Format("2006-01-02 15:04")))
	}
	return b.String(), nil
}

var _ tools.Tool = (*FileListTool)(nil)

// ---- File Search Tool ----

type FileSearchTool struct {
	fm *filesys.FileManager
}

func NewFileSearchTool(fm *filesys.FileManager) *FileSearchTool {
	return &FileSearchTool{fm: fm}
}

func (t *FileSearchTool) Name() string { return "file_search" }

func (t *FileSearchTool) Description() string {
	return `按名称模式搜索文件。
输入格式："搜索目录\n搜索模式"——第一行为搜索起始目录，第二行为文件名匹配模式。
当你需要按名称查找文件时使用此工具。`
}

func (t *FileSearchTool) Call(ctx context.Context, input string) (string, error) {
	basePath, pattern := parseArg2(input)
	if basePath == "" {
		return "", fmt.Errorf("input must specify a directory to search")
	}
	results, err := t.fm.SearchFiles(basePath, pattern, 5, 50)
	if err != nil {
		return "", fmt.Errorf("search files: %w", err)
	}
	if len(results) == 0 {
		return "No files found matching pattern.", nil
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Found %d files:\n", len(results)))
	for _, r := range results {
		dir := ""
		if r.IsDir {
			dir = "/"
		}
		b.WriteString(fmt.Sprintf("  %s%s  (%s)\n", r.Path, dir, r.ModTime.Format("2006-01-02 15:04")))
	}
	return b.String(), nil
}

var _ tools.Tool = (*FileSearchTool)(nil)

// ---- File Delete Tool ----

type FileDeleteTool struct {
	fm *filesys.FileManager
}

func NewFileDeleteTool(fm *filesys.FileManager) *FileDeleteTool {
	return &FileDeleteTool{fm: fm}
}

func (t *FileDeleteTool) Name() string { return "file_delete" }

func (t *FileDeleteTool) Description() string {
	return `删除指定路径的**单个文件**。
输入：要删除的文件路径（⚠️ 只能是文件，不能是目录）。
⚠️ 警告：此操作不可逆，请谨慎使用。
🔺 如果传入的是目录路径，工具会拒绝执行并返回错误提示。
🔺 如需删除目录或清空目录内容，请使用 shell_exec 工具执行相应的系统命令。`
}

func (t *FileDeleteTool) Call(ctx context.Context, input string) (string, error) {
	path := parseArg1(input)
	isDir, err := t.fm.IsDir(path)
	if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("check path '%s': %w", path, err)
	}
	if err == nil && isDir {
		return "", fmt.Errorf(
			"file_delete 不能操作目录。传入的 '%s' 是一个目录。\n\n"+
				"请根据你的实际意图选择以下方式之一：\n"+
				"1. 如果要**清空目录内容（保留目录本身）**：使用 shell_exec 执行\n"+
				"   Windows: del /q \"%s\\*\" && for /d %%i in (\"%s\\*\") do rmdir /s /q \"%%i\"\n"+
				"2. 如果要**删除目录及其所有内容**：使用 shell_exec 执行\n"+
				"   Windows: rmdir /s /q \"%s\"\n"+
				"3. 如果要**逐个删除目录中的文件**：先 file_list 列出文件，再逐个 file_delete 每个文件路径",
			path, path, path, path)
	}
	if err := t.fm.DeleteFile(path); err != nil {
		return "", fmt.Errorf("delete file '%s': %w", path, err)
	}
	return fmt.Sprintf("Successfully deleted: %s", path), nil
}

var _ tools.Tool = (*FileDeleteTool)(nil)
