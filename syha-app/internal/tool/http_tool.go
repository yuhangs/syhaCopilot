package tool

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tmc/langchaingo/tools"
)

// ---- HTTP Request Tool ----

type HTTPRequestTool struct {
	client    *http.Client // default client (optionally proxy-aware)
}

func NewHTTPRequestTool() *HTTPRequestTool {
	return &HTTPRequestTool{
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

// NewHTTPRequestToolWithClient creates an HTTP request tool with a custom client
// (e.g. proxy-aware). When proxyMgr is nil or proxy disabled, falls back to default.
func NewHTTPRequestToolWithClient(client *http.Client) *HTTPRequestTool {
	if client == nil {
		return NewHTTPRequestTool()
	}
	return &HTTPRequestTool{
		client: client,
	}
}

func (t *HTTPRequestTool) Name() string { return "http_request" }

func (t *HTTPRequestTool) Description() string {
	return `发送 HTTP 请求。
输入格式：包含 'method'、'url'、可选 'headers'（对象）和可选 'body' 的 JSON。
示例：{"method":"GET","url":"https://api.example.com/data"}
用于从 API 或 Web 资源获取数据。`
}

func (t *HTTPRequestTool) Call(ctx context.Context, input string) (string, error) {
	cleanInput := parseArg1(input)
	// Simple parsing: method and URL from the input
	parts := strings.SplitN(cleanInput, " ", 2)
	method := "GET"
	urlStr := ""
	if len(parts) >= 2 {
		method = strings.ToUpper(parts[0])
		urlStr = strings.TrimSpace(parts[1])
	} else {
		urlStr = strings.TrimSpace(parts[0])
	}
	if urlStr == "" {
		return "", fmt.Errorf("URL is required")
	}
	req, err := http.NewRequestWithContext(ctx, method, urlStr, nil)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("User-Agent", "syha/4.0")
	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // 1MB limit
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	return fmt.Sprintf("HTTP %d\n%s", resp.StatusCode, string(body)), nil
}

var _ tools.Tool = (*HTTPRequestTool)(nil)
