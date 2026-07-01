package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/config"
)

// MCPToolDef represents a tool definition from an MCP server.
type MCPToolDef struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// Server wraps an MCP server connection.
type Server struct {
	Config    config.MCPServerConfig
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	mu        sync.Mutex
	tools     []MCPToolDef
	connected bool
}

// Client manages MCP server connections.
type Client struct {
	mu      sync.RWMutex
	servers map[string]*Server
}

// NewClient creates an MCP client configured for internal-only access.
// The client uses an HTTP transport with Proxy explicitly set to nil,
// ensuring MCP connections never route through a proxy server.
func NewClient() *Client {
	return &Client{
		servers: make(map[string]*Server),
	}
}

// internalHTTPClient returns an HTTP client that explicitly bypasses any proxy.
// Security: MCP servers must be internal services only.
var internalHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil, // explicitly disable proxy — MCP is internal-only
	},
	Timeout: 10 * time.Second,
}

// isPrivateAddress checks if the given URL points to an internal/private network address.
// Returns an error if the address is public (not allowed for MCP).
func isPrivateAddress(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("MCP 安全约束：无法解析服务地址 %s: %w", rawURL, err)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("MCP 安全约束：服务地址缺少主机名")
	}

	// Allow localhost
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return nil
	}

	// Try to parse as IP
	ip := net.ParseIP(host)
	if ip != nil {
		if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			return nil
		}
		return fmt.Errorf("MCP 安全约束：仅支持内网服务，服务地址 %s 是公网 IP", host)
	}

	// Domain name: allow .internal, .local, .lan suffixes
	hostLower := strings.ToLower(host)
	for _, suffix := range []string{".internal", ".local", ".lan", ".corp", ".intranet"} {
		if strings.HasSuffix(hostLower, suffix) {
			return nil
		}
	}

	// Look up the domain's IP to check if it resolves to private address
	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("MCP 安全约束：无法解析服务地址 %s: %w", host, err)
	}
	for _, ip := range ips {
		if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			return nil
		}
	}

	return fmt.Errorf("MCP 安全约束：仅支持内网服务，服务地址 %s 解析为公网 IP，已拒绝连接", host)
}

// Connect establishes a connection to an MCP server.
func (c *Client) Connect(cfg config.MCPServerConfig) (*Server, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if s, ok := c.servers[cfg.ServerID]; ok {
		return s, nil
	}

	srv := &Server{Config: cfg}

	switch cfg.Transport {
	case "stdio":
		if err := srv.connectStdio(); err != nil {
			return nil, fmt.Errorf("connect stdio: %w", err)
		}
	case "http":
		if err := srv.connectHTTP(); err != nil {
			return nil, fmt.Errorf("connect http: %w", err)
		}
	default:
		return nil, fmt.Errorf("unsupported transport: %s", cfg.Transport)
	}

	// Discover tools
	if err := srv.discoverTools(); err != nil {
		return nil, fmt.Errorf("discover tools: %w", err)
	}

	c.servers[cfg.ServerID] = srv
	return srv, nil
}

// Disconnect closes the connection to an MCP server.
func (c *Client) Disconnect(serverID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if srv, ok := c.servers[serverID]; ok {
		srv.disconnect()
		delete(c.servers, serverID)
	}
}

// DisconnectAll closes all MCP server connections.
func (c *Client) DisconnectAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, srv := range c.servers {
		srv.disconnect()
		delete(c.servers, id)
	}
}

// ListTools returns all tools from all connected MCP servers.
func (c *Client) ListTools() []tools.Tool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var allTools []tools.Tool
	for _, srv := range c.servers {
		for _, td := range srv.tools {
			allTools = append(allTools, NewToolAdapter(srv, td))
		}
	}
	return allTools
}

// ---- Server Connection ----

func (s *Server) connectStdio() error {
	s.cmd = exec.Command(s.Config.Command, s.Config.Args...)
	stdin, err := s.cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		return err
	}
	s.stdin = stdin
	s.stdout = stdout
	if err := s.cmd.Start(); err != nil {
		return fmt.Errorf("start MCP server: %w", err)
	}
	s.connected = true
	return nil
}

