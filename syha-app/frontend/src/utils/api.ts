// Wails v2 JS Bridge — 直接调用运行时注册的绑定方法
//
// 架构说明:
//   Wails v2.12.0 运行时在 window.go.<package>.<Struct> 上注册绑定方法。
//   package = api, struct = Handler → window.go.api.Handler
//
//   Go Handler 方法已移除 context.Context 参数，改用内部存储的 h.ctx。
//   JS 端只需传递业务参数，与 Go 方法签名一一对应。

import type {
  Session, Message, MCPServer, Skill, AppConfig, ModelConfig, Memory,
  TestConnectionResult, EmailTestResult,
} from '@/types';

// ==================== Auto-detect Wails Binding ====================

function discoverBinding(): any {
  if (typeof window === 'undefined') return null;
  const w = window as any;
  if (!w.go) return null;

  // Wails v2.12.0 runtime path: window.go.<package>.<Struct>
  // package = api, struct = Handler → window.go.api.Handler
  const binding = w.go?.api?.Handler;
  if (binding && typeof binding === 'object' && typeof binding.GetSessions === 'function') {
    return binding;
  }
  return null;
}

let _cachedBinding: any | null | undefined = undefined;
function getBinding(): any {
  if (_cachedBinding !== undefined) return _cachedBinding;
  _cachedBinding = discoverBinding();
  return _cachedBinding;
}

// ==================== Runtime Diagnostic Info ====================

export interface RuntimeDiagnostic {
  available: boolean;
  missingParts: string[];
  hint: string;
  detail: string;
}

export function diagnoseRuntime(): RuntimeDiagnostic {
  if (typeof window === 'undefined') {
    return {
      available: false,
      missingParts: ['window'],
      hint: '运行环境异常',
      detail: 'window 对象不可用，当前不在浏览器或 WebView 环境中。请确认以桌面应用方式启动（双击 syha.exe）。',
    };
  }

  const w = window as any;

  if (!w.go) {
    return {
      available: false,
      missingParts: ['window.go'],
      hint: 'Wails runtime.js 未加载',
      detail: '缺少 Wails 运行时脚本。请确保以桌面应用方式运行（双击 syha.exe），而非在浏览器中打开。',
    };
  }

  const binding = getBinding();

  if (binding) {
    return { available: true, missingParts: [], hint: '', detail: 'Wails 运行时已就绪' };
  }

  const goChildren = Object.keys(w.go).filter(k => k !== 'main').join(', ');
  const detail = goChildren
    ? `window.go 已加载，但其下只找到: [${goChildren}]，未找到 Handler 绑定。`
    : 'window.go 已加载，但其下无任何命名空间。';

  return {
    available: false,
    missingParts: ['window.go.api.Handler'],
    hint: 'Go 后端 Handler 绑定失败',
    detail: [
      detail,
      '',
      '可能原因及修复：',
      '1. Wails CLI 版本与 go.mod 不一致 → 执行 `wails version` 和检查 go.mod',
      '2. 绑定文件过期 → 执行 `wails generate module` 重新生成',
      '3. Go 后端启动异常 → 查看 syha-server.log',
      '4. 确认以桌面应用方式启动（双击 syha.exe），而非在浏览器中访问',
    ].join('\n'),
  };
}

// ==================== Wails Runtime Detection ====================

export function isWails(): boolean {
  return getBinding() !== null;
}

// ==================== Wails Bridge ====================

// Methods that return arrays — null results from Go (nil slice) are normalized to []
const ARRAY_METHODS = new Set([
  'GetSessions', 'GetMessages', 'ListSkills', 'GetMemories',
  'GetMCPServers', 'ListTools', 'SearchMemories', 'ListAgents',
]);

async function callRaw<T>(method: string, ...bizArgs: any[]): Promise<T> {
  const binding = getBinding();
  if (!binding) {
    const diag = diagnoseRuntime();
    throw new Error(`Wails 运行时不可用 — ${diag.hint}。${diag.detail}`);
  }

  const fn = binding[method];
  if (typeof fn !== 'function') {
    throw new Error(`方法 ${method} 未在 Handler 上注册`);
  }

  try {
    const result = await fn(...bizArgs);
    // Go nil slices serialize as null — normalize to [] for safe iteration
    if (result === null && ARRAY_METHODS.has(method)) {
      return [] as unknown as T;
    }
    return result as T;
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    throw new Error(`调用 ${method} 失败: ${msg}`);
  }
}

