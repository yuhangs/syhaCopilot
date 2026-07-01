# SYHA 安全环境适配方案

> **版本**: v1.0  
> **日期**: 2026-06-01  
> **背景**: 部署环境需要通过组织代理访问外网，且 PowerShell 被安全管理策略禁用

---

## 1. 现状分析

### 1.1 PowerShell 禁用 — 无需改造 ✅

**结论：SYHA 与禁用 PowerShell 的环境完全兼容，无需任何代码改动。**

经过全量代码审查（38个 `.go` 文件 + 前端所有 `.ts/.tsx` 文件），发现：

| 检查项 | 结果 |
|--------|------|
| `powershell` 关键词 | **0 处引用** |
| `pwsh` 关键词 | **0 处引用** |
| Shell 执行方式 | 始终 `cmd.exe /c` |

所有 Shell 执行路径均硬编码为 `cmd.exe /c`：

| 文件 | 行号 | 代码 |
|------|------|------|
| `internal/tool/shell_tool.go` | 54 | `exec.CommandContext(ctx2, "cmd", "/c", cmd)` |
| `internal/codeexec/executor.go` | 99 | `exec.CommandContext(ctx, "cmd", "/c", code)` |

系统提示词中也明确说明：*"You can execute ANY shell command via shell_exec (cmd.exe on Windows)"*。

**唯一风险点**：如果用户在对话中让 LLM 生成的命令内部调用了 PowerShell（如 `powershell -Command ...`），则该命令会被 `cmd /c` 包装执行，由于 PowerShell 已被禁用，该命令会失败。这是用户行为层面的风险，非工程问题，LLM 的系统提示词已经指明了应使用 `cmd.exe`。

### 1.2 代理支持 — 需要改造 ❌

经过全量代码审查，发现以下覆盖外网访问的模块均**无代理支持**：

#### 1.2.1 HTTP 客户端现状

| 模块 | 文件 | 使用的 HTTP 客户端 | 代理感知 | 代理认证 |
|------|------|-------------------|---------|---------|
| **LLM 调用** | `api/handler.go:476` | openai 库内部默认 | ❓未知 | ❌ |
| **HTTP 工具** | `tool/http_tool.go:22` | 裸 `http.Client{Timeout: 30s}` | 仅环境变量 | ❌ |
| **MCP 客户端** | `mcp/client.go:147,211,290` | `http.DefaultClient` | 🔒 仅内网，不走代理 | N/A（安全约束） |
| **代码执行子进程** | `codeexec/executor.go:108-116` | 子进程 env 被清空 | ❌ 未传递 | ❌ |
| **包依赖安装** | `codeexec/executor.go:209,227` | 通过 shell 子进程 | ❌ 未传递 | ❌ |

#### 1.2.2 子进程环境变量问题（关键缺陷）

`codeexec/executor.go` 在创建子进程时**主动清除了大部分环境变量**：

```go
// runCommand()  - 第157-164行 - Python/Node 进程
exe.Env = []string{
    "PATH=" + os.Getenv("PATH"),
    "HOME=" + os.Getenv("HOME"),
    "USER=" + os.Getenv("USER"),
    "TEMP=" + workDir,
    "TMP=" + workDir,
    "LANG=en_US.UTF-8",
}
// ❌ HTTP_PROXY / HTTPS_PROXY / NO_PROXY 全部丢失！

// runShell() - 第108-116行 - Shell 进程
exe.Env = []string{
    "PATH=" + os.Getenv("PATH"),
    "HOME=" + os.Getenv("HOME"),
    "USERPROFILE=" + os.Getenv("USERPROFILE"),
    "TEMP=" + os.Getenv("TEMP"),
    "TMP=" + os.Getenv("TMP"),
    "SystemRoot=" + os.Getenv("SystemRoot"),
    "LANG=en_US.UTF-8",
}
// ❌ 同样丢失代理环境变量！
```

**影响**：当 Worker（智能体/子智能体）通过 `code_exec` 或 `shell_exec` 执行 Python 脚本（如 `requests.get()`）或 npm/pip 安装包时，这些子进程无法使用代理访问外网，会导致请求超时或连接失败。

#### 1.2.3 配置层面

当前配置结构（`config/config.go`）中**无任何代理相关字段**：

