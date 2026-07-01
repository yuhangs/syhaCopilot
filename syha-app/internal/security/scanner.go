package security

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/syha/syha-app/internal/logging"
)

// RiskLevel classifies the risk of an operation.
type RiskLevel string

const (
	RiskLow      RiskLevel = "LOW"
	RiskMedium   RiskLevel = "MEDIUM"
	RiskHigh     RiskLevel = "HIGH"
	RiskCritical RiskLevel = "CRITICAL"
)

// Decision represents the security decision for a tool call.
type Decision string

const (
	DecisionAllow  Decision = "allowed"
	DecisionDeny   Decision = "denied"
	DecisionConfirm Decision = "confirm_required"
)

// Result encapsulates a security check result.
type Result struct {
	RiskLevel RiskLevel `json:"risk_level"`
	Decision  Decision  `json:"decision"`
	Reason    string    `json:"reason"`
}

// Scanner performs security scanning on tool calls.
type Scanner struct {
	commandBlacklist []*regexp.Regexp
	pathBlacklist    []string
	packageWhitelist []string
	riskOverrides    map[string]RiskLevel
	defaultRiskLevel RiskLevel
}

// NewScanner creates a security scanner with the given configuration.
func NewScanner(
	commandBlacklist []string,
	pathBlacklist []string,
	packageWhitelist []string,
	riskOverrides map[string]RiskLevel,
	defaultLevel RiskLevel,
) *Scanner {
	s := &Scanner{
		pathBlacklist:    pathBlacklist,
		packageWhitelist: packageWhitelist,
		riskOverrides:    riskOverrides,
		defaultRiskLevel: defaultLevel,
	}
	for _, pattern := range commandBlacklist {
		if re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(pattern)); err == nil {
			s.commandBlacklist = append(s.commandBlacklist, re)
		}
	}
	if s.defaultRiskLevel == "" {
		s.defaultRiskLevel = RiskMedium
	}
	return s
}

// ScanToolCall analyzes a tool call for security risks.
func (s *Scanner) ScanToolCall(toolName, toolInput, sessionID string) Result {
	// Check risk overrides first
	if override, ok := s.riskOverrides[toolName]; ok {
		level := override
		decision := s.levelToDecision(level)
		logging.L().Info("security_scan",
			"session_id", sessionID,
			"tool", toolName,
			"input", toolInput,
			"risk_level", string(level),
			"decision", string(decision),
			"reason", "risk override applied",
		)
		return Result{RiskLevel: level, Decision: decision, Reason: "risk override"}
	}

	level := s.assessRisk(toolName, toolInput)
	decision := s.levelToDecision(level)

	logging.L().Info("security_scan",
		"session_id", sessionID,
		"tool", toolName,
		"input", toolInput,
		"risk_level", string(level),
		"decision", string(decision),
		"reason", "automatic assessment",
	)

	return Result{RiskLevel: level, Decision: decision, Reason: "automatic assessment"}
}

func (s *Scanner) assessRisk(toolName, input string) RiskLevel {
	switch toolName {
	case "file_read", "file_list", "file_search":
		return RiskLow

	case "clipboard_read", "system_info", "process_list":
		return RiskLow

	case "file_write":
		return RiskHigh // Requires user confirmation for file modifications
	case "http_request", "clipboard_write":
		return RiskMedium

	case "shell_exec":
		return s.assessCommandRisk(input)

	case "file_delete":
		return s.assessDeleteRisk(input)

	case "code_exec":
		return s.assessCodeRisk(input)

	case "schedule_task":
		return RiskMedium

	// Browser automation tools
	case "browser_navigate", "browser_get_content", "browser_get_elements":
		return RiskLow
	case "browser_screenshot", "browser_scroll", "browser_wait":
		return RiskLow
	case "browser_click":
		return RiskMedium
	case "browser_type":
		return s.assessBrowserTypeRisk(input)
	case "browser_upload":
		return RiskMedium // File upload to browser — verify the file path is within workspace
	case "browser_exec_js":
		return RiskMedium
	case "browser_request_login":
		return RiskMedium

	default:
		return s.defaultRiskLevel
	}
}

// assessBrowserTypeRisk checks if the browser_type input targets sensitive fields.
func (s *Scanner) assessBrowserTypeRisk(input string) RiskLevel {
	lower := strings.ToLower(input)
	sensitivePatterns := []string{"password", "passwd", "credit", "card", "cvv", "ssn", "身份证"}
	for _, p := range sensitivePatterns {
		if strings.Contains(lower, p) {
			return RiskHigh
		}
	}
	return RiskMedium
}