async function callAPI<T>(method: string, ...args: any[]): Promise<T> {
  try {
    const result = await callRaw<T>(method, ...args);
    setConnectionStatus('wails');
    return result;
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    throw new Error(`调用 ${method} 失败: ${msg}`);
  }
}

// ==================== Connection Status ====================

type ConnectionStatus = 'wails' | 'offline';

let currentStatus: ConnectionStatus = 'offline';

function setConnectionStatus(status: ConnectionStatus) {
  if (currentStatus !== status) {
    currentStatus = status;
    if (typeof window !== 'undefined') {
      window.dispatchEvent(new CustomEvent('syha:connection-change', {
        detail: { status },
      }));
    }
  }
}

// ==================== Go → Frontend field mapping ====================
// Go models use snake_case JSON keys (e.g. session_id, message_id)
// Frontend types expect camelCase/short keys (e.g. id, name).
// These helpers normalize Wails bridge responses to frontend types.

function mapSession(raw: any): Session {
  return {
    id: raw.session_id || '',
    title: raw.title || '',
    emoji: '💬',
    status: raw.is_archived ? 'archived' : 'active',
    message_count: raw.message_count || 0,
    token_count: raw.token_count || 0,
    created_at: raw.created_at || '',
    updated_at: raw.updated_at || '',
    archived: !!raw.is_archived,
  };
}

function mapMessage(raw: any): Message {
  let toolCalls = undefined;
  if (raw.tool_calls) {
    try {
      toolCalls = typeof raw.tool_calls === 'string' ? JSON.parse(raw.tool_calls) : raw.tool_calls;
    } catch { /* ignore */ }
  }
  let traceSteps = undefined;
  if (raw.trace_steps) {
    try {
      traceSteps = typeof raw.trace_steps === 'string' ? JSON.parse(raw.trace_steps) : raw.trace_steps;
    } catch { /* ignore */ }
  }
  // Normalize role: Go uses "assistant", frontend expects "syha"
  const role = raw.role === 'assistant' ? 'syha' : (raw.role || 'user');
  return {
    id: raw.message_id || '',
    session_id: raw.session_id || '',
    role,
    content: raw.content || '',
    created_at: raw.created_at || '',
    tool_calls: toolCalls,
    trace_steps: traceSteps,
    reasoning: raw.reasoning || undefined,
    system_prompt: raw.system_prompt || undefined,
    thinking: undefined,
    code_blocks: undefined,
  };
}

function mapMCPServer(raw: any): MCPServer {
  return {
    id: raw.server_id || '',
    name: raw.server_name || '',
    url: raw.url || '',
    transport: raw.transport || 'stdio',
    status: 'disconnected',
    tools: [],
    error_msg: undefined,
  };
}

function mapMemory(raw: any): Memory {
  return {
    id: raw.memory_id || '',
    content: raw.content || '',
    category: raw.memory_type || '',
    created_at: raw.created_at || '',
  };
}

function mapSkillSummary(raw: any): Skill {
  return {
    id: raw.skill_id || '',
    name: raw.skill_name || '',
    icon: '🧩',
    description: raw.skill_description || '',
    version: raw.skill_version || '1.0.0',
    protocol_version: '1.0',
    category: raw.skill_category || '',
    chain_type: raw.chain_type || 'llm_chain',
    tags: raw.skill_tags || [],
    trigger_keywords: raw.skill_trigger_keywords || [],
    system_prompt: raw.prompt_template || raw.skill_system_prompt || '',
    tools: raw.skill_tools || [],
    code_template: '',
    usage_count: raw.usage_count || 0,
    success_rate: raw.success_rate || 0,
    active: true,
    source: raw.skill_source || 'auto_created',
  };
}

