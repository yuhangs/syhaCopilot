package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syha/syha-app/internal/email"
	"github.com/syha/syha-app/internal/filesys"
	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/prompts"
)

// EmailSearchTool searches emails with flexible filters.
type EmailSearchTool struct {
	mgr *email.Manager
}

func NewEmailSearchTool(mgr *email.Manager) *EmailSearchTool {
	return &EmailSearchTool{mgr: mgr}
}

func (t *EmailSearchTool) Name() string { return "email_search" }

func (t *EmailSearchTool) Description() string {
	return `搜索邮件。支持多种搜索条件，返回匹配的邮件列表。

参数 (JSON 对象，所有字段可选):
{
  "folder": "INBOX",        // 邮箱文件夹，默认 INBOX
  "from": "sender@example.com",    // 发件人（模糊匹配）
  "to": "recipient@example.com",   // 收件人（模糊匹配）
  "subject": "关键词",            // 主题关键词
  "body_contains": "关键词",      // 正文关键词
  "since": "2024-01-01",          // 起始日期 (YYYY-MM-DD)
  "before": "2024-12-31",         // 截止日期 (YYYY-MM-DD)
  "unread_only": true,            // 仅未读邮件
  "max_results": 20               // 最大返回数量
}

返回 JSON 数组，每条包含: uid, subject, from, to, cc, date, body_text, attachments, flags, folder`
}

