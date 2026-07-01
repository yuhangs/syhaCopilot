package email

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/syha/syha-app/internal/config"
	"github.com/syha/syha-app/internal/logging"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
)

// Manager handles email operations (IMAP/POP3 receive, SMTP send).
type Manager struct {
	mu      sync.Mutex
	cfg     *config.EmailConfig
	conn    net.Conn // current receive connection
	r       *bufio.Reader
	imapTag int // IMAP tag counter
}

// NewManager creates a new email manager.
func NewManager(cfg *config.EmailConfig) *Manager {
	logging.L().Info("email_manager_created",
		"enabled", cfg.Enabled,
		"protocol", cfg.Protocol,
	)
	return &Manager{cfg: cfg}
}

// UpdateConfig updates the email configuration.
func (m *Manager) UpdateConfig(cfg *config.EmailConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	logging.L().Info("email_config_updated",
		"enabled", cfg.Enabled,
		"protocol", cfg.Protocol,
		"receive_server", cfg.ReceiveServer,
		"receive_port", cfg.ReceivePort,
		"smtp_host", cfg.SMTPHost,
		"smtp_port", cfg.SMTPPort,
		"account", cfg.Account,
	)
	m.cfg = cfg
	m.disconnect()
}

// disconnect closes the current connection (must hold mu).
func (m *Manager) disconnect() {
	if m.conn != nil {
		m.conn.Close()
		m.conn = nil
		m.r = nil
		m.imapTag = 0
	}
}

// IsEnabled returns whether email is configured and enabled.
func (m *Manager) IsEnabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	enabled := m.cfg != nil && m.cfg.Enabled &&
		m.cfg.ReceiveServer != "" && m.cfg.SMTPHost != "" &&
		m.cfg.Account != "" && m.cfg.Password != ""
	logging.L().Debug("email_is_enabled_check", "result", enabled)
	return enabled
}

// TestConnection tests both receive and send connectivity.
func (m *Manager) TestConnection() *TestResult {
	logging.L().Info("email_test_connection_start")
	result := &TestResult{}

	cfg := m.cfg
	if cfg == nil || !cfg.Enabled {
		result.ReceiveMsg = "邮箱功能未启用"
		result.SendMsg = "邮箱功能未启用"
		logging.L().Warn("email_test_connection_skipped", "reason", "not_enabled")
		return result
	}

	logging.L().Info("email_test_connection_config",
		"protocol", cfg.Protocol,
		"receive_server", cfg.ReceiveServer,
		"receive_port", cfg.ReceivePort,
		"receive_tls", cfg.ReceiveTLS,
		"smtp_host", cfg.SMTPHost,
		"smtp_port", cfg.SMTPPort,
		"smtp_tls", cfg.SMTPTLS,
		"account", cfg.Account,
		"require_auth", cfg.RequireAuth,
	)

	if cfg.Protocol == "imap" {
		result.ReceiveOK, result.ReceiveMsg = m.testIMAP()
	} else {
		result.ReceiveOK, result.ReceiveMsg = m.testPOP3()
	}

	// Test send
	result.SendOK, result.SendMsg = m.testSMTP()

	result.Success = result.ReceiveOK && result.SendOK
	logging.L().Info("email_test_connection_result",
		"success", result.Success,
		"receive_ok", result.ReceiveOK,
		"send_ok", result.SendOK,
		"receive_msg", result.ReceiveMsg,
		"send_msg", result.SendMsg,
	)
	return result
}

// ======================== IMAP Client ========================

func (m *Manager) testIMAP() (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))
	logging.L().Info("imap_test_start", "addr", addr, "tls", cfg.ReceiveTLS)

	var conn net.Conn
	var err error

	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 15 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{
			InsecureSkipVerify: true,
		})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 15*time.Second)
	}
	if err != nil {
		logging.L().Error("imap_connect_failed", "addr", addr, "error", err)
		return false, fmt.Sprintf("IMAP 连接失败: %v", err)
	}
	defer conn.Close()

	r := bufio.NewReader(conn)
	// Read greeting
	line, err := r.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "* OK") {
		logging.L().Error("imap_greeting_failed", "line", strings.TrimSpace(line), "error", err)
		return false, fmt.Sprintf("IMAP 握手失败: %s", strings.TrimSpace(line))
	}
	logging.L().Debug("imap_greeting", "line", strings.TrimSpace(line))

	// LOGIN
	loginCmd := fmt.Sprintf("LOGIN %s %s", quoteIMAP(cfg.Account), quoteIMAP(cfg.Password))
	resp, err := m.imapCmdRaw(conn, r, 1, loginCmd)
	if err != nil {
		logging.L().Error("imap_login_error", "error", err)
		return false, fmt.Sprintf("IMAP 登录失败: %v", err)
	}
	if !strings.Contains(resp, "OK") {
		logging.L().Error("imap_auth_failed", "response", strings.TrimSpace(resp))
		return false, fmt.Sprintf("IMAP 认证失败: %s", strings.TrimSpace(resp))
	}
	logging.L().Info("imap_login_ok")

	// LIST to verify
	_, err = m.imapCmdRaw(conn, r, 2, `LIST "" "*"`)
	if err != nil {
		logging.L().Error("imap_list_failed", "error", err)
		return false, fmt.Sprintf("IMAP 列出文件夹失败: %v", err)
	}

	logging.L().Info("imap_test_success")
	return true, "IMAP 连接成功"
}

func (m *Manager) imapCmdRaw(conn net.Conn, r *bufio.Reader, tag int, cmd string) (string, error) {
	full := fmt.Sprintf("a%d %s\r\n", tag, cmd)
	logging.L().Debug("imap_cmd_send", "tag", tag, "cmd", cmd)
	if _, err := conn.Write([]byte(full)); err != nil {
		return "", err
	}

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(line, fmt.Sprintf("a%d ", tag)) {
			logging.L().Debug("imap_cmd_resp", "tag", tag, "resp", strings.TrimSpace(line))
			return line, nil
		}
		// Continue reading for multi-line responses
	}
}

func quoteIMAP(s string) string {
	if strings.Contains(s, `"`) || strings.Contains(s, `\`) || strings.Contains(s, " ") {
		return fmt.Sprintf(`"%s"`, strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`))
	}
	return s
}

// SearchIMAP searches emails using IMAP.
func (m *Manager) SearchIMAP(params *SearchParams) ([]Email, error) {
	m.mu.Lock()
	defer func() {
		m.disconnect()
		m.mu.Unlock()
	}()

	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))
	logging.L().Info("imap_search_start",
		"addr", addr,
		"folder", params.Folder,
		"max_results", params.MaxResults,
	)

	var conn net.Conn
	var err error
	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 30 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 30*time.Second)
	}
	if err != nil {
		logging.L().Error("imap_search_connect_failed", "addr", addr, "error", err)
		return nil, fmt.Errorf("IMAP 连接失败: %w", err)
	}
	m.conn = conn
	m.r = bufio.NewReader(conn)
	m.imapTag = 0

	// Read greeting
	if _, err := m.r.ReadString('\n'); err != nil {
		logging.L().Error("imap_search_greeting_failed", "error", err)
		return nil, fmt.Errorf("IMAP 握手失败: %w", err)
	}

	// LOGIN
	if _, err := m.imapCmd(fmt.Sprintf("LOGIN %s %s", quoteIMAP(cfg.Account), quoteIMAP(cfg.Password))); err != nil {
		logging.L().Error("imap_search_login_failed", "error", err)
		return nil, fmt.Errorf("IMAP 登录失败: %w", err)
	}

	// SELECT folder
	folder := params.Folder
	if folder == "" {
		folder = "INBOX"
	}
	if _, err := m.imapCmd(fmt.Sprintf("SELECT %s", quoteIMAP(folder))); err != nil {
		logging.L().Error("imap_select_folder_failed", "folder", folder, "error", err)
		return nil, fmt.Errorf("IMAP 选择文件夹 %s 失败: %w", folder, err)
	}

	// Build search criteria
	criteria := buildIMAPCriteria(params)
	if criteria == "" {
		criteria = "ALL"
	}
	logging.L().Debug("imap_search_criteria", "criteria", criteria)

	resp, err := m.imapCmd(fmt.Sprintf("SEARCH %s", criteria))
	if err != nil {
		logging.L().Error("imap_search_cmd_failed", "error", err)
		return nil, fmt.Errorf("IMAP 搜索失败: %w", err)
	}

	// Parse SEARCH results
	uids := parseIMAPSearch(resp)
	logging.L().Info("imap_search_uids_found", "count", len(uids))
	if len(uids) == 0 {
		return nil, nil
	}

	// Limit results
	maxResults := params.MaxResults
	if maxResults <= 0 {
		maxResults = cfg.MaxSearchResults
		if maxResults <= 0 {
			maxResults = 50
		}
	}
	// Take newest first (IMAP returns ascending, so take last N)
	if len(uids) > maxResults {
		uids = uids[len(uids)-maxResults:]
	}

	// Fetch emails
	var emails []Email
	for _, uid := range uids {
		email, err := m.fetchIMAPEmail(uid)
		if err != nil {
			logging.L().Warn("imap_fetch_error", "uid", uid, "error", err)
			continue
		}
		if email != nil {
			email.Folder = folder
			emails = append(emails, *email)
		}
	}

	logging.L().Info("imap_search_complete", "results", len(emails))
	return emails, nil
}

