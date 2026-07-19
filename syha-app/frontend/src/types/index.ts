// Core types for syha frontend application

export interface Session {
  id: string;
  title: string;
  emoji: string;
  status: 'active' | 'running' | 'archived';
  message_count: number;
  token_count: number;
  created_at: string;
  updated_at: string;
  archived: boolean;
}

export interface Thinking {
  plan: string;
  execution: string;
  reflection: string;
  confidence: number;
  duration_ms: number;
}

export interface ToolCall {
  id: string;
  tool_name: string;
  input: string;
  output: string;
  status: 'success' | 'error' | 'running' | 'done' | 'blocked';
  duration_ms: number;
}

export interface CodeBlock {
  language: string;
  code: string;
  output?: string;
  status: 'success' | 'error' | 'running' | 'idle';
  line_count: number;
}

export interface TraceStep {
  id: string;
  phase: string;           // plan/dispatch/worker_reasoning/reflection/synthesis etc.
  timestamp: string;
  iteration?: number;
  worker_id?: string;
  worker_role?: string;
  content?: string;        // reasoning text / plan / reflection
  tool_name?: string;
  tool_input?: string;
  tool_output?: string;
  tool_error?: string;
  duration_ms?: number;
  plan?: Array<{ id: string; role: string; description: string }>;
  worker_results?: Record<string, string>;
  worker_count?: number;
  is_multi_agent?: boolean;
  session_id?: string;
  reflection?: string;
}

export interface Message {
  id: string;
  session_id: string;
  role: 'user' | 'syha' | 'system';
  content: string;
  thinking?: Thinking;
  tool_calls?: ToolCall[];
  code_blocks?: CodeBlock[];
  /** Detailed phase-by-phase trace steps from agent execution */
  trace_steps?: TraceStep[];
  /** Accumulated reasoning/thinking content from the LLM */
  reasoning?: string;
  /** The full system prompt sent to the LLM for this request */
  system_prompt?: string;
  created_at: string;
}

export interface TaskStep {
  name: string;
  status: 'done' | 'running' | 'pending' | 'error';
  duration_ms: number;
  sub_agent?: string;
}

export interface LogEntry {
  timestamp: string;
  message: string;
  level: 'info' | 'warn' | 'error' | 'debug';
}

export interface Task {
  id: string;
  session_id: string;
  name: string;
  progress: number;
  elapsed_ms: number;
  estimated_ms: number;
  steps: TaskStep[];
  logs: LogEntry[];
  created_at: string;
}

export interface WorkflowStep {
  description: string;
  status: string;
  result?: string;
}

export interface WorkflowNode {
  id: string;
  name: string;
  status: 'done' | 'running' | 'pending' | 'error';
  duration_ms: number;
  input: string;
  output: string;
  tool_calls?: ToolCall[];
  sub_agent?: string;
  steps: WorkflowStep[];
}

export interface MCPServer {
  id: string;
  name: string;
  url: string;
  transport: 'stdio' | 'http+sse';
  status: 'connected' | 'disconnected' | 'error';
  tools: string[];
  error_msg?: string;
}

export interface AgentConfig {
  id: string;
  name: string;
  description: string;
  model: string;
  temperature: number;
  max_tools: number;
  system_prompt?: string;
  status: 'running' | 'idle' | 'stopped';
  source?: string; // "builtin" | "dynamic" | "auto_created"
}

export interface Skill {
  id: string;
  name: string;
  icon: string;
  description: string;
  version: string;
  protocol_version: string;
  category: string;
  chain_type?: string;         // LangChain Hub: "llm_chain" | "tool_chain" | etc.
  tags: string[];
  trigger_keywords: string[];
  system_prompt: string;       // Mapped to prompt_template for LangChain Hub storage
  tools: string[];
  code_template: string;
  usage_count: number;
  success_rate: number;
  active: boolean;
  source?: string; // "builtin" | "dynamic" | "auto_created"
}

export interface Memory {
  id: string;
  content: string;
  category: string;
  created_at: string;
}

export interface SecurityRecord {
  id: string;
  command: string;
  risk_level: 'critical' | 'high' | 'medium' | 'low';
  action: 'blocked' | 'allowed' | 'confirmed';
  user_decision: string;
  timestamp: string;
}