```go
type Config struct {
    Model     ModelConfig       // ❌ 无代理字段
    Agent     AgentConfig       // ❌ 无代理字段
    Security  SecurityConfig
    Execution ExecutionConfig   // ❌ 无代理字段
    UI        UIConfig
    MCPServers []MCPServerConfig
}
```

---

## 2. 设计方案

### 2.1 总体策略

采用**双路径代理策略**，同时解决进程内 HTTP 请求和子进程外网访问：

```
┌─────────────────────────────────────────────────────────────┐
│                    进程内 HTTP 请求                           │
│                    (Go 原生 http.Client)                      │
│                                                              │
│  ┌──────────┐  ┌──────────┐                                 │
│  │ LLM 客户端│  │ HTTP 工具 │  （外网模型时走代理）            │
│  └────┬─────┘  └────┬─────┘                                 │
│       │              │                                       │
│       └──────┬───────┘                                       │
│              ▼                                               │
│         ┌─────────────────────────┐                         │
│         │  统一代理 http.Client    │                         │
│         │  (ProxyURL + BasicAuth) │                         │
│         └─────────────────────────┘                         │
│                                                              │
│  ┌──────────┐                                                │
│  │ MCP 客户端│  🔒 仅内网直连，不走代理                         │
│  └──────────┘                                                │
└─────────────────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────────────────┐
│                    子进程外网访问                              │
│                                                              │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐                  │
│  │code_exec │  │shell_exec│  │dep_install│                  │
│  │(Python/  │  │(cmd.exe) │  │(pip/npm) │                  │
│  │ Node/JS) │  │          │  │          │                   │
│  └────┬─────┘  └────┬─────┘  └────┬─────┘                  │
│       │              │              │                        │
│       └──────────────┼──────────────┘                        │
│                      ▼                                       │
│         ┌─────────────────────────┐                         │
│         │  注入代理环境变量        │                         │
│         │  HTTP_PROXY              │                         │
│         │  HTTPS_PROXY             │                         │
│         │  NO_PROXY                │                         │
│         └─────────────────────────┘                         │
└─────────────────────────────────────────────────────────────┘
```

### 2.2 配置结构设计

#### 2.2.1 新增 `ProxyConfig`

```go
// ProxyConfig 代理配置（运行时注入全局单例）
type ProxyConfig struct {
    Enabled  bool   `json:"enabled"`   // 是否启用代理
    URL      string `json:"url"`       // 代理地址，含协议 http://proxy.example.com:8080
    Username string `json:"username"`  // 代理认证用户名（可选）
    Password string `json:"password"`  // 代理认证密码（可选，加密存储）
    NoProxy  string `json:"no_proxy"`  // 不走代理的地址列表，逗号分隔，如 "*.internal.com,10.0.0.0/8"
}
```

#### 2.2.2 模型级别代理开关

在 `ModelConfig` 中新增字段，支持按模型粒度控制：

```go
type ModelConfig struct {
    // ... 现有字段 ...
    UseProxy bool `json:"use_proxy"`  // 该模型是否需要走代理
}
```

**设计理由**：
- 内网自建模型（如 `http://10.x.x.x:8000/v1`）→ `use_proxy: false`
- 外网模型（如 `https://api.deepseek.com`）→ `use_proxy: true`
- 支持前端配置多模型时各模型独立控制

#### 2.2.3 完整配置示例

```json
{
  "model": {
    "provider": "deepseek",
    "model": "deepseek-chat",
    "base_url": "https://api.deepseek.com/v1",
    "api_key": "sk-xxx",
    "temperature": 0.7,
    "use_proxy": true
  },
  "extra_models": [
    {
      "name": "内网千问",
      "provider": "openai",
      "model": "qwen2.5-72b",
      "base_url": "http://10.0.0.50:8000/v1",
      "api_key": "local-key",
      "temperature": 0.7,
      "use_proxy": false
    }
  ],
  "proxy": {
    "enabled": true,
    "url": "http://proxy.company.com:8080",
    "username": "domain\\user",
    "password": "encrypted_password",
    "no_proxy": "*.internal.com,10.0.0.0/8,172.16.0.0/12,localhost,127.0.0.1"
  }
}
```

### 2.3 实现方案

#### 2.3.1 新增代理工具模块（`internal/proxy/`）