func (t *EmailSearchTool) Call(ctx context.Context, input string) (string, error) {
	logging.L().Info("email_search_tool_called", "input_len", len(input))

	if !t.mgr.IsEnabled() {
		logging.L().Warn("email_search_disabled")
		return "", fmt.Errorf("邮箱功能未启用，请先在设置中配置邮箱")
	}

	emails, err := t.mgr.SearchEmails(strings.TrimSpace(input))
	if err != nil {
		logging.L().Error("email_search_tool_failed", "error", err)
		return "", fmt.Errorf("邮件搜索失败: %w", err)
	}

	if len(emails) == 0 {
		logging.L().Info("email_search_tool_no_results")
		return "未找到匹配的邮件。可以尝试放宽搜索条件（如扩大日期范围、减少关键词）。", nil
	}

	// Format output: show list with key info
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("找到 %d 封邮件:\n\n", len(emails)))
	for i, em := range emails {
		sb.WriteString(fmt.Sprintf("--- 邮件 %d ---\n", i+1))
		sb.WriteString(fmt.Sprintf("UID: %s\n", em.UID))
		sb.WriteString(fmt.Sprintf("日期: %s\n", em.Date.Format("2006-01-02 15:04:05")))
		sb.WriteString(fmt.Sprintf("发件人: %s\n", em.From))
		sb.WriteString(fmt.Sprintf("收件人: %s\n", strings.Join(em.To, ", ")))
		if len(em.CC) > 0 {
			sb.WriteString(fmt.Sprintf("抄送: %s\n", strings.Join(em.CC, ", ")))
		}
		sb.WriteString(fmt.Sprintf("主题: %s\n", em.Subject))

		// Show read status
		unread := true
		for _, f := range em.Flags {
			if f == `\Seen` {
				unread = false
				break
			}
		}
		if unread {
			sb.WriteString("状态: 【未读】\n")
		}

		// Show body preview (first 200 chars)
		preview := em.BodyText
		if preview == "" {
			preview = stripHTML(em.BodyHTML)
		}
		if len([]rune(preview)) > 200 {
			preview = string([]rune(preview)[:200]) + "..."
		}
		if preview != "" {
			sb.WriteString(fmt.Sprintf("正文预览: %s\n", preview))
		}

		// Show attachments
		if len(em.Attachments) > 0 {
			sb.WriteString("附件: ")
			for j, att := range em.Attachments {
				if j > 0 {
					sb.WriteString(", ")
				}
				sb.WriteString(fmt.Sprintf("%s (%d bytes)", att.Filename, att.Size))
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}

	sb.WriteString(prompts.MustLoad("email_search_hint.md"))

	logging.L().Info("email_search_tool_complete", "results", len(emails))
	return sb.String(), nil
}

// ======================== EmailSendTool ========================

type EmailSendTool struct {
	mgr *email.Manager
}

func NewEmailSendTool(mgr *email.Manager) *EmailSendTool {
	return &EmailSendTool{mgr: mgr}
}

func (t *EmailSendTool) Name() string { return "email_send" }

func (t *EmailSendTool) Description() string {
	return `发送邮件。

参数 (JSON 对象):
{
  "to": ["recipient@example.com"],    // 收件人列表（必填）
  "cc": ["cc@example.com"],           // 抄送（可选）
  "bcc": ["bcc@example.com"],         // 密送（可选）
  "subject": "邮件主题",              // 主题（必填）
  "body_text": "纯文本正文",          // 纯文本正文
  "body_html": "<h1>HTML正文</h1>",   // HTML正文（可选）
  "attachments": [                    // 附件（可选）
    {"file_path": "D:/path/to/file.pdf"}
  ]
}

至少需要 body_text 或 body_html 之一。返回发送结果。`
}

func (t *EmailSendTool) Call(ctx context.Context, input string) (string, error) {
	logging.L().Info("email_send_tool_called")

	if !t.mgr.IsEnabled() {
		logging.L().Warn("email_send_disabled")
		return "", fmt.Errorf("邮箱功能未启用，请先在设置中配置邮箱")
	}

	if err := t.mgr.SendEmailJSON(strings.TrimSpace(input)); err != nil {
		logging.L().Error("email_send_tool_failed", "error", err)
		return "", fmt.Errorf("邮件发送失败: %w", err)
	}

	logging.L().Info("email_send_tool_complete")
	return "邮件发送成功！", nil
}

// ======================== EmailGetMessageTool ========================

type EmailGetMessageTool struct {
	mgr     *email.Manager
	fileMgr *filesys.FileManager
}

func NewEmailGetMessageTool(mgr *email.Manager, fm *filesys.FileManager) *EmailGetMessageTool {
	return &EmailGetMessageTool{mgr: mgr, fileMgr: fm}
}

func (t *EmailGetMessageTool) Name() string { return "email_get_message" }

func (t *EmailGetMessageTool) Description() string {
	return `获取指定邮件的完整内容（包括正文和附件信息）。

参数 (JSON 对象):
{
  "uid": "123"            // 邮件UID（从 email_search 结果中获取）
}

返回邮件的完整正文（text/html）和附件列表。要查看附件内容，使用 email_get_attachment 工具。`
}

func (t *EmailGetMessageTool) Call(ctx context.Context, input string) (string, error) {
	logging.L().Info("email_get_message_tool_called")

	if !t.mgr.IsEnabled() {
		logging.L().Warn("email_get_message_disabled")
		return "", fmt.Errorf("邮箱功能未启用")
	}

	var params struct {
		UID string `json:"uid"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(input)), &params); err != nil {
		// Try simple UID string
		params.UID = strings.TrimSpace(input)
	}
	if params.UID == "" {
		logging.L().Warn("email_get_message_no_uid")
		return "", fmt.Errorf("请提供邮件UID: {\"uid\": \"123\"}")
	}

	logging.L().Info("email_get_message_searching", "uid", params.UID)

	// Direct UID lookup — O(1) single RETR instead of O(n) full inbox scan
	email, err := t.mgr.GetEmailByUID(params.UID)
	if err == nil && email != nil {
		return formatEmailMessage(email), nil
	}

	// Fallback: search (for IMAP or if direct POP3 lookup fails)
	logging.L().Info("email_get_message_fallback_search", "uid", params.UID)
	emails, err := t.mgr.SearchEmails(fmt.Sprintf(`{"max_results":100}`))
	if err != nil {
		logging.L().Error("email_get_message_search_failed", "error", err)
		return "", fmt.Errorf("获取邮件失败: %w", err)
	}

	for _, em := range emails {
		if em.UID == params.UID {
			return formatEmailMessage(&em), nil
		}
	}

	logging.L().Warn("email_get_message_not_found", "uid", params.UID)
	return "", fmt.Errorf("未找到 UID 为 %s 的邮件。请先用 email_search 搜索邮件获取 UID。", params.UID)
}

func formatEmailMessage(em *email.Email) string {
	var sb strings.Builder
	sb.WriteString("=== 邮件完整内容 ===\n")
	sb.WriteString(fmt.Sprintf("UID: %s\n", em.UID))
	sb.WriteString(fmt.Sprintf("Message-ID: %s\n", em.MessageID))
	sb.WriteString(fmt.Sprintf("日期: %s\n", em.Date.Format("2006-01-02 15:04:05")))
	sb.WriteString(fmt.Sprintf("发件人: %s\n", em.From))
	sb.WriteString(fmt.Sprintf("收件人: %s\n", strings.Join(em.To, ", ")))
	if len(em.CC) > 0 {
		sb.WriteString(fmt.Sprintf("抄送: %s\n", strings.Join(em.CC, ", ")))
	}
	sb.WriteString(fmt.Sprintf("主题: %s\n\n", em.Subject))

	if em.BodyText != "" {
		sb.WriteString("--- 纯文本正文 ---\n")
		sb.WriteString(em.BodyText)
		sb.WriteString("\n")
	}
	if em.BodyHTML != "" {
		sb.WriteString("--- HTML正文 ---\n")
		sb.WriteString(em.BodyHTML)
		sb.WriteString("\n")
	}

	if len(em.Attachments) > 0 {
		sb.WriteString("\n--- 附件列表 ---\n")
		for i, att := range em.Attachments {
			sb.WriteString(fmt.Sprintf("%d. %s (%s, %d bytes)\n",
				i+1, att.Filename, att.ContentType, att.Size))
		}
		sb.WriteString(prompts.MustRender("email_attachment_hint.template.md", map[string]string{
			"emailUID": em.UID,
		}))
	}

	logging.L().Info("email_get_message_complete",
		"uid", em.UID,
		"subject", em.Subject,
		"attachments", len(em.Attachments),
	)
	return sb.String()
}

// ======================== EmailGetAttachmentTool ========================

type EmailGetAttachmentTool struct {
	mgr     *email.Manager
	fileMgr *filesys.FileManager
}

func NewEmailGetAttachmentTool(mgr *email.Manager, fm *filesys.FileManager) *EmailGetAttachmentTool {
	return &EmailGetAttachmentTool{mgr: mgr, fileMgr: fm}
}

func (t *EmailGetAttachmentTool) Name() string { return "email_get_attachment" }

func (t *EmailGetAttachmentTool) Description() string {
	return `获取邮件附件内容并保存到临时文件。

参数 (JSON 对象):
{
  "email_uid": "123",           // 邮件UID
  "filename": "report.pdf"      // 附件文件名
}

附件会被保存到临时目录，返回文件的完整路径和内容摘要。
对于 .txt/.csv/.json 等文本文件，会显示内容预览。
对于 .pdf/.docx/.xlsx/.pptx 等，返回文件路径，可以用其他工具继续处理。`
}

func (t *EmailGetAttachmentTool) Call(ctx context.Context, input string) (string, error) {
	logging.L().Info("email_get_attachment_tool_called")

	if !t.mgr.IsEnabled() {
		logging.L().Warn("email_get_attachment_disabled")
		return "", fmt.Errorf("邮箱功能未启用")
	}

	var inputParams struct {
		EmailUID string `json:"email_uid"`
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(input)), &inputParams); err != nil {
		return "", fmt.Errorf("解析参数失败: %w", err)
	}

	// Batch fetch all attachments in ONE connection (avoid N×reconnect for N attachments)
	attachments, err := t.mgr.GetAllAttachments(inputParams.EmailUID)
	if err != nil {
		logging.L().Error("email_get_attachment_batch_failed", "error", err)
		// Fallback to single-attachment fetch
		data, contentType, err := t.mgr.GetAttachmentJSON(strings.TrimSpace(input))
		if err != nil {
			logging.L().Error("email_get_attachment_tool_failed", "error", err)
			return "", fmt.Errorf("获取附件失败: %w", err)
		}
		return saveAndPreviewAttachment(t.fileMgr, inputParams.Filename, data, contentType), nil
	}

	// Find the matching attachment from batch results
	for _, att := range attachments {
		if att.Filename == inputParams.Filename || strings.EqualFold(att.Filename, inputParams.Filename) {
			return saveAndPreviewAttachment(t.fileMgr, att.Filename, att.Data, att.ContentType), nil
		}
	}

	logging.L().Warn("email_get_attachment_not_in_batch",
		"requested", inputParams.Filename,
		"available", len(attachments),
	)
	return "", fmt.Errorf("附件 %s 未找到。可用附件: %v",
		inputParams.Filename, attachmentNames(attachments))
}

func saveAndPreviewAttachment(fileMgr *filesys.FileManager, filename string, data []byte, contentType string) string {
	// Save to temp file
	saveName := filename
	if saveName == "" {
		saveName = "attachment"
	}
	savePath := filepath.Join(fileMgr.TmpDir(), saveName)
	if fileMgr.FileExists(savePath) {
		ext := filepath.Ext(saveName)
		base := saveName[:len(saveName)-len(ext)]
		for i := 1; i < 100; i++ {
			altPath := filepath.Join(fileMgr.TmpDir(), fmt.Sprintf("%s_%d%s", base, i, ext))
			if !fileMgr.FileExists(altPath) {
				savePath = altPath
				break
			}
		}
	}
	if err := fileMgr.WriteFile(savePath, data, os.FileMode(0644)); err != nil {
		return fmt.Sprintf("保存附件失败: %v", err)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("附件已保存: %s\n", savePath))
	sb.WriteString(fmt.Sprintf("类型: %s\n", contentType))
	sb.WriteString(fmt.Sprintf("大小: %d bytes\n", len(data)))

	// Preview text files
	if isTextContent(contentType) || isTextFile(saveName) {
		preview := string(data)
		if len(preview) > 1000 {
			preview = preview[:1000] + "\n...(已截断，完整内容见文件)"
		}
		sb.WriteString(fmt.Sprintf("\n内容预览:\n%s\n", preview))
	}

	logging.L().Info("email_attachment_saved",
		"path", savePath,
		"size", len(data),
	)
	return sb.String()
}

func attachmentNames(attachments []email.ExtractedAttachment) []string {
	names := make([]string, len(attachments))
	for i, a := range attachments {
		names[i] = a.Filename
	}
	return names
}

// ======================== EmailGetAllAttachmentsTool ========================

type EmailGetAllAttachmentsTool struct {
	mgr     *email.Manager
	fileMgr *filesys.FileManager
}

func NewEmailGetAllAttachmentsTool(mgr *email.Manager, fm *filesys.FileManager) *EmailGetAllAttachmentsTool {
	return &EmailGetAllAttachmentsTool{mgr: mgr, fileMgr: fm}
}

func (t *EmailGetAllAttachmentsTool) Name() string { return "email_get_all_attachments" }

func (t *EmailGetAllAttachmentsTool) Description() string {
	return `一次性获取指定邮件的所有附件内容并保存到临时文件。
比逐个调用 email_get_attachment 快很多（只需一次服务器连接）。

参数 (JSON 对象):
{
  "email_uid": "123"    // 邮件UID
}

返回所有附件的保存路径、类型和大小。对于文本文件会显示内容预览。
之后可以使用 file_read 工具读取完整内容，或使用 file_parse 工具解析 docx/xlsx/pptx/pdf 文档。`
}

func (t *EmailGetAllAttachmentsTool) Call(ctx context.Context, input string) (string, error) {
	logging.L().Info("email_get_all_attachments_tool_called")

	if !t.mgr.IsEnabled() {
		logging.L().Warn("email_get_all_attachments_disabled")
		return "", fmt.Errorf("邮箱功能未启用")
	}

	var params struct {
		EmailUID string `json:"email_uid"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(input)), &params); err != nil {
		return "", fmt.Errorf("解析参数失败: %w", err)
	}

	attachments, err := t.mgr.GetAllAttachments(params.EmailUID)
	if err != nil {
		logging.L().Error("email_get_all_attachments_failed", "error", err)
		return "", fmt.Errorf("获取所有附件失败: %w", err)
	}

	if len(attachments) == 0 {
		return "该邮件没有附件。", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("邮件 %s 共 %d 个附件:\n\n", params.EmailUID, len(attachments)))

	for i, att := range attachments {
		// Save to temp file
		saveName := att.Filename
		if saveName == "" {
			saveName = fmt.Sprintf("attachment_%d", i+1)
		}
		savePath := filepath.Join(t.fileMgr.TmpDir(), saveName)
		if t.fileMgr.FileExists(savePath) {
			ext := filepath.Ext(saveName)
			base := saveName[:len(saveName)-len(ext)]
			for j := 1; j < 100; j++ {
				altPath := filepath.Join(t.fileMgr.TmpDir(), fmt.Sprintf("%s_%d%s", base, j, ext))
				if !t.fileMgr.FileExists(altPath) {
					savePath = altPath
					break
				}
			}
		}
		if err := t.fileMgr.WriteFile(savePath, att.Data, os.FileMode(0644)); err != nil {
			sb.WriteString(fmt.Sprintf("%d. %s - 保存失败: %v\n", i+1, att.Filename, err))
			continue
		}

		sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, att.Filename))
		sb.WriteString(fmt.Sprintf("   路径: %s\n", savePath))
		sb.WriteString(fmt.Sprintf("   类型: %s\n", att.ContentType))
		sb.WriteString(fmt.Sprintf("   大小: %d bytes\n", att.Size))

		// Preview text files
		if isTextContent(att.ContentType) || isTextFile(att.Filename) {
			preview := string(att.Data)
			if len(preview) > 500 {
				preview = preview[:500] + "\n...(已截断)"
			}
			sb.WriteString(fmt.Sprintf("   预览:\n%s\n", preview))
		}
		sb.WriteString("\n")
	}

	sb.WriteString(prompts.MustLoad("email_attachment_parse_hint.md"))

	logging.L().Info("email_get_all_attachments_complete", "count", len(attachments))
	return sb.String(), nil
}

