package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/syha/syha-app/internal/prompts"
)

// Config is the top-level application configuration.
type Config struct {
	// Models stores all user-defined model configurations (multiple models supported).
	// The agent uses the model identified by ActiveModelID.
	Models        []ModelConfig     `json:"models"`
	ActiveModelID string            `json:"active_model_id"` // ID of the currently active model
	Agent         AgentConfig       `json:"agent"`
	Security      SecurityConfig    `json:"security"`
	Execution     ExecutionConfig   `json:"execution"`
	UI            UIConfig          `json:"ui"`
	Proxy         ProxyConfig       `json:"proxy"`
	Email         EmailConfig       `json:"email"`
	MCPServers    []MCPServerConfig `json:"mcp_servers"`
}

// ModelConfig holds LLM provider settings.
type ModelConfig struct {
	ID          string  `json:"id"`           // unique model identifier, user-defined name
	Provider    string  `json:"provider"`     // "openai-compatible" | "enterprise" | "deepseek"
	Model       string  `json:"model"`
	BaseURL     string  `json:"base_url"`
	APIKey      string  `json:"api_key,omitempty"` // encrypted at rest
	Temperature float64 `json:"temperature"`
	MaxTokens   int     `json:"max_tokens"`
	UseProxy    bool    `json:"use_proxy"` // whether this model needs proxy

	// Enterprise gateway fields (valid when Provider == "enterprise")
	GatewayURL    string `json:"gateway_url"`              // gateway endpoint
	SecretKey     string `json:"secret_key,omitempty"`     // gateway auth secret
	GatewayModel  string `json:"gateway_model"`            // auto-detected model name (read-only in UI)
	P13Account    string `json:"p13_account"`              // P13 account
	P13Password   string `json:"p13_password,omitempty"`   // P13 password
	BizBranchCode string `json:"biz_branch_code"`          // institution code
}

// Enterprise gateway hardcoded constants.
const (
	EnterpriseBizSceneCode          = "YY_FW_ZNTKFPT"
	EnterpriseBizSceneOperationCode = "YY_FW_ZNTKFPT"
	EnterpriseMasterPassword        = "Iuseit_it001Iuseit_it001"
	EnterpriseDefaultGatewayURL     = "http://25.33.38.101:31004/gateway/largeModel"
	EnterpriseDefaultBranchCode     = "00000"
)

// ProxyConfig holds proxy server settings for external network access.
type ProxyConfig struct {
	Enabled       bool   `json:"enabled"`         // global proxy master switch
	URL           string `json:"url"`              // proxy address with protocol, e.g. http://proxy.example.com:8080
	Username      string `json:"username"`         // proxy auth username (optional)
	Password      string `json:"password"`         // proxy auth password (optional, should be encrypted at rest)
	NoProxy       string `json:"no_proxy"`         // comma-separated addresses that bypass proxy, e.g. "*.internal.com,10.0.0.0/8"
	PipMirrorURL  string `json:"pip_mirror_url"`   // pip index URL mirror, e.g. https://mirrors.tencent.com/pypi/simple/
	NpmRegistryURL string `json:"npm_registry_url"` // npm registry mirror, e.g. https://mirrors.tencent.com/npm/
}

// AgentConfig holds Agent behavior settings.
type AgentConfig struct {
	MaxIterations           int     `json:"max_iterations"`
	MaxTokensPerSession     int     `json:"max_tokens_per_session"`
	TimeoutSeconds          int     `json:"timeout_seconds"`
	RepetitionLimit         int     `json:"repetition_limit"`
	Temperature             float64 `json:"temperature"`
	SystemPrompt            string  `json:"system_prompt"`
	ReturnIntermediateSteps bool    `json:"return_intermediate_steps"`
	EnableMultiAgent        bool    `json:"enable_multi_agent"`
	// MaxReplanRounds limits how many times the orchestrator replans and
	// re-executes workers after a failed reflection. Default 0 = 3 (auto).
	// Set to 0 in config to use default; set to 1 to disable replanning.
	MaxReplanRounds int `json:"max_replan_rounds"`
	// MaxBrowserIterations limits tool-calling rounds in the browser fast path.
	// Default 0 = 8 (auto). Tasks that need more rounds fall through to normal agent.
	MaxBrowserIterations int `json:"max_browser_iterations"`
	// MaxEmailIterations limits tool-calling rounds in the email fast path.
	// Default 0 = 10 (auto).
	MaxEmailIterations int `json:"max_email_iterations"`
}

// SecurityConfig holds security and audit settings.
type SecurityConfig struct {
	EnableSecurityScan  bool              `json:"enable_security_scan"`
	DefaultRiskLevel    string            `json:"default_risk_level"`
	PathWhitelist       []string          `json:"path_whitelist"`
	PathBlacklist       []string          `json:"path_blacklist"`
	CommandBlacklist    []string          `json:"command_blacklist"`
	PackageWhitelist    []string          `json:"package_whitelist"`
	RiskOverrides       map[string]string `json:"risk_overrides"` // tool -> risk level
}