创建 `internal/proxy/proxy.go`，提供统一代理能力：

```go
package proxy

import (
    "net/http"
    "net/url"
)

// Manager 代理管理器，持有运行时代理配置
type Manager struct {
    cfg *ProxyConfig     // 复用 config.ProxyConfig
}

// HTTPClient 返回已配置代理的 http.Client
// 用于：LLM 客户端、HTTP 工具、MCP 客户端
func (m *Manager) HTTPClient() *http.Client { ... }

// HTTPTransport 返回已配置代理的 http.Transport
func (m *Manager) HTTPTransport() *http.Transport { ... }

// SubprocessEnv 返回需注入到子进程的代理环境变量
// 用于：code_exec、shell_exec、dep_install 的子进程
func (m *Manager) SubprocessEnv() []string { ... }

// ProxyURL 返回解析后的代理 URL（含认证凭据）
func (m *Manager) ProxyURL() *url.URL { ... }
```

**关键逻辑**：
- `HTTPClient()`: 创建带有 `ProxyURL` + `BasicAuth` 的 `http.Transport`，返回 `*http.Client`（供 LLM 客户端、HTTP 工具使用）
- `SubprocessEnv()`: 返回 `HTTP_PROXY=http://user:pass@host:port`、`HTTPS_PROXY`、`NO_PROXY` 等环境变量
- MCP 客户端**不使用**此代理客户端，而是直连内网
- 代理 URL 拼接：`http://username:password@proxy.company.com:8080`

#### 2.3.2 修改 LLM 客户端创建（`api/handler.go`）

```go
func (h *Handler) createLLMClient() (llms.Model, error) {
    // ...现有代码...
    
    // 构造 openai 选项列表
    opts := []openai.Option{
        openai.WithToken(apiKey),
        openai.WithModel(model),
        openai.WithBaseURL(baseURL),
    }
    
    // 如果该模型需要代理，注入自定义 HTTP 客户端
    if h.config.Model.UseProxy && h.proxyMgr.IsEnabled() {
        opts = append(opts, openai.WithHTTPClient(h.proxyMgr.HTTPClient()))
    }
    
    llm, err := openai.New(opts...)
    return llm, err
}
```

> **风险点**：需验证 `github.com/tmc/langchaingo/llms/openai` 是否支持 `WithHTTPClient()` 选项。如不支持，需 fork 或通过全局 `http.DefaultTransport` 方式替代。

#### 2.3.3 修改 HTTP 工具（`tool/http_tool.go`）

```go
// HTTPRequestTool 增加代理客户端支持
type HTTPRequestTool struct {
    client     *http.Client  // 默认客户端（不代理）
    proxyClient *http.Client // 代理客户端（始终使用）
    useProxy   bool          // 当前是否启用代理
}

func NewHTTPRequestTool(proxyMgr *proxy.Manager) *HTTPRequestTool {
    return &HTTPRequestTool{
        client:      &http.Client{Timeout: 30 * time.Second},
        proxyClient: proxyMgr.HTTPClient(),
        useProxy:    proxyMgr.IsEnabled(),
    }
}

func (t *HTTPRequestTool) Call(ctx context.Context, input string) (string, error) {
    client := t.client
    if t.useProxy {
        client = t.proxyClient
    }
    // ... 其余代码不变 ...
}
```

> **简化方案**：由于 `http_request` 工具调用的都是外部 URL，可以直接始终使用代理客户端（如果代理启用）。不需要区分内外网，因为 LLM 如果调用了 `http_request`，目标 URL 必然是外部网络地址。

#### 2.3.4 MCP 客户端 — 仅内网，不走代理 🔒

**安全约束**：MCP 客户端由于安全要求，必须**仅使用内网服务**，不通过代理访问。因此 MCP 客户端**不进行任何代理改造**：

- MCP 配置的 Server 地址限内网地址（如 `http://10.x.x.x:port` 或 `http://mcp.internal.com`）
- MCP 客户端使用**默认 `http.Client`**（无代理），直连内网服务
- 在 MCP 服务注册时校验地址合法性，拒绝公网 IP 地址

