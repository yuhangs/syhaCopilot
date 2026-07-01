package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/codeexec"
	"github.com/syha/syha-app/internal/filesys"
	"github.com/syha/syha-app/internal/logging"
)

// FileParseTool parses document files (PDF, DOCX, XLSX, PPTX) and extracts
// their text content using Python libraries. This is a universal tool that
// auto-detects the format and dispatches to the appropriate parser.
type FileParseTool struct {
	fileMgr  *filesys.FileManager
	codeExec *codeexec.Executor
	shell    ShellExecutor
}

func NewFileParseTool(fm *filesys.FileManager, ce *codeexec.Executor, sh ShellExecutor) *FileParseTool {
	return &FileParseTool{fileMgr: fm, codeExec: ce, shell: sh}
}

func (t *FileParseTool) Name() string { return "file_parse" }

func (t *FileParseTool) Description() string {
	return `解析文档文件并提取文本内容。支持 PDF、Word (.docx)、Excel (.xlsx, .xls)、PowerPoint (.pptx) 格式。

参数 (JSON 对象或纯文件路径):
{
  "file_path": "D:/path/to/file.xlsx"     // 要解析的文件路径
}

或直接传入文件路径字符串。

解析结果返回文档的文本内容，表格数据以 Markdown 表格格式呈现。
对于无法识别格式的文件会返回错误提示。`
}

func (t *FileParseTool) Call(ctx context.Context, input string) (string, error) {
	logging.L().Info("file_parse_tool_called")

	filePath := extractFilePath(strings.TrimSpace(input))
	if filePath == "" {
		return "", fmt.Errorf("缺少 file_path 参数")
	}

	fullPath, safeErr := t.fileMgr.SafePath(filePath)
	if safeErr != nil {
		logging.L().Error("file_parse_safe_path_failed", "path", filePath, "error", safeErr)
		return "", fmt.Errorf("文件路径无效: %w", safeErr)
	}
	if !t.fileMgr.FileExists(fullPath) {
		logging.L().Error("file_parse_not_found", "path", fullPath)
		return "", fmt.Errorf("文件不存在: %s", fullPath)
	}

	ext := strings.ToLower(filepath.Ext(fullPath))
	format, _ := detectFormat(ext)
	if format == "" {
		logging.L().Info("file_parse_unsupported_format", "ext", ext)
		return "", fmt.Errorf("不支持的文件格式: %s。支持的格式: .pdf, .docx, .xlsx, .xls, .pptx", ext)
	}

	logging.L().Info("file_parse_parsing", "path", fullPath, "format", format)

	// Try parsing with Python
	code := buildParseCode(format, fullPath)
	stdout, stderr, exitCode, err := t.codeExec.Execute("python", code, 60)
	if err != nil || exitCode != 0 {
		// Auto-install missing package and retry
		if strings.Contains(stderr, "No module named") || strings.Contains(stderr, "ModuleNotFoundError") {
			pkg := parserLibrary(format)
			logging.L().Info("file_parse_auto_install", "package", pkg)
			if t.shell != nil {
				_, installErr, _, _ := t.shell.Execute("pip", []string{"install", pkg}, "", 120)
				if installErr != "" {
					logging.L().Warn("file_parse_install_failed", "pkg", pkg, "stderr", installErr)
				}
			}
			// Retry
			stdout, stderr, exitCode, err = t.codeExec.Execute("python", code, 60)
		}
	}

	if err != nil {
		logging.L().Error("file_parse_python_error", "error", err, "stderr", stderr)
		return "", fmt.Errorf("解析 %s 文件失败: %v\n%s", format, err, stderr)
	}
	if exitCode != 0 {
		logging.L().Error("file_parse_exit_error", "exitCode", exitCode, "stderr", stderr)
		return "", fmt.Errorf("解析 %s 文件失败 (exit %d):\n%s", format, exitCode, stderr)
	}

	result := stdout
	if result == "" {
		result = "(文档为空或无法提取文本内容。如果文件确实有内容，请尝试用 code_exec 工具编写 Python 脚本自行解析该文件。)"
	}
	if strings.Contains(result, "(文档为空或无法提取文本内容") || strings.Contains(result, "文件中所有行均为空行") {
		logging.L().Warn("file_parse_empty_result", "format", format, "path", fullPath,
			"stderr", stderr, "exitCode", exitCode)
	}

	// Truncate if too large
	const maxLen = 50000
	if len(result) > maxLen {
		result = result[:maxLen] + fmt.Sprintf("\n\n...(已截断，共 %d 字符)", len(result))
	}

	logging.L().Info("file_parse_complete", "format", format, "result_len", len(result))
	return result, nil
}