function mapSkill(raw: any): Skill {
  return {
    id: raw.skill_id || '',
    name: raw.skill_name || '',
    icon: '🧩',
    description: raw.skill_description || '',
    version: raw.skill_version || '1.0.0',
    protocol_version: '1.0',
    category: raw.skill_category || '',
    chain_type: raw.chain_type || 'llm_chain',
    tags: raw.skill_tags || [],
    trigger_keywords: raw.skill_trigger_keywords || [],
    system_prompt: raw.prompt_template || raw.skill_system_prompt || '',
    tools: raw.skill_tools || [],
    code_template: '',
    usage_count: raw.usage_count || 0,
    success_rate: raw.success_rate || 0,
    active: true,
  };
}

/** Maps frontend Skill type to Go models.Skill JSON format (LangChain Hub compatible) */
function skillToGo(s: Skill): any {
  return {
    skill_id: s.id,
    skill_name: s.name,
    skill_version: s.version,
    skill_description: s.description,
    skill_category: s.category,
    chain_type: s.chain_type || 'llm_chain',
    prompt_template: s.system_prompt || '',   // LangChain Hub: prompt_template is the primary field
    input_variables: ['input'],
    output_variables: ['output'],
    skill_tags: s.tags || [],
    skill_trigger_keywords: s.trigger_keywords || [],
    skill_system_prompt: s.system_prompt || '',  // Legacy compatibility
    skill_tools: s.tools || [],
    skill_source: s.source || 'manual',
    input_keys: ['input'],
    output_keys: ['output'],
    skill_parameters: [],
    skill_examples: [],
    skill_dependencies: {},
    usage_count: s.usage_count || 0,
    success_rate: s.success_rate || 0,
  };
}

// ==================== langchaingo Agent Events ====================

/**
 * Agent action event emitted during tool execution.
 * Maps to schema.AgentAction from langchaingo.
 * Event name: "agent:progress"
 */
export interface AgentProgressEvent {
  Tool: string;
  ToolInput: string;
  Log: string;
  ToolID: string;
}

/** Security confirmation request from the Go backend (agent:confirm_required). */
export interface ConfirmRequest {
  call_id: string;
  tool_name: string;
  tool_input: string;
  reason: string;
}

type AgentEventCallbacks = {
  /** Called for each tool invocation step (agent:progress) */
  onProgress?: (event: AgentProgressEvent) => void;
  /** Called with each streaming answer token (agent:answer) */
  onAnswer?: (token: string) => void;
  /** Called on error (agent:error) */
  onError?: (error: string) => void;
  /** Called when task is stopped or completed (agent:stopped) */
  onStopped?: (sessionID: string) => void;
  /** Called when a new task starts — frontend should reset task panel state (agent:task_reset) */
  onTaskReset?: (sessionID: string) => void;
  /** Called for each agent reasoning event (agent:reasoning) — deep thinking / inference */
  onReasoning?: (reasoning: string) => void;
  /** Called for detailed trace events (agent:trace) — phase-by-phase execution */
  onTrace?: (traceJSON: string) => void;
  /** Called for task-level structure events (agent:task_info) — worker creation, completion, etc. */
  onTaskInfo?: (infoJSON: string) => void;
  /** Called for deep-thinking streaming content (agent:think) — R1 reasoning_content */
  onThink?: (think: string) => void;
  /** Called for lightweight status phase updates (agent:status) — "planning", "worker running", etc. */
  onStatus?: (statusJSON: string) => void;
  /** Called when a high-risk tool operation requires user confirmation (agent:confirm_required) */
  onConfirmRequired?: (req: ConfirmRequest) => void;
  /** Called when browser login is detected (agent:login_required) */
  onLoginRequired?: (url: string) => void;
  /** Called when browser login is completed (agent:login_complete) */
  onLoginComplete?: () => void;
};

/**
 * Subscribe to real-time langchaingo Agent events from the Go backend.
 * Returns an unsubscribe function.
 *
 * Events emitted by Go Handler:
 *   "agent:progress" → string (JSON of AgentAction)
 *   "agent:answer"   → string (partial answer token)
 *   "agent:error"    → string (error message)
 *   "agent:stopped"  → string (sessionID)
 */
