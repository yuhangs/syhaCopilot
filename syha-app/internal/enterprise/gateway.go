package enterprise

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/syha/syha-app/internal/config"
	"github.com/syha/syha-app/internal/logging"
)

// GatewayRoundTripper is an http.RoundTripper that transforms OpenAI-compatible
// HTTP requests into the enterprise gateway format and unwraps responses.
type GatewayRoundTripper struct {
	GatewayURL    string
	SecretKey     string
	GatewayModel  string
	BizBranchCode string
	Inner         http.RoundTripper
}

// gatewayTransport is a shared http.RoundTripper with TLS verification skipped
// for internal enterprise gateways (self-signed or internal CA certs).
// Uses reasonable timeouts and keep-alive settings for internal network stability.
var gatewayTransport = &http.Transport{
	TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
	DialContext:          (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:  10 * time.Second,
	ResponseHeaderTimeout: 120 * time.Second,
	IdleConnTimeout:      90 * time.Second,
	MaxIdleConns:         10,
	MaxIdleConnsPerHost:  5,
}

// NewGatewayRoundTripper creates a round tripper with defaults.
func NewGatewayRoundTripper(gatewayURL, secretKey, gatewayModel, bizBranchCode string) *GatewayRoundTripper {
	return &GatewayRoundTripper{
		GatewayURL:    gatewayURL,
		SecretKey:     secretKey,
		GatewayModel:  gatewayModel,
		BizBranchCode: bizBranchCode,
		Inner:         gatewayTransport,
	}
}

// RoundTrip intercepts an HTTP request, transforms it to gateway format,
// sends it, and unwraps the gateway response back to OpenAI format.
func (t *GatewayRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	logging.L().Info("gateway_roundtrip_start",
		"original_url", req.URL.String(),
		"original_method", req.Method,
		"gateway_url", t.GatewayURL,
		"model", t.GatewayModel,
		"branch_code", t.BizBranchCode,
		"has_inner_transport", t.Inner != nil,
	)

	// Read original body
	originalBody, err := io.ReadAll(req.Body)
	if err != nil {
		logging.L().Error("gateway_roundtrip_read_body_failed", "error", err)
		return nil, fmt.Errorf("read request body: %w", err)
	}
	req.Body.Close()

	logging.L().Info("gateway_roundtrip_original_body",
		"body_len", len(originalBody),
		"body_preview", string(originalBody[:min(len(originalBody), 500)]),
	)

	isStream := strings.Contains(string(originalBody), `"stream":true`)
	logging.L().Info("gateway_roundtrip_parsed", "is_stream", isStream)

	// 1. Transform request: OpenAI JSON → Gateway JSON
	wrappedBody, err := t.wrapRequest(originalBody)
	if err != nil {
		logging.L().Error("gateway_roundtrip_wrap_failed", "error", err)
		return nil, fmt.Errorf("wrap request: %w", err)
	}

	logging.L().Info("gateway_roundtrip_wrapped_body",
		"wrapped_len", len(wrappedBody),
		"wrapped_preview", string(wrappedBody[:min(len(wrappedBody), 1000)]),
	)

	// 2. Build new request to gateway
	gatewayReq, err := http.NewRequestWithContext(req.Context(), "POST", t.GatewayURL, bytes.NewReader(wrappedBody))
	if err != nil {
		logging.L().Error("gateway_roundtrip_create_req_failed", "error", err)
		return nil, fmt.Errorf("create gateway request: %w", err)
	}
	gatewayReq.Header.Set("Content-Type", "application/json")
	gatewayReq.Header.Set("secretKey", t.SecretKey)
	gatewayReq.Header.Set("Accept", req.Header.Get("Accept"))

	logging.L().Info("gateway_roundtrip_sending",
		"target_url", t.GatewayURL,
		"content_type", "application/json",
		"secret_key_len", len(t.SecretKey),
	)

	// 3. Send to gateway
	resp, err := t.Inner.RoundTrip(gatewayReq)
	if err != nil {
		logging.L().Error("gateway_roundtrip_send_failed",
			"target_url", t.GatewayURL,
			"error", err,
			"error_type", fmt.Sprintf("%T", err),
			"wrapped_body", string(wrappedBody[:min(len(wrappedBody), 2000)]),
		)
		return nil, fmt.Errorf("gateway request: %w", err)
	}

	logging.L().Info("gateway_roundtrip_response",
		"status", resp.StatusCode,
		"status_text", resp.Status,
		"is_stream", isStream,
	)

	// 4. Transform response: Gateway JSON → OpenAI JSON
	if isStream {
		return t.unwrapStreamResponse(resp)
	}
	return t.unwrapResponse(resp)
}

// gatewayRequest is the outer envelope for gateway API calls.
type gatewayRequest struct {
	BizParam        gateWayBizParam  `json:"bizParam"`
	DataForAbility  json.RawMessage  `json:"dataForAbility"`
}

type gateWayBizParam struct {
	BizSceneCode          string `json:"bizSceneCode"`
	BizSceneOperationCode string `json:"bizSceneOperationCode"`
	BizBranchCode         string `json:"bizBranchCode"`
}

// gatewayResponse is the outer envelope the gateway wraps around the actual LLM response.
type gatewayResponse struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// gatewaySSEPayload is the JSON payload inside each SSE data: frame.
type gatewaySSEPayload struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func generateBizNo() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("syha_%s_%s", time.Now().Format("20060102150405"), hex.EncodeToString(b))
}