func extractFilePath(input string) string {
	// Try JSON with standard unmarshaling
	if strings.HasPrefix(input, "{") {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(input), &m); err == nil {
			for _, key := range []string{"file_path", "filepath", "path"} {
				if v, ok := m[key]; ok {
					if s, ok := v.(string); ok && s != "" {
						return s
					}
				}
			}
		}
	}
	// Plain path
	return input
}

// detectFormat returns the human-readable format name and internal format code
// based on file extension.
func detectFormat(ext string) (name, code string) {
	switch ext {
	case ".pdf":
		return "PDF", "pdf"
	case ".docx":
		return "Word", "docx"
	case ".xlsx":
		return "Excel", "xlsx"
	case ".xls":
		return "Excel", "xls"
	case ".pptx":
		return "PowerPoint", "pptx"
	default:
		return "", ""
	}
}

func parserLibrary(format string) string {
	switch format {
	case "pdf":
		return "PyPDF2"
	case "docx":
		return "python-docx"
	case "xlsx", "xls":
		return "openpyxl"
	case "pptx":
		return "python-pptx"
	}
	return ""
}

// buildParseCode generates Python code to parse the given file format.
func buildParseCode(format, filePath string) string {
	escaped := strings.ReplaceAll(filePath, "\\", "\\\\")
	escaped = strings.ReplaceAll(escaped, "'", "\\'")

	switch format {
	case "pdf":
		return fmt.Sprintf(pdfParserTemplate, escaped)
	case "docx":
		return fmt.Sprintf(docxParserTemplate, escaped)
	case "xlsx", "xls":
		return fmt.Sprintf(xlsxParserTemplate, escaped)
	case "pptx":
		return fmt.Sprintf(pptxParserTemplate, escaped)
	}
	return "print('unsupported format')"
}

// Python parser templates — each receives {file_path} via %s formatting.

const pdfParserTemplate = `import sys
try:
    from PyPDF2 import PdfReader
    reader = PdfReader(r'%s')
    pages = []
    for i, page in enumerate(reader.pages):
        text = page.extract_text()
        if text and text.strip():
            pages.append(f"--- 第{i+1}页 ---\n{text.strip()}")
    if pages:
        print("\n\n".join(pages))
    else:
        print("(PDF 文件无可提取的文本层，可能是扫描件或图片PDF)")
except Exception as e:
    print(f"解析 PDF 出错: {e}", file=sys.stderr)
    sys.exit(1)
`

const docxParserTemplate = `import sys
try:
    from docx import Document
    doc = Document(r'%s')
    parts = []

    # Extract paragraphs
    paras = []
    para_count = 0
    for p in doc.paragraphs:
        text = p.text.strip()
        if text:
            para_count += 1
            style = p.style.name if p.style else ''
            if 'Heading' in style or 'heading' in style.lower():
                try:
                    level = int(''.join(c for c in style if c.isdigit()) or '1')
                except:
                    level = 1
                paras.append('#' * min(level, 6) + ' ' + text)
            else:
                paras.append(text)
    if paras:
        parts.append('\n'.join(paras))

    # Extract tables
    for ti, table in enumerate(doc.tables):
        rows = []
        for ri, row in enumerate(table.rows):
            cells = [cell.text.strip().replace('\n', ' ') for cell in row.cells]
            # Skip fully empty rows
            if all(c == '' for c in cells):
                continue
            rows.append('| ' + ' | '.join(cells) + ' |')
            if ri == 0 or (len(rows) == 1 and ri == 0):
                rows.insert(1 if len(rows) > 0 else 0, '| ' + ' | '.join(['---'] * len(cells)) + ' |')
        if rows:
            parts.append(f'\n### 表{ti+1}\n' + '\n'.join(rows))

    result = '\n\n'.join(parts)
    if result.strip():
        print(result)
    else:
        # Even if no text, report document structure
        info = [f'段落数: {len(doc.paragraphs)}',
                f'表格数: {len(doc.tables)}',
                f'节数: {len(doc.sections)}']
        print('\n'.join(info))
        print('\n(Word 文档结构如上，但未提取到可见文本内容。文件可能只包含图片或使用了不支持的格式)')
except Exception as e:
    print(f"解析 Word 出错: {e}", file=sys.stderr)
    sys.exit(1)
`