export function subscribeAgentEvents(
  sessionID: string,
  callbacks: AgentEventCallbacks,
): () => void {
  if (typeof window === 'undefined') return () => {};

  const w = window as any;
  const runtime = w.runtime;
  if (!runtime || !runtime.EventsOn) {
    console.warn('[api] Wails runtime.Events not available');
    return () => {};
  }

  const handlers: Array<{ event: string; fn: (...args: any[]) => void }> = [];

  if (callbacks.onProgress) {
    const fn = (data: string) => {
      try {
        const parsed: AgentProgressEvent = typeof data === 'string' ? JSON.parse(data) : data;
        console.log('[api-events] agent:progress', JSON.stringify({ tool: parsed.Tool, log: parsed.Log?.slice(0, 80) }));
        callbacks.onProgress!(parsed);
      } catch { /* ignore parse errors */ }
    };
    runtime.EventsOn('agent:progress', fn);
    handlers.push({ event: 'agent:progress', fn });
  }

  if (callbacks.onAnswer) {
    const fn = (token: string) => {
      callbacks.onAnswer!(token);
    };
    runtime.EventsOn('agent:answer', fn);
    handlers.push({ event: 'agent:answer', fn });
  }

  if (callbacks.onError) {
    const fn = (error: string) => {
      callbacks.onError!(error);
    };
    runtime.EventsOn('agent:error', fn);
    handlers.push({ event: 'agent:error', fn });
  }

  if (callbacks.onStopped) {
    const fn = (sID: string) => {
      console.log('[api-events] agent:stopped', 'session:', sID, 'current:', sessionID, 'match:', sID === sessionID);
      if (sID !== sessionID) return;
      callbacks.onStopped!(sID);
    };
    runtime.EventsOn('agent:stopped', fn);
    handlers.push({ event: 'agent:stopped', fn });
  }

  if (callbacks.onTaskReset) {
    const fn = (sID: string) => {
      console.log('[api-events] agent:task_reset', 'session:', sID, 'current:', sessionID, 'match:', sID === sessionID);
      if (sID !== sessionID) return;
      callbacks.onTaskReset!(sID);
    };
    runtime.EventsOn('agent:task_reset', fn);
    handlers.push({ event: 'agent:task_reset', fn });
  }

  if (callbacks.onReasoning) {
    const fn = (reasoning: string) => {
      callbacks.onReasoning!(reasoning);
    };
    runtime.EventsOn('agent:reasoning', fn);
    handlers.push({ event: 'agent:reasoning', fn });
  }

  if (callbacks.onTrace) {
    const fn = (traceJSON: string) => {
      // Filter by session_id if present in the trace JSON
      try {
        const parsed = JSON.parse(traceJSON);
        if (parsed.session_id && parsed.session_id !== sessionID) {
          console.log('[api-events] agent:trace FILTERED (wrong session)', parsed.session_id, '!=', sessionID);
          return;
        }
        console.log('[api-events] agent:trace', JSON.stringify({
          phase: parsed.phase, worker_id: parsed.worker_id, is_multi: parsed.is_multi_agent,
          tool: parsed.tool_name, content_len: parsed.content?.length, iteration: parsed.iteration
        }));
      } catch { /* pass through if unparseable */ }
      callbacks.onTrace!(traceJSON);
    };
    runtime.EventsOn('agent:trace', fn);
    handlers.push({ event: 'agent:trace', fn });
  }

  if (callbacks.onTaskInfo) {
    const fn = (infoJSON: string) => {
      // Filter by session_id if present
      try {
        const parsed = JSON.parse(infoJSON);
        console.log('[api-events] agent:task_info', JSON.stringify({
          phase: parsed.phase, worker_count: parsed.worker_count, is_multi: parsed.is_multi_agent,
          worker_id: parsed.worker_id, worker_role: parsed.worker_role, session_id: parsed.session_id
        }));
        if (parsed.session_id && parsed.session_id !== sessionID) return;
      } catch { /* pass through */ }
      callbacks.onTaskInfo!(infoJSON);
    };
    runtime.EventsOn('agent:task_info', fn);
    handlers.push({ event: 'agent:task_info', fn });
  }

  if (callbacks.onThink) {
    const fn = (think: string) => {
      callbacks.onThink!(think);
    };
    runtime.EventsOn('agent:think', fn);
    handlers.push({ event: 'agent:think', fn });
  }

  if (callbacks.onStatus) {
    const fn = (statusJSON: string) => {
      // Filter by session_id
      try {
        const parsed = JSON.parse(statusJSON);
        if (parsed.session_id && parsed.session_id !== sessionID) return;
      } catch { /* pass through */ }
      callbacks.onStatus!(statusJSON);
    };
    runtime.EventsOn('agent:status', fn);
    handlers.push({ event: 'agent:status', fn });
  }

  if (callbacks.onConfirmRequired) {
    const fn = (data: string) => {
      try {
        const req: ConfirmRequest = typeof data === 'string' ? JSON.parse(data) : data;
        console.log('[api-events] agent:confirm_required', JSON.stringify({
          call_id: req.call_id, tool: req.tool_name, reason: req.reason
        }));
        callbacks.onConfirmRequired!(req);
      } catch { /* ignore parse errors */ }
    };
    runtime.EventsOn('agent:confirm_required', fn);
    handlers.push({ event: 'agent:confirm_required', fn });
  }

  if (callbacks.onLoginRequired) {
    const fn = (url: string) => {
      console.log('[api-events] agent:login_required', url);
      callbacks.onLoginRequired!(url);
    };
    runtime.EventsOn('agent:login_required', fn);
    handlers.push({ event: 'agent:login_required', fn });
  }

  if (callbacks.onLoginComplete) {
    const fn = () => {
      console.log('[api-events] agent:login_complete');
      callbacks.onLoginComplete!();
    };
    runtime.EventsOn('agent:login_complete', fn);
    handlers.push({ event: 'agent:login_complete', fn });
  }

  return () => {
    for (const h of handlers) {
      try {
        runtime.EventsOff(h.event, h.fn);
      } catch {
        // ignore cleanup errors
      }
    }
  };
}