func (s *Scanner) assessCommandRisk(cmd string) RiskLevel {
	cmdLower := strings.ToLower(cmd)

	// Check against blacklist
	for _, re := range s.commandBlacklist {
		if re.MatchString(cmd) {
			return RiskCritical
		}
	}

	// Detect destructive patterns
	destructivePatterns := []string{
		"rm -rf", "rm -r", "del /f", "del /s",
		"format ", "fdisk", "mkfs",
		"> /dev/", "dd if=",
		"chmod 777", "chown",
		"shutdown", "reboot", "init 0", "init 6",
	}
	for _, p := range destructivePatterns {
		if strings.Contains(cmdLower, p) {
			return RiskCritical
		}
	}

	// High risk patterns (excluding pip/npm install — those are handled by package management below)
	highRiskPatterns := []string{
		"kill", "pkill", "taskkill",
		"npm install -g",
		"chmod", "chown", "sudo",
		"systemctl", "service ",
		// File/directory deletion — any plain rm/del/rmdir/rd that didn't
		// already match destructive patterns should still require confirmation.
		"rm ", "del ", "rmdir ", "rd ",
	}
	for _, p := range highRiskPatterns {
		if strings.Contains(cmdLower, p) {
			return RiskHigh
		}
	}

	// Package management (checked AFTER highRiskPatterns so pip install goes through whitelist)
	if strings.Contains(cmdLower, "pip install") {
		return s.checkPackage(cmd)
	}

	if strings.Contains(cmdLower, "npm install") && !strings.Contains(cmdLower, "npm install -g") {
		return s.checkPackage(cmd)
	}

	return RiskMedium
}

func (s *Scanner) assessDeleteRisk(path string) RiskLevel {
	safe, err := s.SafePath(path)
	if err != nil {
		return RiskHigh
	}

	criticalPaths := []string{
		"/etc", "/boot", "/sys", "/proc", "/dev",
		"C:\\Windows", "C:\\Windows\\System32",
		"/System", "/Library",
	}
	lower := strings.ToLower(safe)
	for _, cp := range criticalPaths {
		if strings.HasPrefix(lower, strings.ToLower(cp)) {
			return RiskCritical
		}
	}
	return RiskHigh
}

func (s *Scanner) assessCodeRisk(code string) RiskLevel {
	codeLower := strings.ToLower(code)

	// Check for dangerous imports/functions
	dangerousPatterns := []string{
		"os.system", "subprocess.call", "subprocess.run",
		"eval(", "exec(",
		"__import__", "compile(",
		"require('child_process')",
		"process.exit",
	}
	for _, p := range dangerousPatterns {
		if strings.Contains(codeLower, p) {
			return RiskHigh
		}
	}

	// Check for file system modifications
	fsModPatterns := []string{
		"os.remove", "os.rmdir", "os.unlink",
		"shutil.rmtree", "shutil.move",
		"fs.unlinkSync", "fs.rmSync", "fs.rmdirSync",
	}
	for _, p := range fsModPatterns {
		if strings.Contains(codeLower, p) {
			return RiskHigh
		}
	}

	// Check for network calls
	networkPatterns := []string{
		"requests.post", "requests.get", "requests.put", "requests.delete",
		"urllib.request",
		"fetch(", "axios.",
	}
	for _, p := range networkPatterns {
		if strings.Contains(codeLower, p) {
			return RiskMedium
		}
	}

	return RiskMedium
}

func (s *Scanner) checkPackage(cmd string) RiskLevel {
	if len(s.packageWhitelist) == 0 {
		return RiskHigh
	}
	// Extract package name
	parts := strings.Fields(cmd)
	for i, p := range parts {
		if p == "install" && i+1 < len(parts) {
			pkg := strings.TrimSpace(parts[i+1])
			pkg = strings.TrimPrefix(pkg, "--")
			if s.isWhitelisted(pkg) {
				return RiskMedium
			}
			return RiskHigh
		}
	}
	return RiskHigh
}

func (s *Scanner) isWhitelisted(pkg string) bool {
	lower := strings.ToLower(pkg)
	for _, w := range s.packageWhitelist {
		if strings.ToLower(w) == lower {
			return true
		}
	}
	return false
}

func (s *Scanner) levelToDecision(level RiskLevel) Decision {
	switch level {
	case RiskLow, RiskMedium:
		return DecisionAllow
	case RiskHigh:
		return DecisionConfirm
	case RiskCritical:
		return DecisionDeny
	default:
		return DecisionAllow
	}
}

// SafePath checks if a path is on the blacklist.
func (s *Scanner) SafePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(abs)

	// Check blacklist
	lower := strings.ToLower(clean)
	for _, bp := range s.pathBlacklist {
		if strings.HasPrefix(lower, strings.ToLower(bp)) {
			return "", fmt.Errorf("path '%s' is in the blacklist (matches '%s')", clean, bp)
		}
	}
	return clean, nil
}