// ======================== EmailListFoldersTool ========================

type EmailListFoldersTool struct {
	mgr *email.Manager
}

func NewEmailListFoldersTool(mgr *email.Manager) *EmailListFoldersTool {
	return &EmailListFoldersTool{mgr: mgr}
}

func (t *EmailListFoldersTool) Name() string { return "email_list_folders" }

func (t *EmailListFoldersTool) Description() string {
	return `列出邮箱中的所有文件夹（仅 IMAP 协议支持）。

无需参数，返回文件夹名称列表。`
}

func (t *EmailListFoldersTool) Call(ctx context.Context, input string) (string, error) {
	logging.L().Info("email_list_folders_tool_called")

	if !t.mgr.IsEnabled() {
		logging.L().Warn("email_list_folders_disabled")
		return "", fmt.Errorf("邮箱功能未启用")
	}

	folders, err := t.mgr.ListFolders()
	if err != nil {
		logging.L().Error("email_list_folders_tool_failed", "error", err)
		return "", fmt.Errorf("获取文件夹列表失败: %w", err)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("邮箱文件夹 (%d 个):\n", len(folders)))
	for _, f := range folders {
		sb.WriteString(fmt.Sprintf("  - %s", f.Name))
		if f.Total >= 0 {
			sb.WriteString(fmt.Sprintf(" (%d 封, %d 未读)", f.Total, f.Unread))
		}
		sb.WriteString("\n")
	}

	logging.L().Info("email_list_folders_tool_complete", "folders", len(folders))
	return sb.String(), nil
}

// ======================== Helpers ========================

func stripHTML(html string) string {
	var result strings.Builder
	inTag := false
	for _, ch := range html {
		if ch == '<' {
			inTag = true
			continue
		}
		if ch == '>' {
			inTag = false
			continue
		}
		if !inTag {
			result.WriteRune(ch)
		}
	}
	return strings.TrimSpace(result.String())
}

func isTextContent(contentType string) bool {
	return strings.HasPrefix(contentType, "text/") ||
		strings.Contains(contentType, "json") ||
		strings.Contains(contentType, "xml") ||
		strings.Contains(contentType, "javascript")
}

func isTextFile(filename string) bool {
	textExts := []string{".txt", ".csv", ".json", ".xml", ".yaml", ".yml", ".log", ".md", ".py", ".js", ".ts", ".go", ".java", ".c", ".cpp", ".h", ".html", ".css", ".sql"}
	lower := strings.ToLower(filename)
	for _, ext := range textExts {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}