func (m *Manager) imapCmd(cmd string) (string, error) {
	m.imapTag++
	return m.imapCmdRaw(m.conn, m.r, m.imapTag, cmd)
}

func (m *Manager) fetchIMAPEmail(uid int) (*Email, error) {
	logging.L().Debug("imap_fetch_email", "uid", uid)
	// Fetch BODY[] and FLAGS
	cmd := fmt.Sprintf("UID FETCH %d (BODY[] FLAGS RFC822.SIZE INTERNALDATE BODY.PEEK[HEADER.FIELDS (Message-ID)])", uid)
	resp, err := m.imapCmd(cmd)
	if err != nil {
		return nil, err
	}

	// Read the full fetch response (multi-line)
	body, err := m.readIMAPLiteral()
	if err != nil {
		return nil, err
	}

	// Parse the raw MIME message
	msg, err := netmail.ReadMessage(strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("解析邮件失败: %w", err)
	}

	email := &Email{UID: strconv.Itoa(uid)}

	// Headers
	email.Subject = msg.Header.Get("Subject")
	if decoded, err := decodeMIMEString(email.Subject); err == nil {
		email.Subject = decoded
	}

	from, err := netmail.ParseAddress(msg.Header.Get("From"))
	if err == nil && from != nil {
		email.From = from.String()
	} else {
		email.From = msg.Header.Get("From")
	}

	email.To = parseAddressList(msg.Header, "To")
	email.CC = parseAddressList(msg.Header, "Cc")

	if d, err := netmail.ParseDate(msg.Header.Get("Date")); err == nil {
		email.Date = d
	}

	email.MessageID = msg.Header.Get("Message-ID")

	// Parse flags from response
	if strings.Contains(resp, `\Seen`) {
		email.Flags = append(email.Flags, `\Seen`)
	}

	// Parse body
	mediaType, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary != "" {
			mr := multipart.NewReader(msg.Body, boundary)
			m.parseMultipart(mr, email)
		}
	} else {
		bodyBytes, _ := io.ReadAll(msg.Body)
		transferEncoding := msg.Header.Get("Content-Transfer-Encoding")
		bodyBytes = decodeTransferEncoding(bodyBytes, transferEncoding)
		ct := msg.Header.Get("Content-Type")
		if strings.Contains(ct, "text/html") {
			email.BodyHTML = string(bodyBytes)
		} else {
			email.BodyText = string(bodyBytes)
		}
	}

	logging.L().Debug("imap_fetch_email_ok",
		"uid", uid,
		"subject", email.Subject,
		"has_attachments", len(email.Attachments),
	)
	return email, nil
}

func (m *Manager) readIMAPLiteral() (string, error) {
	// After FETCH command, the response contains literal {size} markers
	var result strings.Builder
	reading := false
	for {
		line, err := m.r.ReadString('\n')
		if err != nil {
			if reading {
				return result.String(), nil
			}
			return "", err
		}

		if strings.HasPrefix(line, fmt.Sprintf("a%d ", m.imapTag)) {
			return result.String(), nil
		}

		if !reading {
			// Look for literal marker {size}
			idx := strings.Index(line, "{")
			if idx >= 0 {
				endIdx := strings.Index(line[idx:], "}")
				if endIdx >= 0 {
					sizeStr := line[idx+1 : idx+endIdx]
					size, err := strconv.Atoi(sizeStr)
					if err == nil && size > 0 {
						reading = true
						// The rest of this line after } is part of the body
						rest := line[idx+endIdx+1:]
						result.WriteString(rest)
						continue
					}
				}
			}
		}

		if reading {
			result.WriteString(line)
		}
	}
}

func (m *Manager) parseMultipart(mr *multipart.Reader, email *Email) {
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}

		contentType := part.Header.Get("Content-Type")
		disposition, _, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		transferEncoding := part.Header.Get("Content-Transfer-Encoding")

		body, _ := io.ReadAll(part)
		body = decodeTransferEncoding(body, transferEncoding)

		if disposition == "attachment" || strings.Contains(contentType, "application/") {
			filename := decodePartFilename(part.Header)
			if filename == "" {
				filename = "attachment"
			}
			email.Attachments = append(email.Attachments, Attachment{
				Filename:    filename,
				ContentType: contentType,
				Size:        int64(len(body)),
			})
			continue
		}

		// Inline content
		if strings.Contains(contentType, "text/plain") && email.BodyText == "" {
			email.BodyText = string(body)
		} else if strings.Contains(contentType, "text/html") && email.BodyHTML == "" {
			email.BodyHTML = string(body)
		}
	}
}

// ======================== POP3 Client ========================

func (m *Manager) testPOP3() (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))
	logging.L().Info("pop3_test_start", "addr", addr, "tls", cfg.ReceiveTLS)

	var conn net.Conn
	var err error

	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 15 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 15*time.Second)
	}
	if err != nil {
		logging.L().Error("pop3_connect_failed", "addr", addr, "error", err)
		return false, fmt.Sprintf("POP3 连接失败: %v", err)
	}
	defer conn.Close()

	r := bufio.NewReader(conn)
	// Read greeting
	line, err := r.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "+OK") {
		logging.L().Error("pop3_greeting_failed", "line", strings.TrimSpace(line), "error", err)
		return false, fmt.Sprintf("POP3 握手失败: %s", strings.TrimSpace(line))
	}
	logging.L().Debug("pop3_greeting", "line", strings.TrimSpace(line))

	// USER
	userResp, err := pop3Cmd(conn, r, fmt.Sprintf("USER %s", cfg.Account))
	if err != nil {
		logging.L().Error("pop3_user_failed", "error", err)
		return false, fmt.Sprintf("POP3 USER 失败: %v", err)
	}
	logging.L().Debug("pop3_user_resp", "resp", strings.TrimSpace(userResp))

	// PASS
	passResp, err := pop3Cmd(conn, r, fmt.Sprintf("PASS %s", cfg.Password))
	if err != nil {
		logging.L().Error("pop3_pass_failed", "error", err)
		return false, fmt.Sprintf("POP3 密码错误: %v", err)
	}
	logging.L().Debug("pop3_pass_resp", "resp", strings.TrimSpace(passResp))

	if !strings.HasPrefix(passResp, "+OK") {
		logging.L().Error("pop3_auth_failed", "response", strings.TrimSpace(passResp))
		return false, fmt.Sprintf("POP3 认证失败: %s", strings.TrimSpace(passResp))
	}

	logging.L().Info("pop3_test_success")
	return true, "POP3 连接成功"
}