// ExecutionConfig holds code and command execution settings.
type ExecutionConfig struct {
	CmdTimeoutSeconds   int    `json:"cmd_timeout_seconds"`
	CodeTimeoutSeconds  int    `json:"code_timeout_seconds"`
	MaxOutputBytes      int64  `json:"max_output_bytes"`
	WorkDirBase         string `json:"work_dir_base"`
	MemoryLimitMB       int    `json:"memory_limit_mb"`
	PythonPath          string `json:"python_path,omitempty"`
	NodePath            string `json:"node_path,omitempty"`

	// Browser automation
	EnableBrowser     bool `json:"enable_browser"`     // Enable browser-based web operations
	BrowserHeadless   bool `json:"browser_headless"`   // Run Chromium in headless mode
	BrowserTimeout    int  `json:"browser_timeout"`    // Browser operation timeout (seconds)
	BrowserLoginTimeout int `json:"browser_login_timeout"` // Max wait for manual login (seconds)
}

// EmailConfig holds email (IMAP/POP3/SMTP) account settings.
type EmailConfig struct {
	Enabled          bool   `json:"enabled"`            // master switch
	Protocol         string `json:"protocol"`            // "imap" or "pop3"
	ReceiveServer    string `json:"receive_server"`      // IMAP/POP3 server address
	ReceivePort      int    `json:"receive_port"`        // IMAP: 993, POP3: 995
	ReceiveTLS       bool   `json:"receive_tls"`         // use TLS for receive
	SMTPHost         string `json:"smtp_host"`           // SMTP server address
	SMTPPort         int    `json:"smtp_port"`           // SMTP: 465 (SSL) or 587 (STARTTLS)
	SMTPTLS          bool   `json:"smtp_tls"`            // use TLS for SMTP
	Account          string `json:"account"`             // email address / login
	Password         string `json:"password,omitempty"`  // encrypted at rest
	RequireAuth      bool   `json:"require_auth"`        // require authentication (SMTP)
	RequireReceiveAuth bool `json:"require_receive_auth"` // require auth for receiving
	MaxSearchResults int    `json:"max_search_results"`  // max emails per search (default 50)

	// EmailTestPassed tracks whether the last email connection test succeeded.
	// Enterprise gateway models require email to be configured and tested
	// before they can be activated.
	EmailTestPassed  bool   `json:"email_test_passed,omitempty"`
}

// UIConfig holds UI customization settings.
type UIConfig struct {
	Theme           string `json:"theme"`
	FontSize        int    `json:"font_size"`
	SidebarWidth    int    `json:"sidebar_width"`
	PanelWidth      int    `json:"panel_width"`
	CodeLineWrap    bool   `json:"code_line_wrap"`
	ShowTokenCount  bool   `json:"show_token_count"`
}