// wrapRequest transforms an OpenAI chat completions request body into the
// enterprise gateway format.
func (t *GatewayRoundTripper) wrapRequest(openaiBody []byte) ([]byte, error) {
	logging.L().Info("gateway_wrap_request_start",
		"model", t.GatewayModel,
		"branch", t.BizBranchCode,
		"input_len", len(openaiBody),
		"input_preview", string(openaiBody[:min(len(openaiBody), 300)]),
	)

	// Parse the inner OpenAI request to inject model if missing
	var inner map[string]interface{}
	if err := json.Unmarshal(openaiBody, &inner); err != nil {
		// If not valid JSON, use as-is inside dataForAbility
		logging.L().Warn("gateway_wrap_request_invalid_json", "error", err, "body", string(openaiBody))
		inner = map[string]interface{}{"raw": string(openaiBody)}
	}

	// Collect existing keys for debugging
	existingKeys := make([]string, 0, len(inner))
	for k := range inner {
		existingKeys = append(existingKeys, k)
	}
	logging.L().Info("gateway_wrap_request_inner_keys", "keys", existingKeys)

	// XLSX doc "太科大模型统一接口v1" does NOT list "model" as a request parameter.
	// The gateway resolves the model from secretKey. Passing "model" may cause the
	// server to reject the request (connection reset observed).
	delete(inner, "model")

	// Generate bizNo
	bizNo := generateBizNo()
	inner["bizNo"] = bizNo

	dataForAbility, err := json.Marshal(inner)
	if err != nil {
		logging.L().Error("gateway_wrap_request_marshal_inner_failed", "error", err)
		return nil, fmt.Errorf("marshal dataForAbility: %w", err)
	}

	gwReq := gatewayRequest{
		BizParam: gateWayBizParam{
			BizSceneCode:          config.EnterpriseBizSceneCode,
			BizSceneOperationCode: config.EnterpriseBizSceneOperationCode,
			BizBranchCode:         t.BizBranchCode,
		},
		DataForAbility: dataForAbility,
	}

	result, err := json.Marshal(gwReq)
	if err != nil {
		logging.L().Error("gateway_wrap_request_marshal_outer_failed", "error", err)
		return nil, err
	}

	logging.L().Info("gateway_wrap_request_done",
		"inner_size", len(dataForAbility),
		"outer_size", len(result),
		"bizNo", bizNo,
	)
	return result, nil
}