func pop3Cmd(conn net.Conn, r *bufio.Reader, cmd string) (string, error) {
	// Mask password in logs
	logCmd := cmd
	if strings.HasPrefix(cmd, "PASS ") {
		logCmd = "PASS ****"
	}
	logging.L().Debug("pop3_cmd_send", "cmd", logCmd)
	if _, err := conn.Write([]byte(cmd + "\r\n")); err != nil {
		return "", err
	}
	resp, err := r.ReadString('\n')
	if err != nil {
		return resp, err
	}
	logging.L().Debug("pop3_cmd_resp", "resp", strings.TrimSpace(resp))
	return resp, nil
}

func pop3CmdMulti(conn net.Conn, r *bufio.Reader, cmd string) ([]string, error) {
	logging.L().Debug("pop3_cmd_multi_send", "cmd", cmd)
	if _, err := conn.Write([]byte(cmd + "\r\n")); err != nil {
		return nil, err
	}
	// POP3 multi-line response format (RFC 1939):
	//   1. Status line: "+OK message follows\r\n" or "-ERR ...\r\n"
	//   2. Data lines (the actual content)
	//   3. Termination: ".\r\n"
	// The status line is POP3 protocol data, NOT part of the returned content.
	statusLine, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	statusLine = strings.TrimSpace(statusLine)
	if !strings.HasPrefix(statusLine, "+OK") {
		return nil, fmt.Errorf("POP3 命令失败: %s", statusLine)
	}
	var lines []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if line == ".\r\n" {
			break
		}
		lines = append(lines, line)
	}
	logging.L().Debug("pop3_cmd_multi_resp", "lines", len(lines))
	return lines, nil
}

// SearchPOP3 searches emails using POP3.
func (m *Manager) SearchPOP3(params *SearchParams) ([]Email, error) {
	m.mu.Lock()
	defer func() {
		m.disconnect()
		m.mu.Unlock()
	}()

	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))
	logging.L().Info("pop3_search_start",
		"addr", addr,
		"max_results", params.MaxResults,
	)

	var conn net.Conn
	var err error
	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 30 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 30*time.Second)
	}
	if err != nil {
		logging.L().Error("pop3_search_connect_failed", "addr", addr, "error", err)
		return nil, fmt.Errorf("POP3 连接失败: %w", err)
	}
	m.conn = conn
	m.r = bufio.NewReader(conn)

	// Greeting
	greet, err := m.r.ReadString('\n')
	if err != nil {
		logging.L().Error("pop3_search_greeting_failed", "error", err)
		return nil, fmt.Errorf("POP3 握手失败: %w", err)
	}
	logging.L().Debug("pop3_search_greeting", "line", strings.TrimSpace(greet))

	// Login
	if _, err := pop3Cmd(conn, m.r, fmt.Sprintf("USER %s", cfg.Account)); err != nil {
		logging.L().Error("pop3_search_user_failed", "error", err)
		return nil, fmt.Errorf("POP3 USER 失败: %w", err)
	}
	if _, err := pop3Cmd(conn, m.r, fmt.Sprintf("PASS %s", cfg.Password)); err != nil {
		logging.L().Error("pop3_search_pass_failed", "error", err)
		return nil, fmt.Errorf("POP3 密码错误: %w", err)
	}

	// STAT - get message count
	statResp, err := pop3Cmd(conn, m.r, "STAT")
	if err != nil {
		logging.L().Error("pop3_stat_failed", "error", err)
		return nil, fmt.Errorf("POP3 STAT 失败: %w", err)
	}
	parts := strings.Fields(statResp)
	if len(parts) < 3 {
		return nil, fmt.Errorf("POP3 STAT 解析失败")
	}
	total, _ := strconv.Atoi(parts[1])
	logging.L().Info("pop3_stat", "total", total)

	maxResults := params.MaxResults
	if maxResults <= 0 {
		maxResults = cfg.MaxSearchResults
		if maxResults <= 0 {
			maxResults = 50
		}
	}

	// Fetch emails (POP3: newer messages have higher indices).
	// Use TOP (header-only) when no body search is needed — avoids
	// downloading multi-MB attachments just for a list view.
	useHeadersOnly := params.BodyContains == ""
	if useHeadersOnly {
		logging.L().Debug("pop3_search_use_top", "reason", "no body filter")
	}
	var emails []Email
	startIdx := total - maxResults + 1
	if startIdx < 1 {
		startIdx = 1
	}

	topSupported := true
	for i := total; i >= startIdx; i-- {
		if len(emails) >= maxResults {
			break
		}
		var email *Email
		var err error
		if useHeadersOnly && topSupported {
			email, err = m.fetchPOP3Headers(conn, m.r, i)
			if err != nil && strings.Contains(err.Error(), "POP3 命令失败") {
				// TOP not supported by this server, fall back to full RETR
				logging.L().Info("pop3_top_not_supported", "falling_back_to_RETR")
				topSupported = false
				useHeadersOnly = false
				email, err = m.fetchPOP3Email(conn, m.r, i)
			}
		} else {
			email, err = m.fetchPOP3Email(conn, m.r, i)
		}
		if err != nil {
			logging.L().Warn("pop3_fetch_error", "index", i, "error", err)
			continue
		}
		if email == nil {
			continue
		}

		// Apply filters
		if !matchPOP3Email(email, params) {
			continue
		}
		emails = append(emails, *email)
	}

	logging.L().Info("pop3_search_complete", "total_inbox", total, "results", len(emails))
	return emails, nil
}

// GetEmailByUID directly fetches a single email by UID (POP3 message number)
// without doing a full inbox search. This is O(1) instead of O(n).
func (m *Manager) GetEmailByUID(uid string) (*Email, error) {
	m.mu.Lock()
	defer func() {
		m.disconnect()
		m.mu.Unlock()
	}()

	idx, err := strconv.Atoi(uid)
	if err != nil {
		return nil, fmt.Errorf("无效的邮件UID: %s", uid)
	}

	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))
	logging.L().Info("pop3_get_uid_start", "uid", uid, "addr", addr)

	var conn net.Conn
	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 30 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 30*time.Second)
	}
	if err != nil {
		return nil, fmt.Errorf("POP3 连接失败: %w", err)
	}
	m.conn = conn
	m.r = bufio.NewReader(conn)

	// Greeting
	greet, err := m.r.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("POP3 握手失败: %w", err)
	}
	logging.L().Debug("pop3_get_uid_greeting", "line", strings.TrimSpace(greet))

	// Login
	if _, err := pop3Cmd(conn, m.r, fmt.Sprintf("USER %s", cfg.Account)); err != nil {
		return nil, fmt.Errorf("POP3 USER 失败: %w", err)
	}
	if _, err := pop3Cmd(conn, m.r, fmt.Sprintf("PASS %s", cfg.Password)); err != nil {
		return nil, fmt.Errorf("POP3 密码错误: %w", err)
	}

	logging.L().Debug("pop3_get_uid_fetch", "index", idx)
	email, err := m.fetchPOP3Email(conn, m.r, idx)
	if err != nil {
		logging.L().Error("pop3_get_uid_fetch_failed", "index", idx, "error", err)
		return nil, err
	}
	logging.L().Info("pop3_get_uid_complete",
		"uid", uid,
		"subject", email.Subject,
	)
	return email, nil
}