const xlsxParserTemplate = `import sys
try:
    from openpyxl import load_workbook
    wb = load_workbook(r'%s', data_only=True)
    parts = []
    for sn in wb.sheetnames:
        ws = wb[sn]
        parts.append(f'## 工作表: {sn}（共 {ws.max_row} 行 x {ws.max_column} 列）')
        row_count = 0
        max_rows = 500
        
        # Build merged cell map for better handling
        merged_map = {}
        for mc in ws.merged_cells.ranges:
            for row in range(mc.min_row, mc.max_row + 1):
                for col in range(mc.min_col, mc.max_col + 1):
                    if (row, col) != (mc.min_row, mc.min_col):
                        merged_map[(row, col)] = (mc.min_row, mc.min_col)
        
        for row in ws.iter_rows(min_row=1, max_row=min(ws.max_row, max_rows + 1), values_only=False):
            if row_count >= max_rows:
                parts.append(f'\n...(共 {ws.max_row} 行，仅显示前 {max_rows} 行)')
                break
            cells = []
            for c in row:
                val = c.value
                # Check if this cell is a merged cell slave
                coord = (c.row, c.column)
                if coord in merged_map:
                    src = merged_map[coord]
                    src_cell = ws.cell(row=src[0], column=src[1])
                    val = src_cell.value
                cells.append(str(val) if val is not None else '')
            # Skip fully empty rows
            if all(v == '' for v in cells):
                continue
            parts.append('| ' + ' | '.join(cells) + ' |')
            if row_count == 0:
                parts.append('| ' + ' | '.join(['---'] * len(cells)) + ' |')
            row_count += 1
        parts.append('')
    result = '\n'.join(parts)
    if result.strip():
        print(result)
    else:
        info_lines = [f'## 工作表列表']
        for sn in wb.sheetnames:
            ws = wb[sn]
            info_lines.append(f'- {sn}: {ws.max_row} 行 x {ws.max_column} 列')
        info_lines.append('\n(Excel 文件中所有行均为空行或无法识别内容，请检查文件格式是否正确)')
        print('\n'.join(info_lines))
except Exception as e:
    print(f"解析 Excel 出错: {e}", file=sys.stderr)
    sys.exit(1)
`

const pptxParserTemplate = `import sys
try:
    from pptx import Presentation
    prs = Presentation(r'%s')
    parts = []
    for si, slide in enumerate(prs.slides):
        texts = []
        for shape in slide.shapes:
            if shape.has_text_frame:
                for para in shape.text_frame.paragraphs:
                    t = para.text.strip()
                    if t:
                        texts.append(t)
            if shape.has_table:
                table = shape.table
                rows = []
                for ri, row in enumerate(table.rows):
                    cells = [cell.text.strip().replace('\n', ' ') for cell in row.cells]
                    rows.append('| ' + ' | '.join(cells) + ' |')
                    if ri == 0:
                        rows.append('| ' + ' | '.join(['---'] * len(cells)) + ' |')
                texts.append('\n'.join(rows))
        if texts:
            parts.append(f'### 第{si+1}页\n' + '\n'.join(texts))
    result = '\n\n'.join(parts)
    if result.strip():
        print(result)
    else:
        print("(PowerPoint 文件无可提取的文本内容)")
except Exception as e:
    print(f"解析 PowerPoint 出错: {e}", file=sys.stderr)
    sys.exit(1)
`

var _ tools.Tool = (*FileParseTool)(nil)