func (s *Server) connectHTTP() error {
	// Security: validate that MCP server is internal-only
	if err := isPrivateAddress(s.Config.URL); err != nil {
		return err
	}

	// Verify connectivity via a simple GET using internal-only client
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", s.Config.URL+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := internalHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("MCP server unreachable: %w", err)
	}
	resp.Body.Close()
	s.connected = true
	return nil
}

func (s *Server) disconnect() {
	if s.cmd != nil && s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	s.connected = false
}

// discoverTools fetches tool definitions from the MCP server.
func (s *Server) discoverTools() error {
	if s.Config.Transport == "stdio" {
		return s.discoverToolsStdio()
	}
	return s.discoverToolsHTTP()
}

func (s *Server) discoverToolsStdio() error {
	req := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      uuid.New().String(),
		"method":  "tools/list",
		"params":  map[string]interface{}{},
	}
	data, _ := json.Marshal(req)
	data = append(data, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.stdin.Write(data); err != nil {
		return fmt.Errorf("send request: %w", err)
	}
	reader := bufio.NewReader(s.stdout)
	line, err := reader.ReadString('\n')
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	var resp struct {
		Result struct {
			Tools []MCPToolDef `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}
	s.tools = resp.Result.Tools
	return nil
}

func (s *Server) discoverToolsHTTP() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	body := strings.NewReader(`{"jsonrpc":"2.0","id":"1","method":"tools/list","params":{}}`)
	req, err := http.NewRequestWithContext(ctx, "POST", s.Config.URL+"/mcp", body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := internalHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var r struct {
		Result struct {
			Tools []MCPToolDef `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}
	s.tools = r.Result.Tools
	return nil
}

// CallTool invokes a tool on the MCP server.
func (s *Server) CallTool(ctx context.Context, toolName, input string) (string, error) {
	if s.Config.Transport == "stdio" {
		return s.callToolStdio(ctx, toolName, input)
	}
	return s.callToolHTTP(ctx, toolName, input)
}

func (s *Server) callToolStdio(ctx context.Context, toolName, input string) (string, error) {
	req := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      uuid.New().String(),
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name":      toolName,
			"arguments": input,
		},
	}
	data, _ := json.Marshal(req)
	data = append(data, '\n')
	s.mu.Lock()
	if _, err := s.stdin.Write(data); err != nil {
		s.mu.Unlock()
		return "", err
	}
	reader := bufio.NewReader(s.stdout)
	line, err := reader.ReadString('\n')
	s.mu.Unlock()
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}
	if resp.Error.Message != "" {
		return "", fmt.Errorf("MCP error: %s", resp.Error.Message)
	}
	var texts []string
	for _, c := range resp.Result.Content {
		texts = append(texts, c.Text)
	}
	return strings.Join(texts, "\n"), nil
}

func (s *Server) callToolHTTP(ctx context.Context, toolName, input string) (string, error) {
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":"1","method":"tools/call","params":{"name":"%s","arguments":%s}}`,
		toolName, input)
	req, err := http.NewRequestWithContext(ctx, "POST", s.Config.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := internalHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var r struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}
	var texts []string
	for _, c := range r.Result.Content {
		texts = append(texts, c.Text)
	}
	return strings.Join(texts, "\n"), nil
}

// ---- Tool Adapter (MCP Tool -> langchaingo Tool) ----

// ToolAdapter wraps an MCP tool definition as a langchaingo Tool.
type ToolAdapter struct {
	server   *Server
	toolDef  MCPToolDef
}

// NewToolAdapter creates a langchaingo Tool adapter for an MCP tool.
func NewToolAdapter(server *Server, def MCPToolDef) tools.Tool {
	return &ToolAdapter{server: server, toolDef: def}
}

func (t *ToolAdapter) Name() string        { return t.toolDef.Name }
func (t *ToolAdapter) Description() string { return t.toolDef.Description }

func (t *ToolAdapter) Call(ctx context.Context, input string) (string, error) {
	return t.server.CallTool(ctx, t.toolDef.Name, input)
}

var _ tools.Tool = (*ToolAdapter)(nil)