// fetchPOP3Headers uses POP3 TOP n 0 to fetch only email headers (no body/attachments).
// This is ~10-100x faster than RETR for email listing.
// Returns an Email with only header fields populated (UID, Subject, From, To, CC, Date, Message-ID).
// BodyText/BodyHTML/Attachments are NOT populated — use fetchPOP3Email for full content.
func (m *Manager) fetchPOP3Headers(conn net.Conn, r *bufio.Reader, index int) (*Email, error) {
	logging.L().Debug("pop3_fetch_headers", "index", index)
	lines, err := pop3CmdMulti(conn, r, fmt.Sprintf("TOP %d 0", index))
	if err != nil {
		return nil, err
	}

	raw := strings.Join(lines, "")
	msg, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return nil, err
	}

	email := &Email{UID: strconv.Itoa(index)}

	email.Subject = msg.Header.Get("Subject")
	if decoded, err := decodeMIMEString(email.Subject); err == nil {
		email.Subject = decoded
	}

	email.From = parseFromHeader(msg.Header.Get("From"))
	email.To = parseAddressList(msg.Header, "To")
	email.CC = parseAddressList(msg.Header, "Cc")

	if d, err := netmail.ParseDate(msg.Header.Get("Date")); err == nil {
		email.Date = d
	}
	email.MessageID = msg.Header.Get("Message-ID")

	// Estimate attachment count from Content-Type header
	ct := msg.Header.Get("Content-Type")
	if strings.Contains(strings.ToLower(ct), "multipart/mixed") {
		// We can't enumerate actual attachments from headers alone,
		// but mark that this email likely has them
		email.Attachments = nil
	}

	logging.L().Debug("pop3_fetch_headers_ok",
		"index", index,
		"subject", email.Subject,
	)
	return email, nil
}

func (m *Manager) fetchPOP3Email(conn net.Conn, r *bufio.Reader, index int) (*Email, error) {
	logging.L().Debug("pop3_fetch_email", "index", index)
	lines, err := pop3CmdMulti(conn, r, fmt.Sprintf("RETR %d", index))
	if err != nil {
		return nil, err
	}

	raw := strings.Join(lines, "")
	msg, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return nil, err
	}

	email := &Email{UID: strconv.Itoa(index)}

	email.Subject = msg.Header.Get("Subject")
	if decoded, err := decodeMIMEString(email.Subject); err == nil {
		email.Subject = decoded
	}

	email.From = parseFromHeader(msg.Header.Get("From"))

	email.To = parseAddressList(msg.Header, "To")
	email.CC = parseAddressList(msg.Header, "Cc")

	if d, err := netmail.ParseDate(msg.Header.Get("Date")); err == nil {
		email.Date = d
	}
	email.MessageID = msg.Header.Get("Message-ID")

	// Parse body
	mediaType, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary != "" {
			mr := multipart.NewReader(msg.Body, boundary)
			m.parseMultipart(mr, email)
		}
	} else {
		bodyBytes, _ := io.ReadAll(msg.Body)
		transferEncoding := msg.Header.Get("Content-Transfer-Encoding")
		bodyBytes = decodeTransferEncoding(bodyBytes, transferEncoding)
		ct := msg.Header.Get("Content-Type")
		if strings.Contains(ct, "text/html") {
			email.BodyHTML = string(bodyBytes)
		} else {
			email.BodyText = string(bodyBytes)
		}
	}

	logging.L().Debug("pop3_fetch_email_ok",
		"index", index,
		"subject", email.Subject,
		"has_attachments", len(email.Attachments),
	)
	return email, nil
}

func matchPOP3Email(email *Email, params *SearchParams) bool {
	if params.From != "" && !strings.Contains(strings.ToLower(email.From), strings.ToLower(params.From)) {
		return false
	}
	if params.Subject != "" && !strings.Contains(strings.ToLower(email.Subject), strings.ToLower(params.Subject)) {
		return false
	}
	if params.BodyContains != "" && !strings.Contains(strings.ToLower(email.BodyText), strings.ToLower(params.BodyContains)) {
		return false
	}
	if !params.Since.IsZero() && email.Date.Before(params.Since) {
		return false
	}
	if !params.Before.IsZero() && email.Date.After(params.Before) {
		return false
	}
	return true
}

// ======================== SMTP Client ========================

// loginAuth implements LOGIN authentication for SMTP servers that don't support PLAIN.
type loginAuth struct {
	username, password string
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	// Some servers send "Username:" / "username:" / "USERNAME:", strip colon.
	cmd := strings.TrimRight(strings.TrimSpace(string(fromServer)), ":")
	switch strings.ToUpper(cmd) {
	case "USERNAME":
		return []byte(base64.StdEncoding.EncodeToString([]byte(a.username))), nil
	case "PASSWORD":
		return []byte(base64.StdEncoding.EncodeToString([]byte(a.password))), nil
	default:
		return nil, fmt.Errorf("unexpected server challenge: %q", string(fromServer))
	}
}

// smtpAuth tries LOGIN auth — our custom loginAuth does not check TLS, so it
// works on unencrypted connections that many corporate servers use.
// Go's smtp.Client.Auth() closes the connection on any auth failure, so we
// cannot retry a second method on the same connection.
//
// Important: the caller (testSMTP / SendEmail) wraps this error with its own
// "SMTP 认证失败:" prefix, so the returned error should be the raw server
// message only.
func (m *Manager) smtpAuth(client *smtp.Client, cfg *config.EmailConfig) error {
	if !cfg.RequireAuth {
		logging.L().Info("smtp_auth_skipped", "reason", "require_auth_disabled")
		return nil
	}

	logging.L().Info("smtp_auth_try_login")
	loginAuth := &loginAuth{username: cfg.Account, password: cfg.Password}
	if err := client.Auth(loginAuth); err == nil {
		logging.L().Info("smtp_auth_login_ok")
		return nil
	} else {
		logging.L().Error("smtp_auth_failed", "error", err)
		return err
	}
}

func (m *Manager) testSMTP() (bool, string) {
	cfg := m.cfg
	addr := net.JoinHostPort(cfg.SMTPHost, strconv.Itoa(cfg.SMTPPort))
	logging.L().Info("smtp_test_start",
		"addr", addr,
		"tls", cfg.SMTPTLS,
		"require_auth", cfg.RequireAuth,
	)

	d := &net.Dialer{Timeout: 15 * time.Second}

	// connectSMTP dials + creates SMTP client, returning both for cleanup.
	type connPair struct {
		conn   net.Conn
		client *smtp.Client
	}

	connectSMTP := func(tlsMode bool) (*connPair, error) {
		var c net.Conn
		var err error
		if tlsMode {
			c, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{
				InsecureSkipVerify: true,
				ServerName:         cfg.SMTPHost,
			})
		} else {
			c, err = d.Dial("tcp", addr)
		}
		if err != nil {
			return nil, fmt.Errorf("SMTP 连接失败: %w", err)
		}
		cl, err := smtp.NewClient(c, cfg.SMTPHost)
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("SMTP 客户端创建失败: %w", err)
		}
		return &connPair{conn: c, client: cl}, nil
	}

	cp, err := connectSMTP(cfg.SMTPTLS)
	if err != nil {
		logging.L().Error("smtp_connect_failed", "addr", addr, "error", err)
		return false, err.Error()
	}
	defer cp.client.Quit()
	defer cp.conn.Close()
	logging.L().Info("smtp_client_created")

	// STARTTLS if not using direct TLS — non-fatal on non-TLS ports
	if !cfg.SMTPTLS {
		if ok, _ := cp.client.Extension("STARTTLS"); ok {
			logging.L().Info("smtp_starttls_available")
			tlsCfg := &tls.Config{
				InsecureSkipVerify: true,
				ServerName:         cfg.SMTPHost,
			}
			if tlsErr := cp.client.StartTLS(tlsCfg); tlsErr != nil {
				logging.L().Warn("smtp_starttls_failed_fallback_plain",
					"error", tlsErr,
					"note", "STARTTLS failed, reconnecting plaintext",
				)
				// Tear down current broken connection.
				cp.client.Quit()
				cp.conn.Close()

				cp2, dialErr := connectSMTP(false)
				if dialErr != nil {
					logging.L().Error("smtp_reconnect_for_plain_failed", "error", dialErr)
					return false, dialErr.Error()
				}
				// Replace cleanup targets — old defers fire harmlessly on already-closed objects.
				cp = cp2
				defer cp.client.Quit()
				defer cp.conn.Close()
				logging.L().Info("smtp_plain_fallback_reconnected")
			} else {
				logging.L().Info("smtp_starttls_ok")
			}
		} else {
			logging.L().Info("smtp_starttls_not_available")
		}
	}

	// Log available extensions
	exts := make(map[string]string)
	for k, v := range extMap(cp.client) {
		exts[k] = v
	}
	logging.L().Info("smtp_extensions", "extensions", exts)

	// Auth
	if err := m.smtpAuth(cp.client, cfg); err != nil {
		logging.L().Error("smtp_auth_failed", "error", err)
		return false, fmt.Sprintf("SMTP 认证失败: %v", err)
	}

	logging.L().Info("smtp_test_success")
	return true, "SMTP 连接成功"
}