```go
// mcp/client.go - 保持现状，不做代理改造
type Server struct {
    // ... 现有字段，不新增 proxyMgr ...
}

func (s *Server) connectHTTP() error {
    // 安全校验：仅允许内网地址
    if !isPrivateAddress(s.ServerURL) {
        return fmt.Errorf("MCP 安全约束：仅支持内网服务，拒绝 %s", s.ServerURL)
    }
    
    // 使用默认无代理 http.Client 直连
    transport := &http.Transport{
        Proxy: nil,     // 显式禁用代理
        // ... 其余不变 ...
    }
    // ...
}

// isPrivateAddress 判断是否为内网地址
func isPrivateAddress(rawURL string) bool {
    u, err := url.Parse(rawURL)
    if err != nil {
        return false
    }
    host := u.Hostname()
    ip := net.ParseIP(host)
    if ip != nil {
        return ip.IsPrivate() || ip.IsLoopback()
    }
    // 域名：匹配 *.internal、*.local 等内网域名后缀
    return strings.HasSuffix(host, ".internal") ||
           strings.HasSuffix(host, ".local") ||
           host == "localhost"
}
```

> **关键**：`Proxy: nil` 显式禁用代理，即使系统环境变量设置了 `HTTP_PROXY`，MCP 连接也不会经过代理。

#### 2.3.5 修改代码执行器（`codeexec/executor.go`）**【关键】**

```go
type Executor struct {
    mu          sync.Mutex
    workDirBase string
    timeout     time.Duration
    maxOutput   int64
    proxyEnv    []string  // 新增：代理环境变量
}

func NewExecutor(workDirBase string, timeout time.Duration, 
    maxOutput int64, proxyEnv []string) *Executor {
    return &Executor{
        // ...
        proxyEnv: proxyEnv,
    }
}

func (e *Executor) runShell(...) {
    // 基础环境变量
    baseEnv := []string{...}
    // 追加代理环境变量（使子进程能通过代理访问外网）
    baseEnv = append(baseEnv, e.proxyEnv...)
    exe.Env = baseEnv
    // ...
}

func (e *Executor) runCommand(...) {
    baseEnv := []string{...}
    // 追加代理环境变量
    baseEnv = append(baseEnv, e.proxyEnv...)
    exe.Env = baseEnv
    // ...
}
```

**环境变量注入内容**（`proxy.Manager.SubprocessEnv()` 返回）：
```
HTTP_PROXY=http://user:pass@proxy.company.com:8080
HTTPS_PROXY=http://user:pass@proxy.company.com:8080
NO_PROXY=*.internal.com,10.0.0.0/8,172.16.0.0/12,localhost
http_proxy=http://user:pass@proxy.company.com:8080
https_proxy=http://user:pass@proxy.company.com:8080
no_proxy=*.internal.com,10.0.0.0/8,172.16.0.0/12,localhost
```

> **注意**：需要同时设置大写和小写版本，因为部分工具（如 curl）使用小写，部分 Python 库使用大写。

#### 2.3.6 Handler 初始化流程修改（`api/handler.go`）

```go
func NewHandler(database *db.DB, cfg *config.Config, dataRoot, logDir string) *Handler {
    // ... 现有初始化代码 ...

    // 初始化代理管理器（在所有需要代理的模块之前）
    if cfg.Proxy.Enabled {
        h.proxyMgr = proxy.NewManager(&cfg.Proxy)
        logging.L().Info("proxy enabled", 
            "url", cfg.Proxy.URL,
            "no_proxy", cfg.Proxy.NoProxy)
    }

    // Code executor 传入代理环境变量
    execWorkDir := dataRoot + "/exec"
    var proxyEnv []string
    if h.proxyMgr != nil {
        proxyEnv = h.proxyMgr.SubprocessEnv()
    }
    h.codeExec = codeexec.NewExecutor(execWorkDir, codeTimeout, maxOutput, proxyEnv)

    // Tool registry 传入 proxy manager（供 HTTP 工具等使用）
    syhatool.RegisterBuiltinTools(h.toolRegistry, &syhatool.ToolOptions{
        // ... 现有字段 ...
        ProxyMgr: h.proxyMgr,  // 新增（MCP 客户端不使用）
    })

    // MCP 客户端：不使用代理，直连内网
    h.mcpClient = mcp.NewClient(cfg.MCPServers)
}
```

### 2.4 前端配置 UI

在设置面板（`SettingsTab`）中新增**"代理设置"**区域：