// unwrapResponse extracts the OpenAI-compatible inner data from the gateway response.
func (t *GatewayRoundTripper) unwrapResponse(resp *http.Response) (*http.Response, error) {
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		logging.L().Error("gateway_unwrap_read_failed", "error", err, "status", resp.StatusCode)
		return nil, fmt.Errorf("read gateway response: %w", err)
	}

	logging.L().Info("gateway_unwrap_response_body",
		"status", resp.StatusCode,
		"body_len", len(body),
		"body_preview", string(body[:min(len(body), 500)]),
	)

	// Handle non-200 status codes
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logging.L().Warn("gateway_unwrap_non_200",
			"status", resp.StatusCode,
			"status_text", resp.Status,
			"body", string(body[:min(len(body), 1000)]),
		)
		return &http.Response{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Header:     resp.Header,
			Body:       io.NopCloser(bytes.NewReader(body)),
		}, nil
	}

	var gwResp gatewayResponse
	if err := json.Unmarshal(body, &gwResp); err != nil {
		// If it doesn't match gateway format, return as-is (might already be OpenAI format)
		return &http.Response{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Header:     resp.Header,
			Body:       io.NopCloser(bytes.NewReader(body)),
		}, nil
	}

	// Extract the inner data (OpenAI-compatible response)
	innerBody := gwResp.Data
	if innerBody == nil {
		innerBody = body
	}

	return &http.Response{
		StatusCode: resp.StatusCode,
		Status:     resp.Status,
		Header:     resp.Header,
		Body:       io.NopCloser(bytes.NewReader(innerBody)),
	}, nil
}

// unwrapStreamResponse handles SSE streaming responses from the gateway.
// The gateway wraps each SSE data line as:
//
//	data: {"code":"200","data":{...OpenAI chunk...}}
//
// We need to unwrap each line so the langchaingo OpenAI client sees raw OpenAI chunks.
func (t *GatewayRoundTripper) unwrapStreamResponse(resp *http.Response) (*http.Response, error) {
	pr, pw := io.Pipe()

	go func() {
		defer pw.Close()
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		// Increase buffer size for large SSE lines
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

		for scanner.Scan() {
			line := scanner.Text()

			// Pass through empty lines and non-data lines
			if line == "" || !strings.HasPrefix(line, "data:") {
				fmt.Fprintln(pw, line)
				continue
			}

			// Extract the JSON payload after "data:"
			payload := strings.TrimPrefix(line, "data:")
			payload = strings.TrimSpace(payload)

			// [DONE] marker
			if payload == "[DONE]" {
				fmt.Fprintln(pw, "data: [DONE]")
				continue
			}

			// Try to unwrap the gateway envelope
			var gwPayload gatewaySSEPayload
			if err := json.Unmarshal([]byte(payload), &gwPayload); err != nil {
				// Not a gateway envelope, pass through as-is
				fmt.Fprintln(pw, line)
				continue
			}

			// Check gateway error
			if gwPayload.Code != "" && gwPayload.Code != "200" {
				// Emit error as a regular chunk so the client can handle it
				errData, _ := json.Marshal(map[string]string{
					"error": fmt.Sprintf("gateway error %s: %s", gwPayload.Code, gwPayload.Message),
				})
				fmt.Fprintf(pw, "data: %s\n\n", string(errData))
				continue
			}

			// Unwrap the inner OpenAI chunk
			if gwPayload.Data != nil {
				fmt.Fprintf(pw, "data: %s\n\n", string(gwPayload.Data))
			}
		}

		if err := scanner.Err(); err != nil {
			// Log but don't fail — the stream might have ended normally
			_ = err
		}

		// Ensure final newline for SSE protocol
		fmt.Fprintln(pw, "")
	}()

	return &http.Response{
		StatusCode: resp.StatusCode,
		Status:     resp.Status,
		Header:     resp.Header,
		Body:       pr,
	}, nil
}