// extMap reads all known SMTP extensions (for logging).
func extMap(client *smtp.Client) map[string]string {
	result := make(map[string]string)
	for _, ext := range []string{"STARTTLS", "AUTH", "SIZE", "PIPELINING", "8BITMIME", "CHUNKING"} {
		ok, val := client.Extension(ext)
		if ok {
			result[ext] = val
		}
	}
	return result
}

// SendEmail sends an email via SMTP.
func (m *Manager) SendEmail(params *SendParams) error {
	cfg := m.cfg
	if cfg == nil || !cfg.Enabled {
		return fmt.Errorf("邮箱功能未启用")
	}

	logging.L().Info("smtp_send_start",
		"to", params.To,
		"subject", params.Subject,
		"has_attachments", len(params.Attachments),
	)

	addr := net.JoinHostPort(cfg.SMTPHost, strconv.Itoa(cfg.SMTPPort))
	d := &net.Dialer{Timeout: 30 * time.Second}

	type connPair struct {
		conn   net.Conn
		client *smtp.Client
	}

	connectSMTP := func(tlsMode bool) (*connPair, error) {
		var c net.Conn
		var err error
		if tlsMode {
			c, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{
				InsecureSkipVerify: true,
				ServerName:         cfg.SMTPHost,
			})
		} else {
			c, err = d.Dial("tcp", addr)
		}
		if err != nil {
			return nil, fmt.Errorf("SMTP 连接失败: %w", err)
		}
		cl, err := smtp.NewClient(c, cfg.SMTPHost)
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("SMTP 客户端创建失败: %w", err)
		}
		return &connPair{conn: c, client: cl}, nil
	}

	cp, err := connectSMTP(cfg.SMTPTLS)
	if err != nil {
		logging.L().Error("smtp_send_connect_failed", "addr", addr, "error", err)
		return err
	}
	defer cp.client.Quit()
	defer cp.conn.Close()

	if !cfg.SMTPTLS {
		if ok, _ := cp.client.Extension("STARTTLS"); ok {
			logging.L().Info("smtp_send_starttls_available")
			tlsCfg := &tls.Config{
				InsecureSkipVerify: true,
				ServerName:         cfg.SMTPHost,
			}
			if tlsErr := cp.client.StartTLS(tlsCfg); tlsErr != nil {
				logging.L().Warn("smtp_send_starttls_failed_fallback_plain",
					"error", tlsErr,
					"note", "STARTTLS failed, reconnecting plaintext for send",
				)
				// Tear down broken connection and reconnect plain.
				cp.client.Quit()
				cp.conn.Close()

				cp2, dialErr := connectSMTP(false)
				if dialErr != nil {
					logging.L().Error("smtp_send_reconnect_plain_failed", "error", dialErr)
					return dialErr
				}
				// Replace cleanup targets — old defers fire harmlessly.
				cp = cp2
				defer cp.client.Quit()
				defer cp.conn.Close()
				logging.L().Info("smtp_send_plain_fallback_reconnected")
			} else {
				logging.L().Info("smtp_send_starttls_ok")
			}
		} else {
			logging.L().Info("smtp_send_starttls_not_available")
		}
	}

	client := cp.client

	if err := m.smtpAuth(client, cfg); err != nil {
		return err
	}

	// Set from
	if err := client.Mail(cfg.Account); err != nil {
		logging.L().Error("smtp_mail_from_failed", "error", err)
		return fmt.Errorf("SMTP MAIL FROM 失败: %w", err)
	}

	// Set recipients
	for _, to := range params.To {
		if err := client.Rcpt(to); err != nil {
			logging.L().Error("smtp_rcpt_to_failed", "to", to, "error", err)
			return fmt.Errorf("SMTP RCPT TO %s 失败: %w", to, err)
		}
	}
	for _, cc := range params.CC {
		if err := client.Rcpt(cc); err != nil {
			logging.L().Error("smtp_rcpt_cc_failed", "cc", cc, "error", err)
			return fmt.Errorf("SMTP RCPT CC %s 失败: %w", cc, err)
		}
	}
	for _, bcc := range params.BCC {
		if err := client.Rcpt(bcc); err != nil {
			logging.L().Error("smtp_rcpt_bcc_failed", "bcc", bcc, "error", err)
			return fmt.Errorf("SMTP RCPT BCC %s 失败: %w", bcc, err)
		}
	}

	// Send body
	w, err := client.Data()
	if err != nil {
		logging.L().Error("smtp_data_failed", "error", err)
		return fmt.Errorf("SMTP DATA 失败: %w", err)
	}

	if err := m.writeSMTPBody(w, params); err != nil {
		w.Close()
		return err
	}

	if err := w.Close(); err != nil {
		logging.L().Error("smtp_data_close_failed", "error", err)
		return fmt.Errorf("SMTP 发送正文失败: %w", err)
	}

	logging.L().Info("smtp_send_success",
		"to", params.To,
		"subject", params.Subject,
	)
	return nil
}