// ---- Configuration types (aligned with Go config.Config) ----

export interface ModelConfig {
  id: string;           // unique model identifier, user-defined name
  provider: string;     // "openai-compatible" | "enterprise"
  model: string;
  base_url: string;
  api_key: string;
  temperature: number;
  max_tokens: number;
  use_proxy: boolean;
  // Enterprise gateway fields (valid when provider === "enterprise")
  gateway_url: string;
  secret_key: string;
  gateway_model: string;
  p13_account: string;
  p13_password: string;
  biz_branch_code: string;
}

export interface ProxyConfig {
  enabled: boolean;
  url: string;
  username: string;
  password: string;
  no_proxy: string;
  pip_mirror_url: string;
  npm_registry_url: string;
}

export interface AgentSettings {
  max_iterations: number;
  max_replan_rounds: number;
  max_browser_iterations: number;
  max_email_iterations: number;
  max_tokens_per_session: number;
  timeout_seconds: number;
  repetition_limit: number;
  temperature: number;
  system_prompt: string;
  return_intermediate_steps: boolean;
  enable_multi_agent: boolean;
}

export interface SecuritySettings {
  enable_security_scan: boolean;
  default_risk_level: string;
  path_whitelist: string[];
  path_blacklist: string[];
  command_blacklist: string[];
  package_whitelist: string[];
  risk_overrides: Record<string, string>;
}

export interface ExecutionSettings {
  cmd_timeout_seconds: number;
  code_timeout_seconds: number;
  max_output_bytes: number;
  work_dir_base: string;
  memory_limit_mb: number;
  python_path: string;
  node_path: string;
  // Browser automation
  enable_browser: boolean;
  browser_headless: boolean;
  browser_timeout: number;
  browser_login_timeout: number;
}

export interface EmailSettings {
  enabled: boolean;
  protocol: string;           // "imap" | "pop3"
  receive_server: string;
  receive_port: number;
  receive_tls: boolean;
  smtp_host: string;
  smtp_port: number;
  smtp_tls: boolean;
  account: string;
  password: string;
  require_auth: boolean;
  require_receive_auth: boolean;
  max_search_results: number;
}

export interface UISettings {
  theme: string;
  font_size: number;
  sidebar_width: number;
  panel_width: number;
  code_line_wrap: boolean;
  show_token_count: boolean;
}

export interface MCPServerConfigItem {
  server_id: string;
  server_name: string;
  transport: string;
  command: string;
  args: string[];
  url: string;
  headers: Record<string, string>;
  auto_start: boolean;
  enabled: boolean;
}

export interface AppConfig {
  models: ModelConfig[];
  active_model_id: string;
  agent: AgentSettings;
  security: SecuritySettings;
  execution: ExecutionSettings;
  ui: UISettings;
  proxy: ProxyConfig;
  email: EmailSettings;
  mcp_servers: MCPServerConfigItem[];
}

export type RightPanelTab = 'workspace' | 'task' | 'skill' | 'mcp' | 'agent' | 'security' | 'settings';

export interface TestConnectionResult {
  success: boolean;
  model_name: string;
  message: string;
}

export interface EmailTestResult {
  success: boolean;
  receive_ok: boolean;
  send_ok: boolean;
  receive_msg: string;
  send_msg: string;
}

export interface Toast {
  id: string;
  type: 'success' | 'error' | 'warning' | 'info';
  message: string;
}

export interface SessionGroup {
  label: string;
  sessions: Session[];
}

/** Dynamic phase section shown in chat during agent execution. */
export interface PhaseSection {
  id: string;
  phaseGroup: string;       // e.g. "planning", "skill_exec", "tool_exec", "cli_exec", "code_exec", "worker_exec", "reflection", "synthesis", "answer"
  label: string;            // display label, e.g. "任务规划"
  icon: string;             // emoji icon
  content: string;          // accumulated streaming/display content
  detail: string;           // short status/result summary
  toolName?: string;        // tool name if this phase is a tool call
  toolInput?: string;       // tool input preview
  toolOutput?: string;      // tool output preview
  status: 'running' | 'completed' | 'error';
  timestamp: number;
}