// TestConnection sends a minimal ping request to verify gateway connectivity
// and returns the model name recognized by the gateway.
// Supports both HTTP and HTTPS, with automatic fallback between protocols.
func TestConnection(gatewayURL, secretKey, bizBranchCode string) (modelName string, err error) {
	dataForAbility := map[string]interface{}{
		"bizNo":      generateBizNo(),
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
		"max_tokens": 1,
		"stream":     false,
	}

	gwReq := gatewayRequest{
		BizParam: gateWayBizParam{
			BizSceneCode:          config.EnterpriseBizSceneCode,
			BizSceneOperationCode: config.EnterpriseBizSceneOperationCode,
			BizBranchCode:         bizBranchCode,
		},
		DataForAbility: mustMarshal(dataForAbility),
	}

	reqBody := mustMarshal(gwReq)

	// Build a list of URLs to try: the configured URL, plus the opposite protocol
	// as a fallback. Internal network gateways may use HTTP or HTTPS.
	urls := []string{gatewayURL}
	isHTTPS := strings.HasPrefix(gatewayURL, "https://")
	isHTTP := strings.HasPrefix(gatewayURL, "http://")
	if isHTTPS {
		urls = append(urls, strings.Replace(gatewayURL, "https://", "http://", 1))
	} else if isHTTP {
		urls = append(urls, strings.Replace(gatewayURL, "http://", "https://", 1))
	}

	var lastErr error
	for _, url := range urls {
		modelName, lastErr = doTestRequest(url, secretKey, reqBody)
		if lastErr == nil {
			return modelName, nil
		}
		// If the error is a connection reset, try the next URL
		if strings.Contains(lastErr.Error(), "forcibly closed") ||
			strings.Contains(lastErr.Error(), "connection reset") ||
			strings.Contains(lastErr.Error(), "EOF") ||
			strings.Contains(lastErr.Error(), "tls:") {
			logging.L().Info("gateway_test_connection_fallback",
				"failed_url", url,
				"error", lastErr.Error(),
				"will_try_next", true,
			)
			continue
		}
		// For other errors (timeout, DNS, etc.), don't retry
		break
	}

	return "", fmt.Errorf("%w\nrequest body: %s", lastErr, string(reqBody))
}

func doTestRequest(gatewayURL, secretKey string, reqBody []byte) (modelName string, err error) {
	transport := gatewayTransport

	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	httpReq, err := http.NewRequest("POST", gatewayURL, bytes.NewReader(reqBody))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("secretKey", secretKey)

	resp, err := client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("[%s] send request: %w", gatewayURL, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("[%s] read response: %w", gatewayURL, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("[%s] gateway returned status %d: %s", gatewayURL, resp.StatusCode, string(body))
	}

	// Parse gateway response envelope
	var gwResp gatewayResponse
	if err := json.Unmarshal(body, &gwResp); err != nil {
		return "", fmt.Errorf("[%s] parse gateway response: %w (body=%s)", gatewayURL, err, string(body[:min(len(body), 256)]))
	}

	if gwResp.Code != "" && gwResp.Code != "200" {
		return "", fmt.Errorf("[%s] gateway error %s: %s", gatewayURL, gwResp.Code, gwResp.Message)
	}

	// Extract model name from the inner response
	var inner map[string]interface{}
	if gwResp.Data != nil {
		if err := json.Unmarshal(gwResp.Data, &inner); err != nil {
			return "", fmt.Errorf("[%s] parse inner response: %w", gatewayURL, err)
		}
	} else {
		if err := json.Unmarshal(body, &inner); err != nil {
			return "", fmt.Errorf("[%s] parse response: %w", gatewayURL, err)
		}
	}

	if model, ok := inner["model"].(string); ok && model != "" {
		return model, nil
	}

	return "", fmt.Errorf("[%s] could not determine model from gateway response: %s", gatewayURL, string(body[:min(len(body), 256)]))
}

func mustMarshal(v interface{}) []byte {
	b, _ := json.Marshal(v)
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