func (m *Manager) writeSMTPBody(w io.Writer, params *SendParams) error {
	boundary := fmt.Sprintf("----=_Syha_%d", time.Now().UnixNano())

	// Headers
	fmt.Fprintf(w, "From: %s\r\n", m.cfg.Account)
	fmt.Fprintf(w, "To: %s\r\n", strings.Join(params.To, ", "))
	if len(params.CC) > 0 {
		fmt.Fprintf(w, "Cc: %s\r\n", strings.Join(params.CC, ", "))
	}
	fmt.Fprintf(w, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", params.Subject))
	fmt.Fprintf(w, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(w, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))

	hasAttachments := len(params.Attachments) > 0
	if hasAttachments || params.BodyHTML != "" {
		fmt.Fprintf(w, "Content-Type: multipart/mixed; boundary=\"%s\"\r\n", boundary)
	} else {
		fmt.Fprintf(w, "Content-Type: text/plain; charset=\"UTF-8\"\r\n")
	}
	fmt.Fprintf(w, "\r\n")

	if hasAttachments || params.BodyHTML != "" {
		altBoundary := fmt.Sprintf("----=_Alt_%d", time.Now().UnixNano())

		// Multipart/alternative for text+html
		fmt.Fprintf(w, "--%s\r\n", boundary)
		fmt.Fprintf(w, "Content-Type: multipart/alternative; boundary=\"%s\"\r\n", altBoundary)
		fmt.Fprintf(w, "\r\n")

		// Text part
		if params.BodyText != "" {
			fmt.Fprintf(w, "--%s\r\n", altBoundary)
			fmt.Fprintf(w, "Content-Type: text/plain; charset=\"UTF-8\"\r\n")
			fmt.Fprintf(w, "Content-Transfer-Encoding: base64\r\n")
			fmt.Fprintf(w, "\r\n")
			fmt.Fprintf(w, "%s\r\n", base64EncodeChunked(params.BodyText))
		}

		// HTML part
		if params.BodyHTML != "" {
			fmt.Fprintf(w, "--%s\r\n", altBoundary)
			fmt.Fprintf(w, "Content-Type: text/html; charset=\"UTF-8\"\r\n")
			fmt.Fprintf(w, "Content-Transfer-Encoding: base64\r\n")
			fmt.Fprintf(w, "\r\n")
			fmt.Fprintf(w, "%s\r\n", base64EncodeChunked(params.BodyHTML))
		}

		fmt.Fprintf(w, "--%s--\r\n", altBoundary)

		// Attachments
		for _, att := range params.Attachments {
			data, err := os.ReadFile(att.FilePath)
			if err != nil {
				logging.L().Warn("smtp_attach_read_fail", "path", att.FilePath, "error", err)
				continue
			}
			filename := att.Filename
			if filename == "" {
				filename = filepath.Base(att.FilePath)
			}
			contentType := mime.TypeByExtension(filepath.Ext(filename))
			if contentType == "" {
				contentType = "application/octet-stream"
			}

			fmt.Fprintf(w, "--%s\r\n", boundary)
			fmt.Fprintf(w, "Content-Type: %s; name=\"%s\"\r\n", contentType, filename)
			fmt.Fprintf(w, "Content-Disposition: attachment; filename=\"%s\"\r\n", filename)
			fmt.Fprintf(w, "Content-Transfer-Encoding: base64\r\n")
			fmt.Fprintf(w, "\r\n")
			fmt.Fprintf(w, "%s\r\n", base64EncodeChunkedBytes(data))
		}

		fmt.Fprintf(w, "--%s--\r\n", boundary)
	} else {
		// Plain text only
		fmt.Fprintf(w, "%s\r\n", params.BodyText)
	}

	return nil
}

// ======================== Folder listing (IMAP only) ========================

func (m *Manager) ListFolders() ([]FolderInfo, error) {
	cfg := m.cfg
	logging.L().Info("list_folders_start", "protocol", cfg.Protocol)

	if cfg.Protocol != "imap" {
		logging.L().Info("list_folders_pop3", "note", "POP3 has no folder concept, returning INBOX only")
		return []FolderInfo{{Name: "INBOX", Delimiter: "/", Total: -1, Unread: -1}}, nil
	}

	m.mu.Lock()
	defer func() {
		m.disconnect()
		m.mu.Unlock()
	}()

	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))
	var conn net.Conn
	var err error
	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 30 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 30*time.Second)
	}
	if err != nil {
		logging.L().Error("list_folders_connect_failed", "error", err)
		return nil, err
	}
	m.conn = conn
	m.r = bufio.NewReader(conn)
	m.imapTag = 0

	m.r.ReadString('\n') // greeting

	if _, err := m.imapCmd(fmt.Sprintf("LOGIN %s %s", quoteIMAP(cfg.Account), quoteIMAP(cfg.Password))); err != nil {
		logging.L().Error("list_folders_login_failed", "error", err)
		return nil, err
	}

	// LIST command
	resp, err := m.imapCmd(`LIST "" "*"`)
	if err != nil {
		logging.L().Error("list_folders_cmd_failed", "error", err)
		return nil, err
	}

	var folders []FolderInfo
	lines := strings.Split(resp, "\r\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "* LIST") {
			continue
		}
		// Parse: * LIST (\HasNoChildren) "/" "INBOX"
		parts := smartSplit(line)
		if len(parts) >= 5 {
			name := strings.Trim(parts[len(parts)-1], `"`)
			delim := strings.Trim(parts[len(parts)-2], `"`)
			folders = append(folders, FolderInfo{
				Name:      name,
				Delimiter: delim,
			})
		}
	}

	logging.L().Info("list_folders_complete", "count", len(folders))
	return folders, nil
}

// ======================== Attachment retrieval ========================

// GetAttachment retrieves the content of a specific attachment.
func (m *Manager) GetAttachment(emailUID, filename string) ([]byte, string, error) {
	logging.L().Info("get_attachment_start",
		"email_uid", emailUID,
		"filename", filename,
		"protocol", m.cfg.Protocol,
	)

	m.mu.Lock()
	defer func() {
		m.disconnect()
		m.mu.Unlock()
	}()

	cfg := m.cfg

	if cfg.Protocol == "imap" {
		return m.getAttachmentIMAP(emailUID, filename)
	}
	return m.getAttachmentPOP3(emailUID, filename)
}

func (m *Manager) getAttachmentIMAP(emailUID, filename string) ([]byte, string, error) {
	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))

	var conn net.Conn
	var err error
	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 30 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 30*time.Second)
	}
	if err != nil {
		logging.L().Error("imap_attach_connect_failed", "error", err)
		return nil, "", err
	}
	m.conn = conn
	m.r = bufio.NewReader(conn)
	m.imapTag = 0

	m.r.ReadString('\n')
	if _, err := m.imapCmd(fmt.Sprintf("LOGIN %s %s", quoteIMAP(cfg.Account), quoteIMAP(cfg.Password))); err != nil {
		logging.L().Error("imap_attach_login_failed", "error", err)
		return nil, "", err
	}
	if _, err := m.imapCmd("SELECT INBOX"); err != nil {
		logging.L().Error("imap_attach_select_failed", "error", err)
		return nil, "", err
	}

	uid, _ := strconv.Atoi(emailUID)
	cmd := fmt.Sprintf("UID FETCH %d BODY[]", uid)
	if _, err := m.imapCmd(cmd); err != nil {
		logging.L().Error("imap_attach_fetch_failed", "error", err)
		return nil, "", err
	}

	body, err := m.readIMAPLiteral()
	if err != nil {
		logging.L().Error("imap_attach_read_literal_failed", "error", err)
		return nil, "", err
	}

	msg, err := netmail.ReadMessage(strings.NewReader(body))
	if err != nil {
		return nil, "", err
	}

	mediaType, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "multipart/") {
		mr := multipart.NewReader(msg.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			fn := decodePartFilename(part.Header)
			if fn == filename || strings.EqualFold(fn, filename) {
				data, _ := io.ReadAll(part)
				contentType := part.Header.Get("Content-Type")
				transferEncoding := part.Header.Get("Content-Transfer-Encoding")
				logging.L().Info("imap_attachment_found",
					"filename", fn,
					"size", len(data),
					"content_type", contentType,
				)
				return decodeTransferEncoding(data, transferEncoding), contentType, nil
			}
		}
	}

	logging.L().Warn("imap_attachment_not_found", "filename", filename)
	return nil, "", fmt.Errorf("附件 %s 未找到", filename)
}

func (m *Manager) getAttachmentPOP3(emailUID, filename string) ([]byte, string, error) {
	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))

	var conn net.Conn
	var err error
	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 30 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 30*time.Second)
	}
	if err != nil {
		logging.L().Error("pop3_attach_connect_failed", "error", err)
		return nil, "", err
	}
	defer conn.Close()
	r := bufio.NewReader(conn)

	r.ReadString('\n')
	pop3Cmd(conn, r, fmt.Sprintf("USER %s", cfg.Account))
	pop3Cmd(conn, r, fmt.Sprintf("PASS %s", cfg.Password))

	uid, _ := strconv.Atoi(emailUID)
	lines, err := pop3CmdMulti(conn, r, fmt.Sprintf("RETR %d", uid))
	if err != nil {
		logging.L().Error("pop3_attach_retr_failed", "error", err)
		return nil, "", err
	}

	raw := strings.Join(lines, "")
	msg, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return nil, "", err
	}

	mediaType, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "multipart/") {
		mr := multipart.NewReader(msg.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			fn := decodePartFilename(part.Header)
			if fn == filename || strings.EqualFold(fn, filename) {
				data, _ := io.ReadAll(part)
				contentType := part.Header.Get("Content-Type")
				transferEncoding := part.Header.Get("Content-Transfer-Encoding")
				logging.L().Info("pop3_attachment_found",
					"filename", fn,
					"size", len(data),
					"content_type", contentType,
				)
				return decodeTransferEncoding(data, transferEncoding), contentType, nil
			}
		}
	}

	logging.L().Warn("pop3_attachment_not_found", "filename", filename)
	return nil, "", fmt.Errorf("附件 %s 未找到", filename)
}