// MCPServerConfig defines an MCP server connection.
type MCPServerConfig struct {
	ServerID   string   `json:"server_id"`
	ServerName string   `json:"server_name"`
	Transport  string   `json:"transport"` // stdio / http
	Command    string   `json:"command,omitempty"`
	Args       []string `json:"args,omitempty"`
	URL        string   `json:"url,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	AutoStart  bool     `json:"auto_start"`
	Enabled    bool     `json:"enabled"`
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() *Config {
	defaultModel := ModelConfig{
		ID:            "default-deepseek",
		Provider:      "deepseek",
		Model:         "deepseek-chat",
		BaseURL:       "https://api.deepseek.com/v1",
		Temperature:   0.7,
		MaxTokens:     4096,
		GatewayURL:    EnterpriseDefaultGatewayURL,
		BizBranchCode: EnterpriseDefaultBranchCode,
		P13Password:   "", // user must input their own P13 password; master password used by gateway internally
	}
	return &Config{
		Models:        []ModelConfig{defaultModel},
		ActiveModelID: defaultModel.ID,
		Agent: AgentConfig{
			MaxIterations:           20,
			MaxTokensPerSession:     200000,
			TimeoutSeconds:          600,
			RepetitionLimit:         3,
			Temperature:             0.7,
			SystemPrompt:            defaultSystemPrompt(),
			ReturnIntermediateSteps: true,
			EnableMultiAgent:        true,
			MaxReplanRounds:         3,
		},
		Security: SecurityConfig{
			EnableSecurityScan: true,
			DefaultRiskLevel:   "MEDIUM",
			PathBlacklist:      []string{"C:\\Windows\\System32", "/etc", "/boot", "/sys"},
			CommandBlacklist:   []string{"format", "fdisk", "mkfs", "dd if=", "> /dev/sda"},
			PackageWhitelist:   []string{"requests", "pandas", "numpy", "matplotlib", "openpyxl", "python-pptx", "Pillow"},
		},
		Execution: ExecutionConfig{
			CmdTimeoutSeconds:   60,
			CodeTimeoutSeconds:  30,
			MaxOutputBytes:      1 << 20, // 1MB
			MemoryLimitMB:       512,
			EnableBrowser:       false, // disabled by default; user enables in settings
			BrowserHeadless:     false,
			BrowserTimeout:      30,
			BrowserLoginTimeout: 300,
		},
		UI: UIConfig{
			Theme:          "light",
			FontSize:       14,
			SidebarWidth:   260,
			PanelWidth:     320,
			CodeLineWrap:   false,
			ShowTokenCount: true,
		},
		Proxy: ProxyConfig{
			Enabled:  false,
			URL:      "",
			Username: "",
			Password: "",
			NoProxy:  "localhost,127.0.0.1,10.0.0.0/8,172.16.0.0/12,*.internal",
		},
		Email: EmailConfig{
			Enabled:           false,
			Protocol:          "pop3",
			ReceiveServer:     "cpicmail.cpic.com.cn",
			ReceivePort:       110,
			ReceiveTLS:        false,
			SMTPPort:          25,
			SMTPTLS:           false,
			RequireAuth:       true,
			RequireReceiveAuth: true,
			MaxSearchResults:  50,
		},
	}
}

// Load reads and parses a config JSON file.
// Supports backward compatibility: if the loaded config has a single "model" field
// (old format), it is automatically migrated to the "models" array format.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// First try new format (models array)
	cfg := DefaultConfig()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, err
	}

	// Backward compatibility: if no models were loaded but old "model" field exists,
	// migrate it automatically.
	if len(cfg.Models) == 0 {
		var legacy struct {
			Model ModelConfig `json:"model"`
		}
		if err := json.Unmarshal(data, &legacy); err == nil && legacy.Model.Provider != "" {
			legacy.Model.ID = "default-model"
			cfg.Models = []ModelConfig{legacy.Model}
			cfg.ActiveModelID = legacy.Model.ID
		}
	}

	// Ensure ActiveModelID is set
	if cfg.ActiveModelID == "" && len(cfg.Models) > 0 {
		cfg.ActiveModelID = cfg.Models[0].ID
	}

	// Ensure all models have IDs
	for i := range cfg.Models {
		if cfg.Models[i].ID == "" {
			cfg.Models[i].ID = fmt.Sprintf("model-%d", i+1)
		}
	}

	return cfg, nil
}

// GetActiveModel returns a pointer to the currently active ModelConfig.
// Returns nil if no models are configured.
func (c *Config) GetActiveModel() *ModelConfig {
	for i := range c.Models {
		if c.Models[i].ID == c.ActiveModelID {
			return &c.Models[i]
		}
	}
	// Fallback: return first model if active not found
	if len(c.Models) > 0 {
		return &c.Models[0]
	}
	return nil
}

// FindModelByID returns the model with the given ID, or nil if not found.
func (c *Config) FindModelByID(id string) *ModelConfig {
	for i := range c.Models {
		if c.Models[i].ID == id {
			return &c.Models[i]
		}
	}
	return nil
}

// AddModel appends a new model configuration and returns its index.
func (c *Config) AddModel(m ModelConfig) {
	c.Models = append(c.Models, m)
}

// RemoveModel removes a model by ID. Returns false if the model was not found
// or if it is the last remaining model.
func (c *Config) RemoveModel(id string) bool {
	if len(c.Models) <= 1 {
		return false // must keep at least one model
	}
	for i, m := range c.Models {
		if m.ID == id {
			c.Models = append(c.Models[:i], c.Models[i+1:]...)
			// If we removed the active model, switch to the first available
			if c.ActiveModelID == id {
				c.ActiveModelID = c.Models[0].ID
			}
			return true
		}
	}
	return false
}

// SetActiveModel sets the active model by ID. Returns false if the model was not found.
func (c *Config) SetActiveModel(id string) bool {
	for _, m := range c.Models {
		if m.ID == id {
			c.ActiveModelID = id
			return true
		}
	}
	return false
}

// Save writes the config to a JSON file.
func (c *Config) Save(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

// MCPConfigPath returns the path to the MCP servers config file.
func MCPConfigPath(dataRoot string) string {
	return filepath.Join(dataRoot, "config", "mcp_servers.json")
}

// LoadMCPServers loads MCP server configurations.
func LoadMCPServers(path string) ([]MCPServerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []MCPServerConfig{}, nil
		}
		return nil, err
	}
	var servers []MCPServerConfig
	if err := json.Unmarshal(data, &servers); err != nil {
		return nil, err
	}
	return servers, nil
}

// DefaultSystemPrompt returns the factory-default system prompt.
// Exported so the frontend can retrieve the original for one-click reset.
func DefaultSystemPrompt() string {
	return defaultSystemPrompt()
}

// defaultSystemPrompt returns the built-in system prompt that instructs the
// agent on its role, tool usage discipline, and when to produce a final answer.
func defaultSystemPrompt() string {
	return prompts.MustLoad("system_default.md")
}

// SaveMCPServers saves MCP server configurations.
func SaveMCPServers(path string, servers []MCPServerConfig) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(servers, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