| 配置项 | 控件类型 | 说明 |
|--------|---------|------|
| 启用代理 | Switch 开关 | 全局代理总开关 |
| 代理地址 | TextInput | 含协议和端口，如 `http://proxy.example.com:8080` |
| 用户名 | TextInput | 代理认证用户名（可选） |
| 密码 | PasswordInput | 代理认证密码（可选） |
| 不走代理 | TextInput | 逗号分隔的地址列表，如 `*.internal.com,10.0.0.0/8` |
| 当前模型使用代理 | Switch | 绑定 `model.use_proxy` 字段 |

同时在"模型配置"区域增加 `use_proxy` 开关，标记当前模型是否走代理。

### 2.5 文件变更清单

| 文件 | 操作 | 说明 |
|------|------|------|
| `internal/proxy/proxy.go` | **新建** | 代理管理器核心模块 |
| `internal/proxy/proxy_test.go` | **新建** | 代理模块单元测试 |
| `internal/config/config.go` | 修改 | 新增 `ProxyConfig` 结构体；`ModelConfig` 新增 `UseProxy`；`Config` 新增 `Proxy` 字段 |
| `internal/api/handler.go` | 修改 | `NewHandler` 初始化 ProxyManager；`createLLMClient` 注入代理客户端；子模块注入代理能力 |
| `internal/tool/http_tool.go` | 修改 | 支持代理 HTTP 客户端 |
| `internal/tool/registry.go` | 修改 | `ToolOptions` 新增 `ProxyMgr` 字段 |
| `internal/mcp/client.go` | 修改 | 新增内网地址校验（`isPrivateAddress`），`Proxy: nil` 显式禁用代理 |
| `internal/codeexec/executor.go` | 修改 | 子进程注入代理环境变量 |
| `frontend/src/components/SettingsTab.tsx` | 修改 | 新增代理配置 UI |
| `frontend/src/types/index.ts` | 修改 | TypeScript 类型新增 `ProxyConfig` |

### 2.6 技术风险与对策

| 风险 | 影响 | 对策 |
|------|------|------|
| `openai.WithHTTPClient()` 不存在 | LLM 无法走代理 | 方案A：通过设置运行时 `http.DefaultTransport` 实现全局代理（仅在启用代理时替换）；方案B：fork langchaingo 增加选项 |
| 代理密码明文存储 | 安全隐患 | 密码在配置文件中以 AES 加密存储，加载时解密 |
| 启动时首次 LLM 调用在 ProxyManager 初始化前 | panic | 将 LLM client 创建移到 `initAgent()` 中（已有），确保在 ProxyManager 之后 |
| MCP 客户端连接外网 MCP 服务 | 违反安全策略 | 启动时校验 MCP Server URL，拒绝非内网地址；`Proxy: nil` 显式禁用代理 |
| 子进程环境变量泄露凭据 | 进程列表可见 | 代理凭据在子进程环境中以 `HTTP_PROXY=http://user:pass@host` 形式存在，与标准环境变量行为一致，无额外风险 |

### 2.7 降级策略

当代理不可用时，系统应**优雅降级**而非崩溃：

1. 代理连接失败 → LLM 调用报错时 Agent 记录错误并告知用户
2. 子进程代理不可用 → Python/JS 的 `requests.get()` 等调用失败，Agent 收到工具错误后尝试替代方案
3. 代理认证失败 → 记录日志并提示用户检查凭据

---

## 3. 总结

| 改造项 | 工作量 | 优先级 |
|--------|--------|--------|
| **PowerShell 禁用** | **0** | 无需改造，已天然兼容 |
| **代理配置结构** | 中 | P0 |
| **进程内 HTTP 代理**（LLM / HTTP 工具） | 中 | P0 |
| **MCP 内网安全加固**（仅内网 + Proxy:nil） | 小 | P0 |
| **子进程环境变量注入**（code_exec/shell_exec） | 小 | P0 |
| **前端代理配置 UI** | 小 | P1 |
| **代理密码加密存储** | 中 | P2（可后续迭代） |

**核心结论**：PowerShell 禁用无需改造。代理支持需要改造 6 个后端文件 + 1 个新增文件 + 前端 UI。MCP 客户端从安全角度**不经过代理**，仅访问内网服务，需要独立的地址校验加固。总工作量预估 **3-4 人天**。