// ======================== Helper Functions ========================

func buildIMAPCriteria(params *SearchParams) string {
	var parts []string

	if params.UnreadOnly {
		parts = append(parts, "UNSEEN")
	}

	if !params.Since.IsZero() {
		parts = append(parts, fmt.Sprintf("SINCE %s", params.Since.Format("02-Jan-2006")))
	}

	if !params.Before.IsZero() {
		parts = append(parts, fmt.Sprintf("BEFORE %s", params.Before.Format("02-Jan-2006")))
	}

	if params.From != "" {
		parts = append(parts, fmt.Sprintf("FROM %s", quoteIMAP(params.From)))
	}

	if params.Subject != "" {
		parts = append(parts, fmt.Sprintf("SUBJECT %s", quoteIMAP(params.Subject)))
	}

	if params.BodyContains != "" {
		parts = append(parts, fmt.Sprintf("BODY %s", quoteIMAP(params.BodyContains)))
	}

	if params.To != "" {
		parts = append(parts, fmt.Sprintf("TO %s", quoteIMAP(params.To)))
	}

	return strings.Join(parts, " ")
}

func parseIMAPSearch(resp string) []int {
	var uids []int
	// Look for "* SEARCH ..."
	idx := strings.Index(resp, "* SEARCH")
	if idx < 0 {
		return uids
	}

	rest := resp[idx+len("* SEARCH"):]
	// Find the end (next tag response)
	endIdx := strings.Index(rest, fmt.Sprintf("a"))
	if endIdx > 0 {
		rest = rest[:endIdx]
	}

	fields := strings.Fields(rest)
	for _, f := range fields {
		if uid, err := strconv.Atoi(f); err == nil {
			uids = append(uids, uid)
		}
	}
	return uids
}

func parseAddressList(hdr netmail.Header, key string) []string {
	val := hdr.Get(key)
	if val == "" {
		return nil
	}

	decoded, err := decodeMIMEString(val)
	if err == nil {
		val = decoded
	}

	addrs, err := netmail.ParseAddressList(val)
	if err != nil {
		return []string{val}
	}

	var result []string
	for _, a := range addrs {
		result = append(result, a.String())
	}
	return result
}

// parseFromHeader parses a From: header value, handling MIME-encoded Chinese
// display names (GBK/GB2312/UTF-8) that the default mime.WordDecoder can't handle.
// It first tries a WordDecoder with CJK charset support, then falls back to
// netmail.ParseAddress.
//
// decodeMIMEString decodes RFC 2047 MIME-encoded header values, with support
// for CJK charsets (GBK/GB2312/Big5) via a custom CharsetReader.
func decodeMIMEString(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	dec := newMIMEDecoder()
	return dec.DecodeHeader(s)
}

func parseFromHeader(raw string) string {
	if raw == "" {
		return raw
	}

	// Try MIME-aware WordDecoder first (handles GBK/GB2312/UTF-8 encoded words)
	dec := newMIMEDecoder()
	if decoded, err := dec.DecodeHeader(raw); err == nil && decoded != raw {
		// Successfully decoded MIME words; now parse the address to normalize
		if addr, err := netmail.ParseAddress(decoded); err == nil && addr != nil {
			return addr.String()
		}
		return decoded
	}

	// Fallback: try netmail.ParseAddress directly (handles UTF-8, ISO-8859-1)
	if addr, err := netmail.ParseAddress(raw); err == nil && addr != nil {
		return addr.String()
	}

	return raw
}

// newMIMEDecoder creates a mime.WordDecoder with support for common CJK charsets.
func newMIMEDecoder() *mime.WordDecoder {
	dec := new(mime.WordDecoder)
	dec.CharsetReader = charsetReader
	return dec
}

// charsetReader creates a reader that converts the specified charset to UTF-8.
// Handles GBK, GB2312, GB18030, Big5, and other common Chinese encodings
// using golang.org/x/text encoding packages.
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	norm := strings.ToLower(charset)
	switch norm {
	case "gbk", "gb2312", "gb18030", "hz-gb2312":
		data, err := io.ReadAll(input)
		if err != nil {
			return nil, err
		}
		decoded, err := decodeGBKWithXText(data)
		if err != nil {
			return nil, err
		}
		return strings.NewReader(decoded), nil
	case "big5":
		data, err := io.ReadAll(input)
		if err != nil {
			return nil, err
		}
		decoded, err := decodeBig5WithXText(data)
		if err != nil {
			return nil, err
		}
		return strings.NewReader(decoded), nil
	default:
		return nil, fmt.Errorf("unsupported charset: %s", charset)
	}
}