// ==================== Public API ====================
// Methods map 1:1 to Go Handler public methods.
// Go method names are PascalCase (Wails binding convention).

export const api = {
  // Error logging — stubs to console since Go Handler doesn't expose LogError
  logError: (source: string, message: string) => {
    console.error(`[${source}]`, message);
  },

  // ---- Session Management ----
  getSessions: async () => {
    const raw = await callAPI<any[]>('GetSessions');
    return (raw || []).map(mapSession);
  },
  createSession: async (title: string) => {
    const raw = await callAPI<any>('CreateSession', title);
    return mapSession(raw);
  },
  deleteSession: (id: string) => callAPI<void>('DeleteSession', id),
  deleteAllSessions: () => callAPI<string>('DeleteAllSessions'),

  // ---- Chat / Agent Interaction ----
  getMessages: async (sessionID: string) => {
    const raw = await callAPI<any[]>('GetMessages', sessionID);
    return (raw || []).map(mapMessage);
  },
  /** SendMessage runs the agent. Returns final answer text. Events stream via agent:answer / agent:progress. */
  sendMessage: (sessionID: string, content: string) =>
    callAPI<string>('SendMessage', sessionID, content),
  /** Stop the currently running agent task for this session. */
  stopTask: (sessionID: string) => callAPI<void>('StopTask', sessionID),
  /** Confirm or deny a high-risk tool operation that requires user approval. */
  confirmToolCall: (callID: string, approved: boolean) =>
    callAPI<void>('ConfirmToolCall', callID, approved),
  /** Delete a single message from a session (removes from DB and UI). */
  deleteMessage: (sessionID: string, messageID: string) =>
    callAPI<void>('DeleteMessage', sessionID, messageID),
  /** Clear all messages for a session (preserves the session itself). */
  clearHistory: (sessionID: string) => callAPI<void>('ClearHistory', sessionID),

  // Subscribe to agent events
  subscribeAgentEvents,

  // ---- MCP Management ----
  getMCPServers: async () => {
    const raw = await callAPI<any[]>('GetMCPServers');
    return (raw || []).map(mapMCPServer);
  },
  addMCPServer: (server: MCPServer) => callAPI<void>('AddMCPServer', server),
  removeMCPServer: (id: string) => callAPI<void>('RemoveMCPServer', id),

  // ---- Skill Management ----
  listSkills: async () => {
    const raw = await callAPI<any[]>('ListSkills');
    return (raw || []).map(mapSkillSummary);
  },
  getSkill: async (id: string) => {
    const raw = await callAPI<any>('GetSkill', id);
    return mapSkill(raw);
  },
  createSkill: (skill: Skill) => callAPI<void>('CreateSkill', skillToGo(skill)),
  updateSkill: (id: string, skill: Skill) => callAPI<void>('UpdateSkill', id, skillToGo(skill)),
  deleteSkill: (id: string) => callAPI<void>('DeleteSkill', id),
  exportSkill: (id: string) => callAPI<string>('ExportSkill', id),
  importSkill: (jsonData: string) => callAPI<Skill>('ImportSkill', jsonData),

  // ---- Memory Management ----
  getMemories: async (memType?: string) => {
    const raw = await callAPI<any[]>('GetMemories', memType || '');
    return (raw || []).map(mapMemory);
  },
  searchMemories: async (query: string, topK: number) => {
    const raw = await callAPI<any[]>('SearchMemories', query, topK);
    // Go returns []MemorySearchResult { memory: {...}, score: ... } — extract .memory
    return (raw || []).map((r: any) => mapMemory(r.memory || r));
  },
  forgetMemory: (memoryID: string) => callAPI<void>('ForgetMemory', memoryID),
  /** Deactivate all long-term memories at once. */
  forgetAllMemories: () => callAPI<void>('ForgetAllMemories'),

  // ---- Configuration ----
  getConfig: () => callAPI<AppConfig>('GetConfig'),
  updateConfig: (cfg: AppConfig) => callAPI<void>('UpdateConfig', cfg),

  // ---- Multi-Model Management ----
  addModel: (m: ModelConfig) => callAPI<AppConfig>('AddModel', m),
  removeModel: (modelID: string) => callAPI<AppConfig>('RemoveModel', modelID),
  setActiveModel: (modelID: string) => callAPI<AppConfig>('SetActiveModel', modelID),
  updateModelConfig: (modelID: string, m: ModelConfig) => callAPI<AppConfig>('UpdateModelConfig', modelID, m),

  // ---- Connection Tests ----
  testEnterpriseGateway: (modelID: string) => callAPI<TestConnectionResult>('TestEnterpriseGateway', modelID),
  testDeepSeekConnection: (modelID: string) => callAPI<TestConnectionResult>('TestDeepSeekConnection', modelID),
  testProxyConnection: () => callAPI<TestConnectionResult>('TestProxyConnection'),

  // ---- Agent Management (LangChain-compatible persistent storage) ----
  listAgents: () => callAPI<any[]>('ListAgents'),
  getAgent: (id: string) => callAPI<any>('GetAgent', id),
  createAgent: (agent: any) => callAPI<void>('CreateAgent', agent),
  updateAgent: (id: string, agent: any) => callAPI<void>('UpdateAgent', id, agent),
  deleteAgent: (id: string) => callAPI<void>('DeleteAgent', id),

  // ---- Browser Automation ----
  /** Confirm that the user has completed manual login in the browser. */
  confirmBrowserLogin: () => callAPI<void>('ConfirmBrowserLogin'),
  /** Cancel the browser login prompt. */
  cancelBrowserLogin: () => callAPI<void>('CancelBrowserLogin'),
  /** Get the current browser status (running, page info, login state). */
  getBrowserStatus: () => callAPI<any>('GetBrowserStatus'),
  /** Launch the browser in visible (non-headless) mode. Opens a separate Chromium window. */
  launchVisibleBrowser: () => callAPI<any>('LaunchVisibleBrowser'),
  /** Navigate the visible browser to a URL. */
  openBrowserPage: (url: string) => callAPI<any>('OpenBrowserPage', url),
  /** Shut down the visible browser window. */
  shutdownBrowser: () => callAPI<any>('ShutdownBrowser'),

  // ---- DEPRECATED: methods not available on current Go Handler ----
  // These stubs prevent UI crashes in tabs that reference old functionality.
  getAgentConfigs: (_filter?: string) => Promise.resolve([] as any[]),
  addAgentConfig: (_agent: any) => Promise.reject(new Error('请使用 createAgent 代替')),
  deleteAgentConfig: (_id: string) => Promise.reject(new Error('请使用 deleteAgent 代替')),
  getSecurityRecords: (_filter?: string) => Promise.resolve([] as any[]),
  getSecurityRules: () => Promise.resolve({ rules: [] }),

  // ---- Email ----
  /** Test email connection (both receive and send). */
  testEmailConnection: () => callAPI<EmailTestResult>('TestEmailConnection'),
};
