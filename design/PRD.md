# SYHA Copilot 产品需求文档 (PRD)

> **版本**: v1.1  
> **状态**: 已实现  
> **更新日期**: 2026-06-01  
> **项目代号**: syhaCopilot  
> **文档类型**: 私有化本地 AI 桌面智能助手

---

## 目录

1. [产品概述](#1-产品概述)
2. [目标用户与使用场景](#2-目标用户与使用场景)
3. [产品架构](#3-产品架构)
4. [核心功能模块](#4-核心功能模块)
5. [技术架构](#5-技术架构)
6. [安全设计](#6-安全设计)
7. [数据流与通信机制](#7-数据流与通信机制)
8. [数据存储](#8-数据存储)
9. [前端设计](#9-前端设计)
10. [日志与审计](#10-日志与审计)
11. [配置管理](#11-配置管理)
12. [多平台支持](#12-多平台支持)
13. [构建与部署](#13-构建与部署)
14. [测试策略](#14-测试策略)
15. [附录](#15-附录)

---

## 1. 产品概述

### 1.1 产品定位

**SYHA**（Smart Your Helpful Assistant）是一款**本地私有化部署**的 AI 桌面智能助手应用。它运行在用户本地机器上，拥有对本地文件系统和 Shell 的完整访问权限，能够通过大语言模型（LLM）理解用户意图，调用各类工具自主完成复杂任务。

与云端 Copilot 产品不同，SYHA 强调：
- **数据完全本地化**：所有对话数据、技能、配置均存储在本地 SQLite 数据库和文件中，不上传云端
- **本地工具执行**：代码执行、文件操作、Shell 命令均在本地沙箱环境中运行
- **可扩展性**：支持通过 MCP（Model Context Protocol）协议接入外部工具服务
- **可自定义**：支持用户自定义技能（Skill）和智能体（Agent）

### 1.2 产品形态

SYHA 是一个**单桌面可执行文件**（Windows 为 `.exe`，Linux 为 ELF 二进制文件），通过 **Wails v2** 框架将 Go 后端与 React 前端融合为一个原生桌面应用。无需安装 Node.js、浏览器或其他运行时依赖。

### 1.3 支持平台

| 平台 | 架构 | WebView 引擎 | 说明 |
|------|------|-------------|------|
| **Windows** (10/11) | x86_64 | WebView2 (Edge Chromium) | 主要开发平台，功能完整 |
| **Debian** (12+) | x86_64 / ARM64 | WebKitGTK | 基于 GTK3，支持 X11/Wayland |
| **Ubuntu** (22.04 / 24.04 LTS) | x86_64 / ARM64 | WebKitGTK | 官方推荐 LTS 版本 |
| **麒麟 OS** (V10 SP1/SP2) | x86_64 / ARM64 | WebKitGTK | 国产信创系统，支持飞腾/鲲鹏等国产芯片 |

> **平台兼容性说明**：
> - 所有 Linux 发行版均通过 Wails v2 的 Linux 目标构建，依赖 `gtk3` 和 `webkit2gtk` 运行时库
> - 麒麟 OS V10 基于 Debian/Ubuntu 体系，兼容 Debian 软件包格式（`.deb`）
> - ARM64 架构支持国产芯片生态（飞腾 FT-2000/4、鲲鹏 920 等）

### 1.4 核心价值

| 价值维度 | 描述 |
|---------|------|
| **隐私安全** | 全量数据本地存储，支持安全策略配置（命令黑名单、路径白名单等） |
| **本地能力** | 访问本地文件系统、执行 Shell 命令、操作剪贴板、读取系统信息 |
| **智能工具调用** | LLM 驱动，支持 18+ 内置工具，单智能体工具调用循环 + 多智能体编排 |
| **可扩展** | 技能系统、智能体定义、MCP 协议支持外部工具接入 |
| **开发友好** | 内置代码执行沙箱（Python/JS/Shell）、包依赖管理、调度任务 |

---

## 2. 目标用户与使用场景

### 2.1 目标用户

| 用户类型 | 平台偏好 | 描述 |
|---------|---------|------|
| **Windows 开发者** | Windows 10/11 | 本地代码辅助、脚本执行、文件批量处理、日志分析 |
| **Linux 运维人员** | Debian/Ubuntu/麒麟OS | 系统信息查询、Shell 命令自动化、定时任务管理、日志分析 |
| **信创环境用户** | 麒麟 OS V10 | 国产化办公环境中的文件操作、代码辅助、系统管理 |
| **跨平台开发者** | Windows + Linux | 多平台一致的 AI 辅助体验，项目文件搜索与代码分析 |
| **隐私敏感用户** | 任意平台 | 对数据上云敏感，希望 AI 助手完全本地化运行 |

### 2.2 典型使用场景

1. **代码辅助**（全平台）：读取项目文件、搜索代码模式、执行 Python/JS 代码验证逻辑、安装依赖包
2. **文件操作**（全平台）：批量读取/写入/搜索/删除文件，文件内容分析与格式化，自动适配 Windows/Linux 路径
3. **系统管理**（全平台）：查询 CPU/内存/磁盘状态，执行 Shell 命令，创建定时任务（Linux 下原生 cron 支持）
4. **信息整合**（全平台）：读取剪贴板内容（Windows 原生 API / Linux xclip/wl-paste）、发起 HTTP 请求、综合多源信息
5. **技能复用**（全平台）：将常用操作封装为技能（Skill），通过触发关键词快速调用
6. **信创运维**（麒麟 OS）：国产芯片系统监控、国产化软件环境管理、系统日志分析

---

## 3. 产品架构

### 3.1 总体架构

```
┌─────────────────────────────────────────────────────────────┐
│              Wails v2 桌面框架 (跨平台)                       │
│         Windows: WebView2  |  Linux: WebKitGTK               │
│                                                              │
│  ┌──────────────────────┐    ┌────────────────────────────┐ │
│  │    前端 (React+TS)   │    │      后端 (Go)              │ │
│  │                      │    │                            │ │
│  │  Zustand 状态管理    │◄──►│  Wails JS Bridge (API)     │ │
│  │  三栏布局 UI         │    │  ├─ Agent 引擎             │ │
│  │  Markdown 渲染       │    │  ├─ Orchestrator 编排器    │ │
│  │  Trace 追踪面板      │    │  ├─ Tool Registry (18+)    │ │
│  │  实时事件订阅        │    │  ├─ Security Scanner       │ │
│  │                      │    │  ├─ Skill Manager          │ │
│  │                      │    │  ├─ Agent Manager          │ │
│  │                      │    │  ├─ MCP Client             │ │
│  │                      │    │  ├─ Memory Manager         │ │
│  │                      │    │  ├─ Code Executor          │ │
│  │                      │    │  ├─ File Manager           │ │
│  │                      │    │  ├─ Dependency Manager     │ │
│  │                      │    │  └─ SQLite Database        │ │
│  └──────────────────────┘    └────────────────────────────┘ │
│                                                              │
│  ┌──────────────────────────────────────────────────────┐   │
│  │               本地系统资源 (平台适配)                    │   │
│  │  ├─ 文件系统 (File Manager)  ← 跨平台路径处理          │   │
│  │  ├─ Shell (Win: cmd.exe | Linux: /bin/sh)            │   │
│  │  ├─ 剪贴板 (Win: Win32 API | Linux: xclip/wl-paste)  │   │
│  │  ├─ 系统信息 (CPU/Memory/Disk) ← gopsutil 跨平台     │   │
│  │  └─ Python/Node.js 运行时 (平台特定路径)              │   │
│  └──────────────────────────────────────────────────────┘   │
└─────────────────────────────────────────────────────────────┘
          │
          ▼
    ┌──────────┐     ┌──────────────┐
    │  LLM API │     │  MCP Servers │
    │ (OpenAI  │     │  (stdio/HTTP)│
    │ 兼容)    │     │              │
    └──────────┘     └──────────────┘
```

### 3.2 模块依赖关系

```
main.go
  └── api.Handler (Wails JS Bridge)
        ├── config.Manager        配置管理
        ├── db.DB                 数据库 (SQLite)
        ├── agent.SyhaAgent       单智能体工具调用
        │     ├── llms.Model      LLM 模型
        │     ├── memory.Manager  记忆管理
        │     ├── skill.Manager   技能匹配
        │     ├── security.Scanner 安全扫描
        │     └── tool.Registry   工具注册表
        ├── agent.Orchestrator    多智能体编排
        │     └── agent.SyhaAgent (Worker)
        ├── agent.Manager         智能体定义管理
        ├── skill.Manager         技能管理
        ├── memory.Manager        记忆管理
        ├── mcp.Client            MCP 客户端
        ├── codeexec.Executor     代码执行沙箱
        ├── filesys.FileManager   文件系统操作
        ├── dependency.Manager    依赖管理
        ├── security.Scanner      安全扫描器
        └── logging.Logger        结构化日志
```

---

## 4. 核心功能模块

### 4.1 对话与智能体执行

#### 4.1.1 会话管理

- **创建会话**：用户创建新的对话会话，自动生成 UUID 作为会话 ID
- **会话列表**：按时间分组展示（今天、昨天、本周、更早），支持删除和归档
- **消息持久化**：所有消息（用户消息、助手消息、工具调用结果）持久化到 SQLite
- **会话恢复**：加载历史会话时自动恢复对话上下文

#### 4.1.2 单智能体工具调用模式（Single-Agent Mode）

这是默认的执行模式。一个 `SyhaAgent` 实例在一个工具调用循环中自主完成任务：

```
用户输入 → 系统提示词构建（注入匹配技能）→ 工具调用循环:
  ├── LLM 推理 → 生成文本 OR 调用工具
  ├── 安全扫描 → 允许/拒绝/确认
  ├── 工具执行 → 返回观察结果
  ├── 重复检测 → 检测重复调用同一工具
  ├── 逼近限制提示 → 接近最大迭代次数时提示 LLM
  └── 循环直到: 得到最终答案 OR 达到最大迭代次数
```

**关键参数**：
- `MaxIterations`：最大工具调用迭代次数（默认配置）
- `RepetitionLimit`：同一工具+参数组合的最大重复次数（默认 3）
- `TimeoutSeconds`：会话超时时间
- 达到最大迭代次数时，强制 LLM 进行最后一次无工具调用

#### 4.1.3 多智能体编排模式（Multi-Agent Mode）

启用多智能体模式时，使用 `Orchestrator` 执行五阶段流水线：

```
Plan（规划）→ Dispatch（分发）→ Collect（收集）→ Reflect（反思）→ Synthesize（综合）
```

| 阶段 | 描述 |
|------|------|
| **Plan** | LLM 将用户任务分解为多个子任务（SubTask），每个子任务指定角色和描述 |
| **Dispatch** | 按顺序为每个子任务创建 Worker（子 SyhaAgent），注入专属系统提示词，依次执行 |
| **Collect** | 收集所有 Worker 的执行结果 |
| **Reflect** | LLM 评估收集结果是否充分，决定是否需要补充执行 |
| **Synthesize** | LLM 将所有 Worker 结果综合为最终答案 |

每个 Worker 是独立的 `SyhaAgent` 实例，拥有自己的系统提示词和工具集，Worker 间通过上下文传递共享信息。

#### 4.1.4 执行追踪（Trace）

每次 Agent 执行都会产生详细的结构化追踪事件（`TraceEvent`），通过 Wails Events 实时推送到前端：

| 追踪阶段 | 描述 |
|---------|------|
| `orchestrator_start` | 编排器启动，记录执行模式 |
| `planning` | 任务规划开始 |
| `plan_created` | 规划完成，展示子任务列表 |
| `worker_dispatch` / `worker_start` | Worker 分发与启动 |
| `worker_system_prompt` | Worker 系统提示词 |
| `worker_reasoning` | Worker LLM 推理内容 |
| `worker_tool_call` / `worker_tool_result` | Worker 工具调用与结果 |
| `worker_complete` | Worker 完成 |
| `collection` / `reflection` / `synthesis` | 收集/反思/综合阶段 |
| `iteration` | 单智能体迭代 |
| `llm_reasoning` | LLM 推理文本 |
| `tool_call` / `tool_result` | 工具调用与结果 |
| `repetition_detected` | 重复调用检测 |
| `final_answer` | 最终答案 |
| `error` | 错误 |

### 4.2 工具系统（Tool Registry）

#### 4.2.1 工具注册表

所有工具实现 `langchaingo` 的 `tools.Tool` 接口，通过 `Registry` 集中管理。工具通过名称（不区分大小写）查找。

#### 4.2.2 内置工具列表（18 个）

**文件操作（5 个）**：

| 工具名 | 功能 | 输入格式 |
|--------|------|---------|
| `file_read` | 读取文件内容 | 文件路径 |
| `file_write` | 写入文件内容 | `路径\n内容` |
| `file_list` | 列出目录内容 | 目录路径 |
| `file_search` | 按模式搜索文件 | `基础目录\n模式` |
| `file_delete` | 删除文件/目录 | 路径 |

**系统操作（3 个）**：

| 工具名 | 功能 | 说明 |
|--------|------|------|
| `shell_exec` | 执行 Shell 命令 | Windows 通过 cmd.exe /c；Linux (Debian/Ubuntu/麒麟OS) 通过 /bin/sh -c |
| `system_info` | 获取系统信息 | 跨平台 CPU/内存/磁盘/进程数采集（gopsutil） |
| `schedule_task` | 创建定时任务 | 基于 cron 表达式，Linux 原生 cron 支持 |

**代码执行（1 个）**：

| 工具名 | 功能 | 说明 |
|--------|------|------|
| `code_exec` | 执行代码 | 支持 Python/JS/Bash，在临时隔离目录执行 |

**网络操作（1 个）**：

| 工具名 | 功能 | 说明 |
|--------|------|------|
| `http_request` | 发起 HTTP 请求 | 支持 GET/POST 等方法 |

**剪贴板操作（2 个）**：

| 工具名 | 功能 |
|--------|------|
| `clipboard_read` | 读取系统剪贴板 |
| `clipboard_write` | 写入系统剪贴板 |

**包管理（1 个）**：

| 工具名 | 功能 | 说明 |
|--------|------|------|
| `dep_install` | 安装依赖包 | 支持 pip/npm，记录到 SQLite 避免重复安装 |

**技能管理（3 个）**：

| 工具名 | 功能 |
|--------|------|
| `skill_save` | 保存新技能 |
| `skill_list` | 列出已有技能 |
| `skill_run` | 运行已有技能 |

**智能体管理（2 个）**：

| 工具名 | 功能 |
|--------|------|
| `agent_create` | 创建新智能体定义 |
| `agent_list` | 列出已有智能体 |

### 4.3 技能系统（Skill Manager）

#### 4.3.1 技能定义

技能是**可复用的能力单元**，以 YAML 格式存储在 `syha-data/skills/{uuid}/skill.yaml`，兼容 LangChain Hub 格式：

```yaml
name: 技能名称
description: 技能描述
version: "1.0"
author: ""
trigger_keywords: ["关键词1", "关键词2"]
prompt_template: "系统提示词模板（LangChain Hub 格式）"
system_prompt: "备用系统提示词"
auto_inject: true/false    # 是否自动注入
tools: []                  # 关联工具列表
```

#### 4.3.2 技能匹配机制

- 用户输入时，自动与所有技能的 `trigger_keywords` 进行匹配
- 匹配阈值：0.5（模糊匹配）
- 匹配成功后，将技能的 `prompt_template`（优先）或 `system_prompt` 注入到系统提示词中
- 支持手动调用（通过 `skill_run` 工具）

#### 4.3.3 技能管理

- **CRUD**：创建、读取、更新、删除技能
- **导入/导出**：支持技能的导入导出，便于分享
- **持久化**：每个技能独立目录存储

### 4.4 智能体系统（Agent Manager）

#### 4.4.1 智能体定义

类似技能，智能体定义以 YAML 格式存储在 `syha-data/agents/{uuid}/agent.yaml`：

```yaml
name: 智能体名称
description: 智能体描述
version: "1.0"
author: ""
trigger_keywords: ["触发关键词"]
system_prompt: "智能体专属系统提示词"
auto_inject: true/false
tools: ["tool1", "tool2"]
```

#### 4.4.2 激活机制

- **自动注入**：当用户输入匹配 `trigger_keywords` 时，自动将智能体的 `system_prompt` 注入系统提示词
- **被动触发**：智能体定义可以被 LLM 通过 `agent_list` 工具发现，并通过 `agent_create` 工具创建新智能体

### 4.5 记忆系统（Memory Manager）

三层记忆架构：

| 层级 | 存储位置 | 容量 | 描述 |
|------|---------|------|------|
| **短期记忆** | 内存 | 最近 50 条消息 | 当前会话的对话历史，langchaingo 兼容格式 |
| **工作记忆** | 内存 | 键值对 | 当前任务上下文，临时数据存储 |
| **长期记忆** | SQLite | 不限 | 分为 episodic（情节）、semantic（语义）、procedural（过程）、preference（偏好）四种类型 |

- 长期记忆支持重要性评分（`importance`），用于检索排序
- 支持向量化检索（`SearchMemories`）
- 支持遗忘操作（`ForgetMemory`）

### 4.6 MCP 协议支持（MCP Client）

支持 Model Context Protocol (MCP)，接入外部工具服务：

| 传输方式 | 描述 |
|---------|------|
| **stdio** | 通过子进程通信（JSON-RPC），启动外部程序作为 MCP Server |
| **HTTP** | 通过 HTTP 协议与 MCP Server 通信 |

- MCP Server 列表持久化存储
- MCP 工具通过 `ToolAdapter` 包装为 langchaingo 兼容的 Tool
- 支持动态添加/移除 MCP Server

### 4.7 代码执行沙箱（Code Executor）

在临时隔离目录中执行 Python、JavaScript、Shell 代码：

- **超时控制**：默认 30 秒（可配置）
- **输出限制**：默认 1MB
- **环境变量清理**：执行前清理敏感环境变量
- **Windows 安全**：设置 `HideWindow` 标志防止控制台弹窗
- **多语言支持**：
  - Python：通过 `python3`（Linux 优先）或 `python` 执行
  - JavaScript：通过 `node` 执行
  - Shell：通过 `cmd /c`（Windows）或 `/bin/sh -c`（Linux）执行
- **平台适配**：
  - Linux (Debian/Ubuntu/麒麟OS) 下默认使用 `/tmp` 作为沙箱临时目录
  - 麒麟 OS 下自动识别系统预装的 Python 路径（如 `/usr/bin/python3`）

### 4.8 依赖管理（Dependency Manager）

- 跟踪已安装的 Python（pip）和 Node.js（npm）包
- 安装记录持久化到 SQLite 的 `installed_packages` 表
- 避免重复安装相同包
- 支持白名单安全策略

### 4.9 文件管理（File Manager）

安全的文件系统操作封装：

- **路径清理**：防止路径遍历攻击，自动适配 Windows (`\`) 和 Linux (`/`) 路径分隔符
- **统一的文件操作接口**：ReadFile、WriteFile、ListDir、SearchFiles、DeleteFile、DeleteDir
- **安全检查**：集成 Security Scanner 进行路径安全评估，平台特定系统目录保护
- **编码支持**：读取文本文件内容，支持 UTF-8/GBK/GB2312 多编码
- **权限适配**：Linux 平台下遵循 POSIX 文件权限模型

---

## 5. 技术架构

### 5.1 技术栈

| 层级 | 技术 | 版本/说明 |
|------|------|----------|
| **桌面框架** | Wails v2 | 原生 Windows WebView2，非 Electron |
| **后端语言** | Go | 1.24 |
| **前端框架** | React + TypeScript | 18.x |
| **状态管理** | Zustand | 轻量级 |
| **构建工具** | Vite | 5.x |
| **AI 框架** | langchaingo | v0.1.12（LangChain Go 实现） |
| **LLM** | OpenAI 兼容 API | 默认 DeepSeek (`deepseek-chat`) |
| **数据库** | SQLite | pure Go (`modernc.org/sqlite`)，WAL 模式 |
| **日志** | Go `log/slog` | 结构化 JSON 日志 |
| **前端测试** | Vitest | jsdom 环境 |
| **后端测试** | Go 原生 testing | — |

### 5.2 前后端通信

使用 **Wails JS Bridge**（非 HTTP/REST）：

- Go 端：`api.Handler` 的所有公开方法自动暴露给前端
- 前端：通过自动生成的 `wailsjs/go/api/Handler` 调用 Go 方法
- 实时事件：通过 Wails Events 推送 `agent:progress`、`agent:reasoning`、`agent:answer`、`agent:trace`、`agent:system_prompt`、`agent:error`、`agent:stopped`、`agent:task_info`

### 5.3 启动流程

```
1. 初始化结构化 JSON 日志 (logs/syha.log)
2. 创建 syha-data/ 目录结构
   ├── config/    配置
   ├── data/      SQLite 数据库
   ├── skills/    技能文件
   ├── agents/    智能体定义
   └── exec/      代码执行临时目录
3. 加载配置 (settings.json) 或创建默认配置
4. 初始化 SQLite 数据库（自动建表）
5. 创建 api.Handler（注入所有子系统）
6. 启动 Wails 桌面应用
```

### 5.4 LLM 集成

- **兼容接口**：OpenAI API 兼容格式
- **默认模型**：`deepseek-chat`
- **可配置项**：
  - API Key、Base URL、模型名称
  - Temperature（温度参数）
  - 自定义系统提示词
- **流式支持**：通过回调函数实现流式输出（`onReasoning`、`onAnswer`）

---

## 6. 安全设计

### 6.1 安全扫描器（Security Scanner）

每次工具调用执行前，都经过安全扫描器分析：

#### 6.1.1 风险等级

| 等级 | 描述 | 处理策略 |
|------|------|---------|
| `LOW` | 低风险操作（如 file_read） | 允许 |
| `MEDIUM` | 中等风险（如 file_write） | 允许，记录日志 |
| `HIGH` | 高风险（如 shell_exec 非白名单命令） | 需要用户确认 |
| `CRITICAL` | 极高风险（如删除系统文件、危险命令） | 拒绝执行 |

#### 6.1.2 安全检查维度

| 检查维度 | 说明 |
|---------|------|
| **命令黑名单** | 跨平台危险命令：Windows 禁止 `format`、`del /f /s` 等；Linux 禁止 `rm -rf /`、`mkfs`、`dd if=` 等 |
| **命令白名单** | 仅允许特定命令执行 |
| **路径黑名单** | 平台特定系统目录：Windows (`C:\Windows\System32`)、Linux (`/etc`, `/boot`, `/sys`, `/proc`) |
| **路径白名单** | 限制文件操作在指定目录 |
| **代码注入检测** | 检测代码执行工具中的恶意模式 |
| **包白名单** | 限制 `dep_install` 只能安装白名单中的包 |
| **破坏性模式检测** | 跨平台检测：`--force`、`--no-preserve-root`、`chmod 777 /`、`> /dev/sda` 等 |

#### 6.1.3 安全决策

| 决策 | 描述 |
|------|------|
| `Allow` | 允许执行 |
| `Deny` | 拒绝执行，向 LLM 返回拒绝原因 |
| `ConfirmRequired` | 需要用户确认后才能执行 |

### 6.2 安全配置项

在 `settings.json` 的 `SecurityConfig` 中配置：

```json
{
  "security": {
    "risk_levels": {
      "command_exec": "HIGH",
      "file_delete": "HIGH",
      "code_exec": "MEDIUM",
      "file_write": "MEDIUM",
      "dep_install": "MEDIUM"
    },
    "command_blacklist": [
      "format", "del /f /s", "rm -rf /",
      "mkfs", "dd if=", "shutdown", "reboot",
      "chmod 777 /", ":(){ :|:& };:"
    ],
    "command_whitelist": [],
    "path_blacklist_windows": ["C:\\Windows", "C:\\Windows\\System32", "C:\\Program Files"],
    "path_blacklist_linux": ["/etc", "/boot", "/sys", "/proc", "/dev", "/root", "/usr/lib"],
    "path_whitelist": [],
    "package_whitelist": ["requests", "numpy", "pandas"],
    "destructive_patterns": ["--force", "--no-preserve-root", "> /dev/sda", "mkfs."]
  }
}
```

> **平台适配说明**：系统启动时根据当前 OS 类型自动选择对应的 `path_blacklist`。Windows 平台使用 `path_blacklist_windows`，Linux (Debian/Ubuntu/麒麟OS) 使用 `path_blacklist_linux`。命令黑名单中的命令会根据当前 Shell 类型（cmd.exe vs /bin/sh）进行上下文敏感匹配。

---

## 7. 数据流与通信机制

### 7.1 单次对话完整数据流

```
┌──────────────────────────────────────────────────────────────────┐
│ 用户输入 "帮我读取 README.md 并总结"                               │
└──────────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌──────────────────────────────────────────────────────────────────┐
│ Frontend: useChatStore.sendMessage(sessionId, content)            │
│ 1. 添加用户消息 + 占位消息到消息列表                                │
│ 2. 订阅 Wails Events (agent:progress, agent:reasoning,            │
│    agent:answer, agent:trace, agent:system_prompt, agent:error)   │
│ 3. 调用 api.sendMessage(sessionId, content)                       │
└──────────────────────────────────────────────────────────────────┘
                              │
                              ▼  [Wails JS Bridge]
┌──────────────────────────────────────────────────────────────────┐
│ Handler.SendMessage(sessionID, input)                             │
│ 1. 保存用户消息到 SQLite                                          │
│ 2. 构建系统提示词：基础提示词 + 匹配的技能提示词                      │
│ 3. 根据配置选择执行模式                                            │
│    ├── 单智能体: SyhaAgent.Run()                                  │
│    └── 多智能体: Orchestrator.Run()                               │
└──────────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌──────────────────────────────────────────────────────────────────┐
│ SyhaAgent.Run() 工具调用循环                                       │
│ Iteration 1: LLM 推理 → 决定调用 file_read("README.md")           │
│   ├── Security Scanner 扫描 → Allow                               │
│   ├── 执行 file_read → 返回文件内容                                │
│   └── 结果追加到消息历史                                           │
│ Iteration 2: LLM 推理 → 基于文件内容生成总结文本                    │
│   └── 返回最终答案                                                 │
│                                                                    │
│ 每个步骤通过 Wails Events 推送:                                     │
│   agent:reasoning → LLM 推理文本                                   │
│   agent:progress  → 工具调用进度                                   │
│   agent:trace     → 结构化追踪事件                                 │
└──────────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌──────────────────────────────────────────────────────────────────┐
│ Frontend 接收事件，实时更新 UI:                                    │
│ - 推理文本 → 显示在"思考中"区域                                     │
│ - 工具调用 → 显示工具名称、输入、状态                               │
│ - 追踪事件 → TracePanel 时间线                                    │
│ - 最终答案 → 替换占位消息为完整答案                                 │
│                                                                    │
│ SendMessage 返回后:                                                │
│ - 保存助手消息到 SQLite（包含 tool_calls、trace_steps）            │
│ - 清理事件订阅                                                     │
└──────────────────────────────────────────────────────────────────┘
```

### 7.2 实时事件流

```
Go Backend                          Wails Events                    React Frontend
──────────                          ────────────                    ──────────────
agent:system_prompt ────────────────────────────────────────►  currentSystemPrompt
agent:reasoning     ────────────────────────────────────────►  streamReasoning
agent:progress      ────────────────────────────────────────►  liveSteps (tool_calls)
agent:trace         ────────────────────────────────────────►  traceSteps (timeline)
agent:answer        ────────────────────────────────────────►  streamContent (streaming)
agent:error         ────────────────────────────────────────►  error + toast
agent:stopped       ────────────────────────────────────────►  cleanup
```

---

## 8. 数据存储

### 8.1 存储概览

| 存储类型 | 技术 | 内容 |
|---------|------|------|
| **SQLite** | `modernc.org/sqlite` (pure Go) | 会话、消息、记忆、依赖记录 |
| **YAML 文件** | `gopkg.in/yaml.v3` | 技能定义、智能体定义 |
| **JSON 文件** | Go `encoding/json` | 配置文件 (settings.json) |
| **JSON 日志** | Go `log/slog` | 结构化运行日志 |

### 8.2 SQLite 数据库表结构

#### sessions 表

| 字段 | 类型 | 说明 |
|------|------|------|
| `id` | TEXT PRIMARY KEY | 会话 UUID |
| `title` | TEXT | 会话标题 |
| `created_at` | TEXT | 创建时间 |
| `updated_at` | TEXT | 最后更新时间 |
| `archived` | INTEGER | 是否归档 |

#### messages 表

| 字段 | 类型 | 说明 |
|------|------|------|
| `message_id` | TEXT PRIMARY KEY | 消息 UUID |
| `session_id` | TEXT (FK→sessions) | 所属会话 |
| `role` | TEXT | 角色：user / syha |
| `content` | TEXT | 消息文本内容 |
| `tool_calls` | TEXT | 工具调用 JSON |
| `token_count` | INTEGER | Token 计数 |
| `created_at` | TEXT | 创建时间 |

#### memories 表

| 字段 | 类型 | 说明 |
|------|------|------|
| `memory_id` | TEXT PRIMARY KEY | 记忆 UUID |
| `type` | TEXT | 类型：episodic/semantic/procedural/preference |
| `content` | TEXT | 记忆内容 |
| `embedding` | TEXT | 向量表示 |
| `importance` | REAL | 重要性评分 |
| `session_id` | TEXT | 来源会话 |
| `created_at` | TEXT | 创建时间 |

#### installed_packages 表

| 字段 | 类型 | 说明 |
|------|------|------|
| `name` | TEXT | 包名 |
| `manager` | TEXT | 包管理器：pip / npm |
| `version` | TEXT | 版本号 |
| `installed_at` | TEXT | 安装时间 |

### 8.3 文件存储结构

```
syha-data/
├── config/
│   └── settings.json           # 用户配置
├── data/
│   └── syha.db                 # SQLite 数据库（WAL 模式）
├── skills/
│   └── {uuid}/
│       └── skill.yaml          # 技能定义
├── agents/
│   └── {uuid}/
│       └── agent.yaml          # 智能体定义
└── exec/
    └── {temp_dirs}/            # 代码执行临时目录
```

### 8.4 平台特定数据目录

| 平台 | 默认数据目录 | 日志目录 | 临时目录 |
|------|-------------|---------|---------|
| **Windows** | `{可执行文件目录}\syha-data\` | `{可执行文件目录}\logs\` | `%TEMP%\syha-exec\` |
| **Debian** | `~/.local/share/syha/data/` | `~/.local/share/syha/logs/` | `/tmp/syha-exec/` |
| **Ubuntu** | `~/.local/share/syha/data/` | `~/.local/share/syha/logs/` | `/tmp/syha-exec/` |
| **麒麟 OS** | `~/.local/share/syha/data/` | `~/.local/share/syha/logs/` | `/tmp/syha-exec/` |

> 数据目录可在启动参数或配置文件中自定义覆盖。

---

## 9. 前端设计

### 9.1 布局架构

采用**三栏布局 + 顶栏**：

```
┌──────────────────────────────────────────────────────────────────┐
│  TitleBar (窗口标题 + 控制按钮)                                     │
├──────────┬────────────────────────────────┬──────────────────────┤
│          │                                │                      │
│  Left    │        CenterPanel             │    RightPanel        │
│  Panel   │        (对话消息区)              │    (功能面板)         │
│          │                                │                      │
│ (会话    │  ┌────────────────────────┐   │  Tab: Workspace      │
│  列表)   │  │ SyhaMessage            │   │  Tab: Task           │
│          │  │ - Markdown 渲染         │   │  Tab: Skill          │
│          │  │ - 思考过程 (reasoning)   │   │  Tab: MCP           │
│          │  │ - 工具调用状态           │   │  Tab: Agent          │
│          │  │ - Trace 时间线          │   │  Tab: Security       │
│          │  │ - 代码高亮              │   │  Tab: Settings       │
│          │  └────────────────────────┘   │                      │
│          │                                │                      │
│          │  ┌────────────────────────┐   │                      │
│          │  │ ChatInput              │   │                      │
│          │  │ (输入框 + 发送/停止)     │   │                      │
│          │  └────────────────────────┘   │                      │
│          │                                │                      │
├──────────┴────────────────────────────────┴──────────────────────┤
│  StatusBar (连接状态、通知)                                         │
└──────────────────────────────────────────────────────────────────┘
```

### 9.2 右侧面板标签页

| 标签页 | 功能 |
|--------|------|
| **Workspace** | 工作区，展示当前会话的文件上下文 |
| **Task** | 任务面板，展示当前 Agent 执行计划与进度 |
| **Skill** | 技能管理：创建、编辑、删除、导入/导出技能 |
| **MCP** | MCP Server 管理：添加、移除、查看状态 |
| **Agent** | 智能体管理：创建、编辑、删除、导入/导出智能体 |
| **Security** | 安全配置：风险等级、黑白名单配置 |
| **Settings** | 全局设置：模型配置、UI 配置、执行配置 |

### 9.3 状态管理（Zustand）

| Store | 管理内容 |
|-------|---------|
| `useChatStore` | 消息列表、发送状态、实时事件数据（streamContent、streamReasoning、liveSteps、traceSteps） |
| `useSessionStore` | 会话列表、分组、选中会话 |
| `useUIStore` | 面板开关、标签页、Toast 通知、连接状态 |
| `useAgentStore` | 智能体列表 |
| `useMCPStore` | MCP Server 连接状态 |

### 9.4 消息渲染

- **Markdown 渲染**：使用 `react-markdown` + `rehype-highlight` 进行语法高亮
- **思考过程**：LLM 的推理过程（reasoning）以折叠面板展示
- **工具调用**：展示工具名称、输入参数、执行状态（运行中/成功/失败）、输出结果
- **Trace 时间线**：可视化展示 Agent 执行的全过程
- **系统提示词**：可展开查看当前使用的完整系统提示词
- **内置测试面板**（TestPanel）：开发调试用的集成测试面板

---

## 10. 日志与审计

### 10.1 日志系统

使用 Go 标准库 `log/slog` 输出**结构化 JSON 日志**：

- **日志文件**：
  - Windows: `logs/syha.log`（可执行文件同目录）
  - Linux (Debian/Ubuntu/麒麟OS): `~/.local/share/syha/logs/syha.log`
- **格式**：JSON Lines（每行一条 JSON 记录）
- **级别**：Info（默认），支持 Warn、Error、Debug
- **容错设计**：
  - 主日志路径不可用时回退到 `~/.syha/logs/`
  - Windows GUI 模式下排除 stdout（避免断开句柄导致写入失败）
  - 使用 `safeWriter` 包装，静默丢弃写入错误
  - Linux 平台遵循 XDG Base Directory 规范

### 10.2 关键日志事件

| 日志事件 | 内容 |
|---------|------|
| `agent_system_prompt` | 系统提示词内容和长度 |
| `agent_loop_start` | 循环开始：消息数、工具数、工具列表、迭代限制 |
| `agent_iteration` | 每次迭代：消息数、工具数 |
| `agent_llm_request` | LLM 请求：消息摘要 |
| `agent_llm_reasoning` | LLM 推理内容（完整） |
| `agent_llm_response` | LLM 响应：耗时、内容长度、工具调用数 |
| `agent_tool_call_decision` | 工具调用决策：调用列表 |
| `agent_tool_call_count` | 工具调用计数（用于重复检测） |
| `agent_executing_tool` | 执行工具：名称、输入 |
| `agent_tool_result` | 工具结果：长度、耗时 |
| `agent_tool_denied` | 工具被拒绝：风险等级、原因 |
| `agent_tool_error` | 工具执行错误 |
| `agent_final_answer` | 最终答案：迭代数、答案长度 |
| `agent_repetition_detected` | 重复调用检测 |
| `agent_max_iterations_reached` | 达到最大迭代数 |
| `agent_session_cancelled` | 会话取消 |

---

## 11. 配置管理

### 11.1 配置文件结构 (`settings.json`)

```json
{
  "model": {
    "provider": "openai",
    "model": "deepseek-chat",
    "api_key": "sk-...",
    "base_url": "https://api.deepseek.com/v1",
    "temperature": 0.7
  },
  "agent": {
    "max_iterations": 15,
    "token_limit": 128000,
    "timeout_seconds": 300,
    "system_prompt": "You are SYHA, a helpful AI assistant...",
    "enable_multi_agent": false,
    "repetition_limit": 3
  },
  "security": {
    "risk_levels": { ... },
    "command_blacklist": [...],
    "command_whitelist": [...],
    "path_blacklist": [...],
    "path_whitelist": [...],
    "package_whitelist": [...],
    "destructive_patterns": [...]
  },
  "execution": {
    "code_timeout": 30,
    "code_output_limit": 1048576
  },
  "ui": {
    "theme": "dark",
    "font_size": 14,
    "left_panel_width": 260,
    "right_panel_width": 320
  }
}
```

### 11.2 配置管理接口

| 方法 | 说明 |
|------|------|
| `GetConfig()` | 获取当前完整配置 |
| `UpdateConfig(updates)` | 部分更新配置（merge 模式） |

配置变更实时生效，无需重启应用。

---

## 12. 多平台支持

### 12.1 平台兼容性总览

SYHA 通过 Wails v2 框架实现跨平台桌面应用，一套 Go + React 代码库，编译产出各平台原生二进制文件：

| 平台 | 内核/版本 | 桌面环境 | 包格式 | 架构支持 |
|------|----------|---------|--------|---------|
| **Windows** | NT 10.0+ (Windows 10/11) | Explorer (WebView2) | `.exe` (免安装) / `.msi` | x86_64 |
| **Debian** | 5.10+ (Debian 12 Bookworm) | GNOME / KDE / XFCE | `.deb` | x86_64, ARM64 |
| **Ubuntu** | 5.15+ (22.04 / 24.04 LTS) | GNOME (Wayland / X11) | `.deb` | x86_64, ARM64 |
| **麒麟 OS** | 4.19+ (V10 SP1/SP2) | UKUI (基于 GTK) | `.deb` | x86_64, ARM64 (飞腾/鲲鹏) |

### 12.2 Linux 运行时依赖

所有 Linux 发行版（Debian/Ubuntu/麒麟OS）需预装以下依赖：

```bash
# 通用依赖（Wails v2 Linux 运行必要条件）
sudo apt install -y \
  libgtk-3-0 \
  libwebkit2gtk-4.1-0 \
  libjavascriptcoregtk-4.1-0 \
  libayatana-appindicator3-1

# 可选依赖（增强功能）
sudo apt install -y \
  xclip \          # X11 剪贴板支持
  wl-clipboard \   # Wayland 剪贴板支持
  python3 \        # 代码执行沙箱
  nodejs           # JS 代码执行
```

**麒麟 OS 特别说明**：
- 麒麟 OS V10 SP1 默认 WebKit 版本为 `webkit2gtk-4.0`，需要升级到 `4.1` 或通过编译标签 `webkit2_40` 适配
- 飞腾 ARM64 架构下需从麒麟官方源获取适配的 WebKit 包
- 剪贴板操作推荐安装 `xclip`（UKUI 桌面基于 X11）

### 12.3 平台差异化处理

#### 12.3.1 Shell 执行

| 平台 | 默认 Shell | 调用方式 | 说明 |
|------|-----------|---------|------|
| Windows | cmd.exe | `cmd /c <command>` | 可配置为 PowerShell |
| Debian/Ubuntu | /bin/bash | `/bin/sh -c <command>` | 标准 Linux Shell |
| 麒麟 OS | /bin/bash | `/bin/sh -c <command>` | 与 Debian 系一致 |

#### 12.3.2 剪贴板操作

| 平台 | 读取 | 写入 | 依赖 |
|------|------|------|------|
| Windows | Win32 Clipboard API | Win32 Clipboard API | 系统内置 |
| Linux (X11) | `xclip -o` | `xclip` | `apt install xclip` |
| Linux (Wayland) | `wl-paste` | `wl-copy` | `apt install wl-clipboard` |

> SYHA 运行时自动检测桌面环境（X11/Wayland）并选择对应的剪贴板工具。

#### 12.3.3 系统信息采集

使用 `gopsutil` 库实现跨平台系统信息采集，屏蔽 OS 差异：

| 指标 | Windows | Linux |
|------|---------|-------|
| CPU 使用率 | `gopsutil/cpu` (PerfCounters) | `gopsutil/cpu` (/proc/stat) |
| 内存信息 | `gopsutil/mem` (GlobalMemoryStatusEx) | `gopsutil/mem` (/proc/meminfo) |
| 磁盘信息 | `gopsutil/disk` (GetDiskFreeSpaceEx) | `gopsutil/disk` (statfs) |
| 进程列表 | `gopsutil/process` (CreateToolhelp32Snapshot) | `gopsutil/process` (/proc) |

#### 12.3.4 文件路径处理

- 使用 Go 标准库 `filepath` 包处理路径分隔符
- Windows 下自动将 `/` 转换为 `\`
- Linux 下统一使用 `/`
- 用户主目录：Windows 用 `%USERPROFILE%`，Linux 用 `$HOME`

#### 12.3.5 代码执行沙箱

| 配置项 | Windows | Linux |
|--------|---------|-------|
| 临时目录 | `%TEMP%\syha-exec\` | `/tmp/syha-exec/` |
| Python 解释器 | `python` 或 `python3` | `python3` 优先 |
| 进程隐藏 | `HideWindow=true` | N/A（无 GUI 窗口概念） |
| 环境变量清理 | 清理 `HOMEDRIVE`, `USERPROFILE` 等 | 清理 `HOME`, `XDG_*` 等 |

### 12.4 构建矩阵

| 目标平台 | 构建命令 | 产物 |
|---------|---------|------|
| Windows (x64) | `GOOS=windows GOARCH=amd64 CGO_ENABLED=1 wails build` | `syha.exe` |
| Debian (x64) | `GOOS=linux GOARCH=amd64 CGO_ENABLED=1 wails build` | `syha` (ELF) |
| Debian (ARM64) | `GOOS=linux GOARCH=arm64 CGO_ENABLED=1 wails build` | `syha` (ELF) |
| Ubuntu (x64) | `GOOS=linux GOARCH=amd64 CGO_ENABLED=1 wails build` | `syha` (ELF) |
| 麒麟 OS (x64) | `GOOS=linux GOARCH=amd64 CGO_ENABLED=1 wails build` | `syha` (ELF) |
| 麒麟 OS (ARM64) | `GOOS=linux GOARCH=arm64 CGO_ENABLED=1 wails build` | `syha` (ELF) |

> **注意**：Linux 目标构建需要使用 `CGO_ENABLED=1` 并安装对应的 C 编译工具链（`gcc` + `gtk3-dev` + `webkit2gtk-4.1-dev`）。ARM64 交叉编译需要安装 `gcc-aarch64-linux-gnu`。

### 12.5 打包与分发

| 平台 | 打包格式 | 安装方式 |
|------|---------|---------|
| Windows | 免安装 `.zip` / `.msi` 安装包 | 解压即用 / 双击安装 |
| Debian | `.deb` 包 | `sudo dpkg -i syha_*.deb` |
| Ubuntu | `.deb` 包 | `sudo dpkg -i syha_*.deb` |
| 麒麟 OS | `.deb` 包 | `sudo dpkg -i syha_*.deb` |

`.deb` 包自动声明依赖（`libgtk-3-0`, `libwebkit2gtk-4.1-0`），安装时由 `apt` 自动解决依赖。

### 12.6 麒麟 OS 适配要点

1. **WebKit 版本兼容**：麒麟 OS V10 SP1 默认 WebKitGTK 版本较老（2.34.x），需通过编译标签 `webkit2_40` 降级适配，或从麒麟源安装 `libwebkit2gtk-4.1` 更新版本
2. **UKUI 桌面适配**：UKUI 基于 GTK3，与 GNOME 桌面环境兼容，窗口行为一致
3. **国产芯片支持**：
   - 飞腾 FT-2000/4、D2000（ARM64）：使用 `GOARCH=arm64` 编译
   - 鲲鹏 920（ARM64）：使用 `GOARCH=arm64` 编译
   - 海光（x86_64）：使用 `GOARCH=amd64` 编译
4. **系统字体**：确保 UKUI 系统字体路径包含在代码沙箱的字体回退列表中
5. **输入法兼容**：测试 UKUI 默认输入法框架（fcitx）与 WebKit 的兼容性

---

## 13. 构建与部署

### 13.1 构建系统

使用 **Makefile** 管理构建，支持平台目标：

| 命令 | 说明 |
|------|------|
| `make build` | 构建当前平台生产版本 |
| `make build-windows` | 构建 Windows x64 版本 |
| `make build-linux-amd64` | 构建 Linux x64 版本（Debian/Ubuntu/麒麟OS） |
| `make build-linux-arm64` | 构建 Linux ARM64 版本（飞腾/鲲鹏） |
| `make build-all` | 构建所有平台版本 |
| `make dev` | 启动开发模式（wails dev） |
| `make test` | 运行测试 |
| `make ci` | CI 构建（lint + test + build） |
| `make lint` | 代码检查 |
| `make clean` | 清理构建产物 |
| `make package-deb` | 打包 `.deb` 安装包 |

### 13.2 构建产物

```
build/
├── appicon.png                 # 应用图标
├── windows/                    # Windows 构建产物
│   └── syha.exe
├── linux-amd64/                # Linux x64 构建产物
│   └── syha                    # ELF 二进制
├── linux-arm64/                # Linux ARM64 构建产物
│   └── syha                    # ELF 二进制
├── packages/                   # 打包产物
│   ├── syha_{version}_amd64.deb
│   └── syha_{version}_arm64.deb
└── bin/                        # 编译输出 + 运行时数据
    ├── syha (或 syha.exe)
    └── syha-data/              # 运行时数据目录
```

### 13.3 入口点

| 入口 | 文件 | 用途 |
|------|------|------|
| Wails 入口 | `main.go` | `wails build` / `wails dev` 使用，跨平台统一入口 |
| Go 原生入口 | `cmd/syha/main.go` | `go build` 使用（需 `desktop,production` 编译标签），支持平台特定初始化 |

> 两个入口点执行相同的启动流程：初始化日志 → 创建数据目录 → 加载配置 → 初始化数据库 → 创建 Handler → 启动 Wails。Linux 平台额外检测桌面环境类型（X11/Wayland）以适配剪贴板功能。

---

## 14. 测试策略

### 14.1 前端测试

- **框架**：Vitest + jsdom
- **测试范围**：
  - `useChatStore.test.ts` — 聊天状态管理
  - `useSessionStore.test.ts` — 会话状态管理
  - `useUIStore.test.ts` — UI 状态管理

### 14.2 后端测试

- **框架**：Go 原生 `testing` 包
- **覆盖范围**：
  - 工具执行逻辑
  - 安全扫描规则
  - 配置加载与合并
  - 技能匹配算法

### 14.3 跨平台兼容性测试

| 测试类型 | 覆盖平台 | 说明 |
|---------|---------|------|
| **单元测试** | 全部 | Go test 和 Vitest 在所有目标平台运行 |
| **Shell 适配测试** | Windows / Linux | 验证 cmd.exe 和 /bin/sh 命令执行正确性 |
| **剪贴板测试** | Windows / X11 / Wayland | 验证不同桌面环境的剪贴板读写 |
| **文件路径测试** | Windows / Linux | 验证跨平台路径分隔符和权限处理 |
| **代码沙箱测试** | Windows / Linux | 验证 Python/JS/Shell 在各平台的沙箱执行 |
| **麒麟 OS 专项** | 麒麟 OS V10 | UKUI 桌面兼容性、输入法兼容、国产芯片运行验证 |

### 14.4 集成调试

- 内置 **TestPanel** 测试面板，用于开发阶段的集成测试
- 结构化 Trace 事件可用于 E2E 测试验证

---

## 15. 附录

### 15.1 项目目录结构

```
syhaCopilot/
└── syha-app/
    ├── main.go                  # Wails 应用入口
    ├── go.mod / go.sum          # Go 模块定义
    ├── Makefile                 # 构建系统
    ├── wails.json               # Wails 项目配置
    ├── cmd/syha/main.go         # Go 原生构建入口
    ├── build/                   # 构建产物与资源
    │   ├── appicon.png
    │   ├── windows/             # Windows 构建产物
    │   ├── linux-amd64/         # Linux x64 构建产物 (Debian/Ubuntu/麒麟OS)
    │   ├── linux-arm64/         # Linux ARM64 构建产物 (飞腾/鲲鹏)
    │   └── packages/            # 安装包 (.deb / .msi)
    ├── frontend/                # React + TypeScript 前端
    │   ├── package.json
    │   ├── tsconfig.json
    │   ├── vite.config.ts
    │   ├── index.html
    │   ├── src/
    │   │   ├── main.tsx         # React 入口
    │   │   ├── App.tsx          # 根组件
    │   │   ├── components/      # UI 组件
    │   │   ├── stores/          # Zustand 状态管理
    │   │   ├── types/           # TypeScript 类型定义
    │   │   ├── utils/           # API 桥接、工具函数
    │   │   └── styles/          # CSS 样式
    │   └── wailsjs/             # 自动生成的 Wails JS 绑定
    ├── internal/                # Go 后端核心模块
    │   ├── api/handler.go       # Wails JS Bridge 入口
    │   ├── agent/               # 智能体引擎
    │   │   ├── agent.go         # 单智能体工具调用循环
    │   │   ├── orchestrator.go  # 多智能体编排器
    │   │   ├── manager.go       # 智能体定义管理
    │   │   └── trace.go         # 执行追踪
    │   ├── tool/                # 工具系统
    │   │   ├── registry.go      # 工具注册表
    │   │   ├── file_tools.go    # 文件操作工具
    │   │   ├── shell_tool.go    # Shell 执行工具
    │   │   ├── code_exec_tool.go # 代码执行工具
    │   │   ├── http_tool.go     # HTTP 请求工具
    │   │   ├── clipboard_tool.go # 剪贴板工具
    │   │   ├── system_tool.go   # 系统信息工具
    │   │   ├── schedule_tool.go # 定时任务工具
    │   │   ├── dep_tool.go      # 依赖管理工具
    │   │   ├── skill_save_tool.go # 技能保存工具
    │   │   ├── skill_list_tool.go # 技能列表工具
    │   │   ├── skill_run_tool.go  # 技能执行工具
    │   │   ├── agent_create_tool.go # 智能体创建工具
    │   │   └── agent_list_tool.go   # 智能体列表工具
    │   ├── config/config.go     # 配置管理
    │   ├── db/db.go             # SQLite 数据库
    │   ├── memory/manager.go    # 记忆管理
    │   ├── security/scanner.go  # 安全扫描器
    │   ├── codeexec/executor.go # 代码执行沙箱
    │   ├── filesys/file_manager.go # 文件系统管理
    │   ├── dependency/manager.go # 依赖管理
    │   ├── mcp/client.go        # MCP 客户端
    │   ├── skill/manager.go     # 技能管理
    │   ├── logging/logger.go    # 结构化日志
    │   └── models/              # 数据模型
    │       ├── agent.go
    │       ├── skill.go
    │       ├── memory.go
    │       ├── message.go
    │       └── session.go
    └── scripts/                 # 辅助脚本
```

### 15.2 关键依赖

| 依赖 | 版本 | 用途 |
|------|------|------|
| Wails v2 | — | 桌面应用框架 |
| langchaingo | v0.1.12 | AI Agent 框架（LangChain Go 实现） |
| modernc.org/sqlite | — | Pure Go SQLite 驱动 |
| gopkg.in/yaml.v3 | — | YAML 解析（技能/智能体定义） |
| robfig/cron/v3 | — | Cron 定时任务 |
| gopsutil | — | 系统信息采集 |
| uuid | — | ID 生成 |
| React | 18.x | 前端 UI 框架 |
| Zustand | — | 前端状态管理 |
| Vite | 5.x | 前端构建工具 |
| react-markdown | — | Markdown 渲染 |
| rehype-highlight | — | 代码语法高亮 |
| lucide-react | — | 图标库 |
| Vitest | — | 前端测试框架 |

### 15.3 平台特定依赖补充

| 平台 | 额外系统依赖 | 说明 |
|------|------------|------|
| Windows | WebView2 Runtime | Win10 1809+ 内置，Win10 早期版本需安装 |
| Debian | `libgtk-3-0`, `libwebkit2gtk-4.1-0` | apt 安装 |
| Ubuntu | `libgtk-3-0`, `libwebkit2gtk-4.1-0` | apt 安装，22.04+ 内置 4.1 |
| 麒麟 OS | `libgtk-3-0`, `libwebkit2gtk-4.0-0` 或 `4.1` | 视版本而定，麒麟源获取 |

### 15.4 术语表

| 术语 | 说明 |
|------|------|
| **SYHA** | Smart Your Helpful Assistant，产品名称 |
| **Wails** | 使用 Go + WebView2 构建桌面应用的框架 |
| **langchaingo** | LangChain 的 Go 语言实现，提供 LLM 工具调用框架 |
| **MCP** | Model Context Protocol，用于接入外部工具服务的标准协议 |
| **Skill** | 可复用的能力单元，包含触发关键词和系统提示词模板 |
| **Agent** | 智能体定义，指定角色、系统提示词和工具集 |
| **Orchestrator** | 多智能体编排器，实现 Plan → Dispatch → Collect → Reflect → Synthesize 流水线 |
| **Trace** | 执行追踪事件，记录 Agent 执行全过程的细节 |
| **Reasoning** | LLM 的推理过程文本，在调用工具前的思考 |
| **Tool Call Loop** | 工具调用循环，LLM 反复推理→调用工具→获取结果直到得到最终答案 |
| **Repetition Detection** | 重复检测，识别 LLM 反复调用相同工具+参数的循环 |

---

> **文档结束**  
> 本文档基于 `d:/workspace/syhaCopilot/syha-app` 源代码分析编写，完整描述了 SYHA Copilot 的产品功能、技术架构、安全设计和数据流。如有功能变更，请及时更新本文档。