func decodeGBKWithXText(data []byte) (string, error) {
	decoder := simplifiedchinese.GBK.NewDecoder()
	reader := transform.NewReader(strings.NewReader(string(data)), decoder)
	decoded, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

func decodeBig5WithXText(data []byte) (string, error) {
	decoder := traditionalchinese.Big5.NewDecoder()
	reader := transform.NewReader(strings.NewReader(string(data)), decoder)
	decoded, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

// decodePartFilename extracts and decodes the filename from a MIME part's
// Content-Disposition header. It handles RFC 2047 MIME-encoded words (GBK, etc.).
// This ensures consistency between the displayed filename (from parseMultipart)
// and the lookup filename used in getAttachmentPOP3/IMAP.
func decodePartFilename(partHeader textproto.MIMEHeader) string {
	_, dispParams, _ := mime.ParseMediaType(partHeader.Get("Content-Disposition"))
	fn := dispParams["filename"]

	// mime.ParseMediaType doesn't decode RFC 2047 words in parameter values.
	// So fn may still be =?GBK?B?...?= encoded. Try to decode it.
	if fn != "" {
		if decoded, err := decodeMIMEString(fn); err == nil && decoded != fn {
			return decoded
		}
		return fn
	}

	// Fallback: decode the entire Content-Disposition header
	contentDisp := partHeader.Get("Content-Disposition")
	if decoded, err := decodeMIMEString(contentDisp); err == nil {
		if extracted := extractFilenameFromDisp(decoded); extracted != "" {
			return extracted
		}
	}
	return ""
}

func extractFilenameFromDisp(disp string) string {
	// Try to extract filename from Content-Disposition or Content-Type
	for _, prefix := range []string{`filename="`, `filename='`, `filename=`} {
		idx := strings.Index(disp, prefix)
		if idx < 0 {
			continue
		}
		start := idx + len(prefix)
		quote := byte('"')
		if prefix == `filename='` {
			quote = '\''
		} else if prefix == `filename=` {
			quote = ' '
		}
		var end int
		if quote == ' ' {
			end = strings.IndexAny(disp[start:], " \t;")
		} else {
			end = strings.IndexByte(disp[start:], quote)
		}
		if end < 0 {
			return disp[start:]
		}
		return disp[start : start+end]
	}
	return ""
}

func decodeTransferEncoding(data []byte, enc string) []byte {
	switch strings.ToLower(enc) {
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
		if err == nil {
			return decoded
		}
	case "quoted-printable":
		reader := quotedprintable.NewReader(strings.NewReader(string(data)))
		decoded, err := io.ReadAll(reader)
		if err == nil {
			return decoded
		}
	}
	return data
}

func base64EncodeChunked(s string) string {
	return base64EncodeChunkedBytes([]byte(s))
}

func base64EncodeChunkedBytes(data []byte) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	// Split into 76-character lines (RFC 2822)
	var lines []string
	for i := 0; i < len(encoded); i += 76 {
		end := i + 76
		if end > len(encoded) {
			end = len(encoded)
		}
		lines = append(lines, encoded[i:end])
	}
	return strings.Join(lines, "\r\n")
}

func smartSplit(line string) []string {
	var parts []string
	var current strings.Builder
	inQuote := false
	for _, ch := range line {
		switch {
		case ch == '"':
			inQuote = !inQuote
			current.WriteRune(ch)
		case ch == ' ' && !inQuote:
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
		default:
			current.WriteRune(ch)
		}
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}
	return parts
}

// ======================== JSON-based API for tools ========================

// SearchEmails searches emails based on JSON-encoded SearchParams.
func (m *Manager) SearchEmails(paramsJSON string) ([]Email, error) {
	var params SearchParams
	if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil {
		// Legacy: if not JSON, treat as a simple keyword search in body/subject
		params = SearchParams{
			BodyContains: paramsJSON,
			MaxResults:   m.cfg.MaxSearchResults,
		}
	}
	if params.MaxResults <= 0 {
		params.MaxResults = m.cfg.MaxSearchResults
		if params.MaxResults <= 0 {
			params.MaxResults = 50
		}
	}

	logging.L().Info("email_search_json",
		"protocol", m.cfg.Protocol,
		"params", params,
	)

	cfg := m.cfg
	var emails []Email
	var err error
	if cfg.Protocol == "imap" {
		emails, err = m.SearchIMAP(&params)
	} else {
		emails, err = m.SearchPOP3(&params)
	}

	if err != nil {
		logging.L().Error("email_search_failed", "error", err)
	} else {
		logging.L().Info("email_search_complete", "results", len(emails))
	}
	return emails, err
}

// SendEmailJSON sends an email based on JSON-encoded SendParams.
func (m *Manager) SendEmailJSON(paramsJSON string) error {
	var params SendParams
	if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil {
		logging.L().Error("email_send_parse_failed", "error", err)
		return fmt.Errorf("解析发送参数失败: %w", err)
	}

	logging.L().Info("email_send_json",
		"to", params.To,
		"subject", params.Subject,
		"cc", len(params.CC),
		"attachments", len(params.Attachments),
	)

	err := m.SendEmail(&params)
	if err != nil {
		logging.L().Error("email_send_failed", "error", err)
	} else {
		logging.L().Info("email_send_complete")
	}
	return err
}

// GetAttachmentJSON retrieves an attachment based on JSON input.
func (m *Manager) GetAttachmentJSON(inputJSON string) ([]byte, string, error) {
	var input struct {
		EmailUID string `json:"email_uid"`
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal([]byte(inputJSON), &input); err != nil {
		logging.L().Error("email_get_attachment_parse_failed", "error", err)
		return nil, "", fmt.Errorf("解析附件参数失败: %w", err)
	}

	logging.L().Info("email_get_attachment_json",
		"email_uid", input.EmailUID,
		"filename", input.Filename,
	)

	data, ct, err := m.GetAttachment(input.EmailUID, input.Filename)
	if err != nil {
		logging.L().Error("email_get_attachment_failed", "error", err)
	} else {
		logging.L().Info("email_get_attachment_complete",
			"size", len(data),
			"content_type", ct,
		)
	}
	return data, ct, err
}

// ExtractedAttachment holds the decoded content of a single email attachment.
type ExtractedAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	Data        []byte `json:"-"`
}

// GetAllAttachments fetches ALL attachments from one email in a single
// connection (POP3 RETR or IMAP FETCH) — avoids the N×reconnect overhead.
func (m *Manager) GetAllAttachments(emailUID string) ([]ExtractedAttachment, error) {
	logging.L().Info("get_all_attachments_start", "email_uid", emailUID, "protocol", m.cfg.Protocol)

	m.mu.Lock()
	defer func() {
		m.disconnect()
		m.mu.Unlock()
	}()

	if m.cfg.Protocol == "imap" {
		return m.getAllAttachmentsIMAP(emailUID)
	}
	return m.getAllAttachmentsPOP3(emailUID)
}

func (m *Manager) getAllAttachmentsPOP3(emailUID string) ([]ExtractedAttachment, error) {
	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))

	var conn net.Conn
	var err error
	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 30 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 30*time.Second)
	}
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	r := bufio.NewReader(conn)

	r.ReadString('\n')
	pop3Cmd(conn, r, fmt.Sprintf("USER %s", cfg.Account))
	pop3Cmd(conn, r, fmt.Sprintf("PASS %s", cfg.Password))

	uid, _ := strconv.Atoi(emailUID)
	lines, err := pop3CmdMulti(conn, r, fmt.Sprintf("RETR %d", uid))
	if err != nil {
		return nil, err
	}

	raw := strings.Join(lines, "")
	msg, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return nil, err
	}

	mediaType, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if !strings.HasPrefix(mediaType, "multipart/") {
		return nil, nil // no attachments
	}

	mr := multipart.NewReader(msg.Body, params["boundary"])
	var attachments []ExtractedAttachment
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		fn := decodePartFilename(part.Header)
		if fn == "" {
			continue
		}
		data, _ := io.ReadAll(part)
		ct := part.Header.Get("Content-Type")
		transferEncoding := part.Header.Get("Content-Transfer-Encoding")
		data = decodeTransferEncoding(data, transferEncoding)
		attachments = append(attachments, ExtractedAttachment{
			Filename:    fn,
			ContentType: ct,
			Size:        len(data),
			Data:        data,
		})
	}

	logging.L().Info("pop3_get_all_attachments_done", "uid", emailUID, "count", len(attachments))
	return attachments, nil
}

func (m *Manager) getAllAttachmentsIMAP(emailUID string) ([]ExtractedAttachment, error) {
	cfg := m.cfg
	addr := net.JoinHostPort(cfg.ReceiveServer, strconv.Itoa(cfg.ReceivePort))

	var conn net.Conn
	var err error
	if cfg.ReceiveTLS {
		d := &net.Dialer{Timeout: 30 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 30*time.Second)
	}
	if err != nil {
		return nil, err
	}
	m.conn = conn
	m.r = bufio.NewReader(conn)
	m.imapTag = 0

	m.r.ReadString('\n')
	if _, err := m.imapCmd(fmt.Sprintf("LOGIN %s %s", quoteIMAP(cfg.Account), quoteIMAP(cfg.Password))); err != nil {
		return nil, err
	}
	if _, err := m.imapCmd("SELECT INBOX"); err != nil {
		return nil, err
	}

	uid, _ := strconv.Atoi(emailUID)
	if _, err := m.imapCmd(fmt.Sprintf("UID FETCH %d BODY[]", uid)); err != nil {
		return nil, err
	}

	body, err := m.readIMAPLiteral()
	if err != nil {
		return nil, err
	}

	msg, err := netmail.ReadMessage(strings.NewReader(body))
	if err != nil {
		return nil, err
	}

	mediaType, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if !strings.HasPrefix(mediaType, "multipart/") {
		return nil, nil
	}

	mr := multipart.NewReader(msg.Body, params["boundary"])
	var attachments []ExtractedAttachment
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		fn := decodePartFilename(part.Header)
		if fn == "" {
			continue
		}
		data, _ := io.ReadAll(part)
		ct := part.Header.Get("Content-Type")
		transferEncoding := part.Header.Get("Content-Transfer-Encoding")
		data = decodeTransferEncoding(data, transferEncoding)
		attachments = append(attachments, ExtractedAttachment{
			Filename:    fn,
			ContentType: ct,
			Size:        len(data),
			Data:        data,
		})
	}

	logging.L().Info("imap_get_all_attachments_done", "uid", emailUID, "count", len(attachments))
	return attachments, nil
}

// Ensure loginAuth implements smtp.Auth
var _ smtp.Auth = (*loginAuth)(nil)
