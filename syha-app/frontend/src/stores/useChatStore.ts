import { create } from 'zustand';
import type { Message, ToolCall, TraceStep, PhaseSection } from '@/types';
import { api, subscribeAgentEvents, type AgentProgressEvent } from '@/utils/api';
import { useSessionStore } from '@/stores/useSessionStore';

// ─── Per-session chat state snapshot ───
// All streaming/interactive fields are keyed by sessionId so that
// switching sessions preserves in-progress output and messages.

interface SessionChatData {
  messages: Message[];
  streamContent: string;
  streamReasoning: string;
  sending: boolean;
  loading: boolean;
  error: string | null;
  /** Current lightweight status phase (e.g. "planning", "worker_running") */
  currentStatus: string;
  /** Human-readable status message */
  currentStatusMessage: string;
  /** True once the back end signals that the final answer has begun streaming.
   *  Process text accumulated in streamContent before this flag is cleared on this transition. */
  answerStreamingStarted: boolean;
}

interface ChatState {
  /** Active session ID (mirrors session store for convenience) */
  activeSessionId: string | null;

  // ── Per-session state maps ──
  sessionData: Record<string, SessionChatData>;

  /** Live step progress keyed by sessionId */
  liveSteps: Record<string, {
    tool: string;
    toolInput: string;
    log: string;
    observation: string;
    index: number;
  }[]>;

  /** Trace steps collected during agent execution (per session) */
  traceSteps: Record<string, TraceStep[]>;

  /** Dynamic phase sections for phased chat display (per session) */
  phaseSections: Record<string, PhaseSection[]>;

  // ── Global (non-session) state ──
  inputValue: string;

  // ── Actions ──
  /** Restore cached session or fetch from DB. Idempotent. */
  fetchMessages: (sessionId: string) => Promise<void>;
  sendMessage: (sessionId: string, content: string) => Promise<void>;
  stopTask: (sessionId: string) => void;
  setInputValue: (value: string) => void;
  /** Discard cached data for a session (e.g. on delete) */
  evictSession: (sessionId: string) => void;
  /** Delete a single message from a session (removes from DB and local state) */
  deleteMessage: (sessionId: string, messageId: string) => Promise<void>;
  /** Clear all messages for a session (preserves the session) */
  clearHistory: (sessionId: string) => Promise<void>;
  /** Pending security confirmation request (shown in ConfirmDialog) */
  pendingConfirmReq: import('@/utils/api').ConfirmRequest | null;
  /** Resolve the pending security confirmation */
  confirmToolCall: (approved: boolean) => void;
  /** Pending browser login URL (null = no login required) */
  pendingLoginUrl: string | null;
  /** Confirm browser login complete */
  confirmBrowserLogin: () => Promise<void>;
  /** Cancel browser login */
  cancelBrowserLogin: () => Promise<void>;
  clearAll: () => void;
}

// ─── Helpers ───

/** Create a blank session data snapshot */
function blankSessionData(): SessionChatData {
  return {
    messages: [],
    streamContent: '',
    streamReasoning: '',
    sending: false,
    loading: false,
    error: null,
    currentStatus: '',
    currentStatusMessage: '',
    answerStreamingStarted: false,
  };
}

/** Ensure a session entry exists in the map, return the updated map */
function ensureSession(
  map: Record<string, SessionChatData>,
  sessionId: string,
): Record<string, SessionChatData> {
  if (map[sessionId]) return map;
  return { ...map, [sessionId]: blankSessionData() };
}

/** Normalize incoming streaming tokens */
function sanitizeToken(raw: string): string {
  if (!raw) return '';
  return raw
    .replace(/\r\n/g, '\n')
    .replace(/\r/g, '\n')
    .replace(/\t/g, '    ')
    .replace(/\0/g, '')
    .replace(/[\u0000-\u0008\u000B\u000C\u000E-\u001F]/g, '');
}

// ─── Active subscriptions (never cleaned on session switch) ───
const activeSubscriptions: Record<string, () => void> = {};

// ─── Per-session <think> tag tracking for streaming ───
// Tracks whether we're inside a <think> block so we can redirect content
// to streamReasoning instead of streamContent in real time.
// Not in Zustand state (no re-render needed; re-renders triggered by
// streamContent/streamReasoning updates).
const thinkState: Record<string, { inside: boolean; buffer: string }> = {};

function ensureThinkState(sid: string) {
  if (!thinkState[sid]) {
    thinkState[sid] = { inside: false, buffer: '' };
  }
  return thinkState[sid];
}

/** Parse a token string and split into [thinkContent, answerContent] based on <think> tags. */
function splitThinkTags(combined: string, ts: { inside: boolean; buffer: string }): [string, string] {
  let thinkOut = '';
  let answerOut = '';
  let pos = 0;
  const text = ts.buffer + combined;
  ts.buffer = '';

  while (pos < text.length) {
    if (!ts.inside) {
      const start = text.indexOf('<think>', pos);
      if (start >= 0) {
        answerOut += text.substring(pos, start);
        ts.inside = true;
        pos = start + 7; // len('<think>')
      } else {
        answerOut += text.substring(pos);
        break;
      }
    } else {
      const end = text.indexOf('</think>', pos);
      if (end >= 0) {
        thinkOut += text.substring(pos, end);
        ts.inside = false;
        pos = end + 8; // len('</think>')
      } else {
        // Inside think but no closing tag yet — everything from pos is think content
        // Keep a small buffer for partial '</think>' detection across chunks
        const remaining = text.substring(pos);
        const tailLen = Math.min(7, remaining.length);
        if (tailLen > 0) {
          ts.buffer = remaining.substring(remaining.length - tailLen);
          thinkOut += remaining.substring(0, remaining.length - tailLen);
        }
        break;
      }
    }
  }
  return [thinkOut, answerOut];
}

// ─── Phase section mapping ───
// Maps trace phase names to display metadata for dynamic chat sections.

interface PhaseMeta { group: string; label: string; icon: string; }

const phaseMetaMap: Record<string, PhaseMeta> = {
  orchestrator_start:    { group: 'orchestrator',  label: '编排器启动',       icon: '🚀' },
  planning:              { group: 'planning',      label: '任务规划',         icon: '📋' },
  plan_created:          { group: 'planning',      label: '计划确认',         icon: '✅' },
  replanning:            { group: 'planning',      label: '重新规划',         icon: '🔄' },
  worker_dispatch:       { group: 'worker_dispatch', label: '分配Worker',    icon: '📤' },
  worker_start:          { group: 'worker_exec',   label: 'Worker执行',      icon: '🤖' },
  worker_reasoning:      { group: 'worker_exec',   label: '深度推理',         icon: '🧠' },
  worker_tool_call:      { group: 'tool_exec',     label: '工具调用',         icon: '🔧' },
  worker_tool_result:    { group: 'tool_exec',     label: '工具结果',         icon: '📊' },
  worker_complete:       { group: 'worker_exec',   label: 'Worker完成',      icon: '✔️' },
  worker_system_prompt:  { group: 'worker_exec',   label: '系统提示词',       icon: '📝' },
  collection:            { group: 'collection',    label: '结果收集',         icon: '📥' },
  reflection:            { group: 'reflection',    label: '反思评估',         icon: '🪞' },
  synthesis:             { group: 'synthesis',     label: '综合汇总',         icon: '🔗' },
  final_answer:          { group: 'answer',        label: '最终回答',         icon: '💡' },
  error:                 { group: 'error',         label: '错误',             icon: '❌' },
  iteration:             { group: 'worker_exec',   label: '迭代继续',         icon: '🔄' },
  llm_reasoning:         { group: 'worker_exec',   label: '大模型推理',       icon: '🧠' },
  tool_call:             { group: 'tool_exec',     label: '工具调用',         icon: '🔧' },
  tool_result:           { group: 'tool_exec',     label: '工具结果',         icon: '📊' },
  repetition_detected:   { group: 'worker_exec',   label: '重复检测',         icon: '⚠️' },
  file_output_intent:    { group: 'worker_exec',   label: '文件输出意图',     icon: '📄' },
  file_verified:         { group: 'worker_exec',   label: '文件验证',         icon: '📎' },
  // Browser automation phases
  browser_start:         { group: 'browser_exec',  label: '浏览器启动',       icon: '🌐' },
  browser_action:        { group: 'browser_exec',  label: '网页操作',         icon: '🖱️' },
  login_required:        { group: 'browser_exec',  label: '等待登录',         icon: '🔐' },
  login_complete:        { group: 'browser_exec',  label: '登录完成',         icon: '🔓' },
};

/** Detect if a tool name indicates a specific execution type. */
function toolTypeMeta(toolName: string): Partial<PhaseMeta> | null {
  const tl = toolName.toLowerCase();
  if (tl.includes('skill'))  return { group: 'skill_exec',  label: '技能执行', icon: '⚡' };
  if (tl.includes('shell'))  return { group: 'cli_exec',    label: 'CLI执行',   icon: '💻' };
  if (tl.includes('code'))   return { group: 'code_exec',   label: '代码执行',  icon: '🐍' };
  if (tl.includes('http'))   return { group: 'tool_exec',   label: 'HTTP请求',  icon: '🌐' };
  if (tl.includes('file'))   return { group: 'tool_exec',   label: '文件操作',  icon: '📁' };
  if (tl.includes('dep'))    return { group: 'tool_exec',   label: '依赖安装',  icon: '📦' };
  if (tl.includes('agent'))  return { group: 'tool_exec',   label: 'Agent操作', icon: '🤖' };
  if (tl.includes('browser')) return { group: 'browser_exec', label: '网页操作', icon: '🌐' };
  return null;
}

/** Get phase metadata, with tool-type override. */
function getPhaseMeta(phase: string, toolName?: string): PhaseMeta {
  const toolMeta = toolName ? toolTypeMeta(toolName) : null;
  if (toolMeta) return { group: toolMeta.group!, label: toolMeta.label!, icon: toolMeta.icon! };
  return phaseMetaMap[phase] || { group: 'worker_exec', label: phase, icon: '📍' };
}

// ─── Store ───

export const useChatStore = create<ChatState>((set, get) => ({
  activeSessionId: null,
  sessionData: {},
  liveSteps: {},
  traceSteps: {},
  phaseSections: {},
  inputValue: '',
  pendingConfirmReq: null,
  pendingLoginUrl: null,

  /** Called by ConfirmDialog to approve or deny a high-risk tool operation. */
  confirmToolCall: (approved: boolean) => {
    const req = get().pendingConfirmReq;
    if (req) {
      api.confirmToolCall(req.call_id, approved).catch((e) => {
        console.error('[confirmToolCall] api error:', e);
      });
      set({ pendingConfirmReq: null });
    }
  },

  /** Called by LoginRequiredModal when the user confirms login complete. */
  confirmBrowserLogin: async () => {
    try {
      await api.confirmBrowserLogin();
      set({ pendingLoginUrl: null });
    } catch (e) {
      console.error('[confirmBrowserLogin] api error:', e);
    }
  },

  /** Called when the user cancels the browser login prompt. */
  cancelBrowserLogin: async () => {
    try {
      await api.cancelBrowserLogin();
      set({ pendingLoginUrl: null });
    } catch (e) {
      console.error('[cancelBrowserLogin] api error:', e);
    }
  },

  // ── fetchMessages ──
  // Uses cache when available; only hits DB on first visit or after evict.
  fetchMessages: async (sessionId: string) => {
    const state = get();
    const cached = state.sessionData[sessionId];

    // Actively streaming — use cache exclusively (placeholder/user msg only in memory)
    if (cached && cached.sending) {
      return;
    }

    // Already have completed cached data — use it, refresh in background
    if (cached && cached.messages.length > 0) {
      api.getMessages(sessionId)
        .then((fresh) => {
          const s = get();
          if (!s.sessionData[sessionId]?.sending) {
            set({
              sessionData: {
                ...s.sessionData,
                [sessionId]: { ...ensureSession(s.sessionData, sessionId)[sessionId], messages: fresh },
              },
            });
          }
        })
        .catch(() => {});
      return;
    }

    // Mark loading
    set((s) => ({
      sessionData: {
        ...ensureSession(s.sessionData, sessionId),
        [sessionId]: {
          ...ensureSession(s.sessionData, sessionId)[sessionId],
          loading: true,
          error: null,
        },
      },
    }));

    try {
      const messages = await api.getMessages(sessionId);
      set((s) => {
        const existing = ensureSession(s.sessionData, sessionId);
        return {
          sessionData: {
            ...s.sessionData,
            [sessionId]: { ...existing[sessionId], messages, loading: false, error: null },
          },
        };
      });
    } catch (err) {
      set((s) => {
        const existing = ensureSession(s.sessionData, sessionId);
        return {
          sessionData: {
            ...s.sessionData,
            [sessionId]: { ...existing[sessionId], loading: false, error: (err as Error).message },
          },
        };
      });
    }
  },

  // ── sendMessage ──
  sendMessage: async (sessionId: string, content: string) => {
    const userMsg: Message = {
      id: `temp-${Date.now()}`,
      session_id: sessionId,
      role: 'user',
      content,
      created_at: new Date().toISOString(),
    };

    const placeholderMsg: Message = {
      id: `placeholder-${Date.now()}`,
      session_id: sessionId,
      role: 'syha',
      content: '',
      created_at: new Date().toISOString(),
      tool_calls: [],
    };

    // Update per-session state: append messages, reset streaming fields
    set((state) => {
      const sd = ensureSession(state.sessionData, sessionId)[sessionId];
      return {
        activeSessionId: sessionId,
        sessionData: {
          ...ensureSession(state.sessionData, sessionId),
          [sessionId]: {
            ...sd,
            messages: [...sd.messages, userMsg, placeholderMsg],
            sending: true,
            streamContent: '',
            streamReasoning: '',
            error: null,
            currentStatus: 'initializing',
            currentStatusMessage: '正在初始化...',
            answerStreamingStarted: false,
          },
        },
        inputValue: '',
        traceSteps: { ...state.traceSteps, [sessionId]: [] },
        liveSteps: { ...state.liveSteps, [sessionId]: [] },
        phaseSections: { ...state.phaseSections, [sessionId]: [] },
      };
    });

    // Clean up any previous subscription for this session
    if (activeSubscriptions[sessionId]) {
      activeSubscriptions[sessionId]();
      delete activeSubscriptions[sessionId];
    }

    let toolIndex = 0;

    // Initialize think tag state for this session
    const ts = ensureThinkState(sessionId);
    ts.inside = false;
    ts.buffer = '';

    const unsub = subscribeAgentEvents(sessionId, {
      onAnswer: (token: string) => {
        const clean = sanitizeToken(String(token ?? ''));
        if (!clean) return;
        // Split incoming token by <think> tags — redirect think content to reasoning
        const [thinkPart, answerPart] = splitThinkTags(clean, ts);
        set((state) => {
          const sd = ensureSession(state.sessionData, sessionId)[sessionId];
          const newContent = sd.streamContent + answerPart;
          const newReasoning = sd.streamReasoning + thinkPart;
          const messages = sd.messages.map((m) =>
            m.id.startsWith('placeholder-')
              ? { ...m, content: newContent, reasoning: newReasoning }
              : m,
          );

          // Stream answer content into the current running answer phase section.
          // Answer is always shown outside panels — this section exists only as a
          // staging area and is filtered out by the render component.
          const sections = state.phaseSections[sessionId] || [];
          let updatedSections = sections;
          if (answerPart) {
            const answerSectionIdx = sections.findIndex(s => s.phaseGroup === 'answer' && s.status === 'running');
            if (answerSectionIdx >= 0) {
              updatedSections = sections.map((s, i) =>
                i === answerSectionIdx ? { ...s, content: s.content + answerPart } : s
              );
            } else {
              // Create a fresh answer section — never append answer to non-answer panels
              updatedSections = [...sections, {
                id: `answer-${Date.now()}`,
                phaseGroup: 'answer',
                label: '输出中',
                icon: '💬',
                content: answerPart,
                detail: '',
                status: 'running',
                timestamp: Date.now(),
              }];
            }
          }

          // Stream reasoning into a reasoning phase section
          if (thinkPart) {
            const reasoningSection = updatedSections.find(s => s.phaseGroup === 'worker_exec' && s.label === '深度推理');
            if (reasoningSection) {
              updatedSections = updatedSections.map(s =>
                s.id === reasoningSection.id ? { ...s, content: s.content + thinkPart } : s
              );
            } else {
              updatedSections = [...updatedSections, {
                id: `reasoning-${Date.now()}`,
                phaseGroup: 'worker_exec',
                label: '深度推理',
                icon: '🧠',
                content: thinkPart,
                detail: '',
                status: 'running',
                timestamp: Date.now(),
              }];
            }
          }

          return {
            sessionData: {
              ...state.sessionData,
              [sessionId]: {
                ...sd,
                streamContent: newContent,
                streamReasoning: newReasoning,
                messages,
              },
            },
            phaseSections: { ...state.phaseSections, [sessionId]: updatedSections },
          };
        });
      },

      onReasoning: (reasoning: string) => {
        const clean = sanitizeToken(String(reasoning ?? ''));
        if (!clean) return;
        set((state) => {
          const sd = ensureSession(state.sessionData, sessionId)[sessionId];
          const newReasoning = sd.streamReasoning + clean + '\n';
          const messages = sd.messages.map((m) =>
            m.id.startsWith('placeholder-') ? { ...m, reasoning: newReasoning } : m,
          );
          // Add reasoning as a phase section
          const sections = state.phaseSections[sessionId] || [];
          const updatedSections = [...sections, {
            id: `reasoning-${Date.now()}-${Math.random().toString(36).slice(2, 5)}`,
            phaseGroup: 'worker_exec',
            label: '深度推理',
            icon: '🧠',
            content: clean,
            detail: '',
            status: 'completed' as const,
            timestamp: Date.now(),
          }];
          return {
            sessionData: {
              ...state.sessionData,
              [sessionId]: { ...sd, streamReasoning: newReasoning, messages },
            },
            phaseSections: { ...state.phaseSections, [sessionId]: updatedSections },
          };
        });
      },

      onThink: (think: string) => {
        const clean = sanitizeToken(String(think ?? ''));
        if (!clean) return;
        set((state) => {
          const sd = ensureSession(state.sessionData, sessionId)[sessionId];
          const newReasoning = sd.streamReasoning + clean;
          const messages = sd.messages.map((m) =>
            m.id.startsWith('placeholder-') ? { ...m, reasoning: newReasoning } : m,
          );
          // Add thinking as a phase section
          const sections = state.phaseSections[sessionId] || [];
          const updatedSections = [...sections, {
            id: `think-${Date.now()}-${Math.random().toString(36).slice(2, 5)}`,
            phaseGroup: 'worker_exec',
            label: '深度思考',
            icon: '💭',
            content: clean,
            detail: '',
            status: 'completed' as const,
            timestamp: Date.now(),
          }];
          return {
            sessionData: {
              ...state.sessionData,
              [sessionId]: { ...sd, streamReasoning: newReasoning, messages },
            },
            phaseSections: { ...state.phaseSections, [sessionId]: updatedSections },
          };
        });
      },

      onTrace: (traceJSON: string) => {
        try {
          const trace: TraceStep = typeof traceJSON === 'string' ? JSON.parse(traceJSON) : traceJSON;
          // Guard: ensure this trace event belongs to the active session
          if (trace.session_id && trace.session_id !== sessionId) return;
          const meta = getPhaseMeta(trace.phase, trace.tool_name);
          // Build section content from trace data
          let content = trace.content || '';
          // Extract meaningful content from plan/reflection fields that
          // the backend sends separately from the generic "content" field.
          if (trace.phase === 'plan_created' && trace.plan && trace.plan.length > 0) {
            content = trace.plan.map((t) => `- **[${t.id}] ${t.role}**: ${t.description}`).join('\n');
          }
          if (trace.phase === 'reflection' && trace.reflection) {
            content = trace.reflection;
          }
          if (trace.tool_name && !content) content = `调用工具: ${trace.tool_name}`;
          const detail = trace.duration_ms ? `${trace.duration_ms}ms` : '';

          set((state) => {
            const existingSections = state.phaseSections[sessionId] || [];
            // Find last section of same group to merge into
            const lastSameGroup = [...existingSections].reverse().find(s => s.phaseGroup === meta.group && s.status === 'running');
            let updatedSections: PhaseSection[];

            if (lastSameGroup) {
              // Update existing running section in the same group
              updatedSections = existingSections.map(s => {
                if (s.id === lastSameGroup.id) {
                  const merged = s.content ? s.content + '\n' + content : content;
                  return {
                    ...s,
                    content: merged,
                    label: meta.label,
                    icon: meta.icon,
                    detail,
                    toolName: trace.tool_name || s.toolName,
                    toolInput: trace.tool_input || s.toolInput,
                    toolOutput: trace.tool_output || s.toolOutput,
                    status: trace.phase === 'worker_complete' || trace.phase === 'plan_created' || trace.phase === 'final_answer' ? 'completed' : 'running',
                    timestamp: Date.now(),
                  };
                }
                return s;
              });
              // Mark previous sections in the same group as completed
              if (trace.phase === 'worker_complete' || trace.phase === 'plan_created' || trace.phase === 'final_answer') {
                updatedSections = updatedSections.map(s =>
                  s.phaseGroup === meta.group && s.status === 'running' ? { ...s, status: 'completed' as const } : s
                );
              }
            } else {
              // Mark all running sections as completed when a new group starts
              const withCompleted = existingSections.map(s =>
                s.status === 'running' && s.phaseGroup !== meta.group ? { ...s, status: 'completed' as const } : s
              );
              // Create new section
              const newSection: PhaseSection = {
                id: `${meta.group}-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
                phaseGroup: meta.group,
                label: meta.label,
                icon: meta.icon,
                content,
                detail,
                toolName: trace.tool_name,
                toolInput: trace.tool_input,
                toolOutput: trace.tool_output,
                status: trace.phase === 'plan_created' || trace.phase === 'final_answer' ? 'completed' : 'running',
                timestamp: Date.now(),
              };
              updatedSections = [...withCompleted, newSection];
            }

            const { id: _traceId, ...traceRest } = trace;
            const steps = [...(state.traceSteps[sessionId] || []), { id: `${trace.phase}-${Date.now()}`, ...traceRest }];
            const sd = ensureSession(state.sessionData, sessionId)[sessionId];
            const messages = sd.messages.map((m) =>
              m.id.startsWith('placeholder-') ? { ...m, trace_steps: steps } : m,
            );
            return {
              traceSteps: { ...state.traceSteps, [sessionId]: steps },
              phaseSections: { ...state.phaseSections, [sessionId]: updatedSections },
              sessionData: {
                ...state.sessionData,
                [sessionId]: { ...sd, messages },
              },
            };
          });
        } catch (e) {
          console.warn('[chatStore] onTrace error:', e);
        }
      },

      onProgress: (event: AgentProgressEvent) => {
        set((state) => {
          const idx = toolIndex++;
          const step = {
            tool: event.Tool || '',
            toolInput: event.ToolInput || '',
            log: event.Log || '',
            observation: '',
            index: idx,
          };
          const steps = [...(state.liveSteps[sessionId] || []), step];
          const tc: ToolCall[] = steps.map((s) => ({
            id: `tc-${s.index}`,
            tool_name: s.tool,
            input: s.toolInput,
            output: s.observation,
            status: 'running' as ToolCall['status'],
            duration_ms: 0,
          }));
          const sd = ensureSession(state.sessionData, sessionId)[sessionId];
          const messages = sd.messages.map((m) =>
            m.id.startsWith('placeholder-') ? { ...m, content: '', tool_calls: tc } : m,
          );
          return {
            liveSteps: { ...state.liveSteps, [sessionId]: steps },
            sessionData: {
              ...state.sessionData,
              [sessionId]: { ...sd, messages },
            },
          };
        });
      },

      onStopped: () => {
        // handled in try/catch below
      },

      onStatus: (statusJSON: string) => {
        try {
          const status = typeof statusJSON === 'string' ? JSON.parse(statusJSON) : statusJSON;
          set((state) => {
            const sd = ensureSession(state.sessionData, sessionId)[sessionId];
            const phase = (status.status || '') as string;
            // When the back end signals that answer generation has started,
            // clear accumulated process text so only the real answer streams.
            const isAnswerPhase = phase === 'generating_answer' || phase === 'synthesizing';
            return {
              sessionData: {
                ...state.sessionData,
                [sessionId]: {
                  ...sd,
                  currentStatus: phase,
                  currentStatusMessage: status.message || '',
                  streamContent: isAnswerPhase ? '' : sd.streamContent,
                  answerStreamingStarted: isAnswerPhase ? true : sd.answerStreamingStarted,
                },
              },
            };
          });
        } catch (e) {
          console.warn('[chatStore] onTrace error:', e);
        }
      },

      onConfirmRequired: (req) => {
        console.log('[chatStore] onConfirmRequired', req);
        set({ pendingConfirmReq: req });
      },

      onLoginRequired: (url: string) => {
        console.log('[chatStore] onLoginRequired', url);
        set({ pendingLoginUrl: url });
      },

      onLoginComplete: () => {
        console.log('[chatStore] onLoginComplete');
        set({ pendingLoginUrl: null });
      },

      onError: (error: string) => {
        set((state) => {
          const sd = ensureSession(state.sessionData, sessionId)[sessionId];
          const messages = sd.messages.map((m) =>
            m.id.startsWith('placeholder-')
              ? { ...m, content: `執行出錯: ${error}` }
              : m,
          );
        return {
          sessionData: {
            ...state.sessionData,
            [sessionId]: {
              ...sd,
              messages,
              sending: false,
              streamContent: '',
              streamReasoning: '',
              currentStatus: 'error',
              currentStatusMessage: '',
              answerStreamingStarted: false,
              error,
            },
          },
          liveSteps: { ...state.liveSteps, [sessionId]: [] },
          phaseSections: {
            ...state.phaseSections,
            [sessionId]: (state.phaseSections[sessionId] || []).map(sec =>
              sec.status === 'running' ? { ...sec, status: 'completed' as const } : sec
            ),
          },
        };
      });
    },
    });

    activeSubscriptions[sessionId] = unsub;

    try {
      const answer = await api.sendMessage(sessionId, content);
      const state = get();

      const sd = ensureSession(state.sessionData, sessionId)[sessionId];
      const finalTraceSteps = state.traceSteps[sessionId] || [];
      const finalReasoning = sd.streamReasoning;

      // Use accumulated streamContent as fallback if backend returns empty answer.
      // This ensures the answer is never lost even if the backend only streamed tokens.
      const finalContent = answer || sd.streamContent || '';

      const finalMsg: Message = {
        id: `msg-${Date.now()}`,
        session_id: sessionId,
        role: 'syha',
        content: finalContent,
        tool_calls: state.liveSteps[sessionId]?.map((s) => ({
          id: `tc-${s.index}`,
          tool_name: s.tool,
          input: s.toolInput,
          output: s.observation,
          status: 'success' as ToolCall['status'],
          duration_ms: 0,
        })) || [],
        trace_steps: finalTraceSteps,
        reasoning: finalReasoning || undefined,
        created_at: new Date().toISOString(),
      };

      const messages = sd.messages.map((m) =>
        m.id.startsWith('placeholder-') ? finalMsg : m,
      );

      set((s) => ({
        sessionData: {
          ...s.sessionData,
          [sessionId]: {
            ...ensureSession(s.sessionData, sessionId)[sessionId],
            messages,
            sending: false,
            streamContent: '',
            streamReasoning: '',
            currentStatus: '',
            currentStatusMessage: '',
            answerStreamingStarted: false,
            error: null,
          },
        },
        traceSteps: { ...s.traceSteps, [sessionId]: [] },
        liveSteps: { ...s.liveSteps, [sessionId]: [] },
        // Mark all phase sections as completed but keep them for display
        phaseSections: {
          ...s.phaseSections,
          [sessionId]: (s.phaseSections[sessionId] || []).map(sec =>
            sec.status === 'running' ? { ...sec, status: 'completed' as const } : sec
          ),
        },
      }));

      // Refresh from DB in background to get persisted message IDs
      setTimeout(async () => {
        try {
          const fresh = await api.getMessages(sessionId);
          set((s) => {
            if (s.sessionData[sessionId]?.sending) return s; // don't overwrite new stream
            return {
              sessionData: {
                ...s.sessionData,
                [sessionId]: {
                  ...ensureSession(s.sessionData, sessionId)[sessionId],
                  messages: fresh,
                },
              },
            };
          });
        } catch (e) {
          console.warn('[chatStore] onTrace error:', e);
        }
      }, 300);

      // Refresh session list
      useSessionStore.getState().fetchSessions().catch(() => {});

    } catch (err) {
      set((s) => {
        const sd = ensureSession(s.sessionData, sessionId)[sessionId];
        const errorMsg = (err as Error).message;
        const messages = sd.messages.map((m) =>
          m.id.startsWith('placeholder-')
            ? { ...m, content: `執行出錯: ${errorMsg}` }
            : m,
        );
        return {
          sessionData: {
            ...s.sessionData,
            [sessionId]: {
              ...sd,
              messages,
              sending: false,
              streamContent: '',
              streamReasoning: '',
              currentStatus: 'error',
              currentStatusMessage: '',
              answerStreamingStarted: false,
              error: errorMsg,
            },
          },
          phaseSections: {
            ...s.phaseSections,
            [sessionId]: (s.phaseSections[sessionId] || []).map(sec =>
              sec.status === 'running' ? { ...sec, status: 'completed' as const } : sec
            ),
          },
        };
      });
    } finally {
      // Clean up subscription
      if (activeSubscriptions[sessionId]) {
        activeSubscriptions[sessionId]();
        delete activeSubscriptions[sessionId];
      }
      // Clean up think tag state
      delete thinkState[sessionId];
    }
  },

  // ── stopTask ──
  stopTask: (sessionId: string) => {
    if (activeSubscriptions[sessionId]) {
      activeSubscriptions[sessionId]();
      delete activeSubscriptions[sessionId];
    }
    delete thinkState[sessionId];
    api.stopTask(sessionId);
    set((state) => {
      const sd = ensureSession(state.sessionData, sessionId)[sessionId];
      return {
        sessionData: {
          ...state.sessionData,
          [sessionId]: {
            ...sd,
            messages: sd.messages.filter((m) => !m.id.startsWith('placeholder-')),
            sending: false,
            streamContent: '',
            streamReasoning: '',
            currentStatus: '',
            currentStatusMessage: '',
            answerStreamingStarted: false,
          },
        },
        traceSteps: { ...state.traceSteps, [sessionId]: [] },
        liveSteps: { ...state.liveSteps, [sessionId]: [] },
        phaseSections: { ...state.phaseSections, [sessionId]: [] },
      };
    });
  },

  setInputValue: (value: string) => set({ inputValue: value }),

  evictSession: (sessionId: string) => {
    set((state) => {
      const { [sessionId]: _removed, ...rest } = state.sessionData;
      const { [sessionId]: _r2, ...restLive } = state.liveSteps;
      const { [sessionId]: _r3, ...restTrace } = state.traceSteps;
      const { [sessionId]: _r4, ...restPhases } = state.phaseSections;
      return {
        sessionData: rest,
        liveSteps: restLive,
        traceSteps: restTrace,
        phaseSections: restPhases,
      };
    });
    if (activeSubscriptions[sessionId]) {
      activeSubscriptions[sessionId]();
      delete activeSubscriptions[sessionId];
    }
    delete thinkState[sessionId];
  },

  // ── deleteMessage ──
  deleteMessage: async (sessionId: string, messageId: string) => {
    try {
      await api.deleteMessage(sessionId, messageId);
    } catch (err) {
      console.error('[useChatStore] deleteMessage failed:', err);
    }
    // Remove from local cache regardless of API success (optimistic)
    set((state) => {
      const sd = state.sessionData[sessionId];
      if (!sd) return state;
      return {
        sessionData: {
          ...state.sessionData,
          [sessionId]: {
            ...sd,
            messages: sd.messages.filter((m) => m.id !== messageId),
          },
        },
      };
    });
  },

  // ── clearHistory ──
  clearHistory: async (sessionId: string) => {
    // Clear UI immediately (optimistic) so the user sees instant feedback
    useSessionStore.getState().clearCurrentSessionStats();
    set((state) => {
      const sd = state.sessionData[sessionId];
      if (!sd) return state;
      return {
        sessionData: {
          ...state.sessionData,
          [sessionId]: {
            ...sd,
            messages: [],
            streamContent: '',
            streamReasoning: '',
            currentStatus: '',
            currentStatusMessage: '',
          },
        },
      };
    });

    // Fire backend delete after UI is already cleared
    try {
      await api.clearHistory(sessionId);
    } catch (err) {
      console.error('[useChatStore] clearHistory backend failed:', err);
    }
  },

  clearAll: () => {
    // Unsubscribe all
    for (const sid of Object.keys(activeSubscriptions)) {
      activeSubscriptions[sid]();
      delete activeSubscriptions[sid];
    }
    set({
      activeSessionId: null,
      sessionData: {},
      liveSteps: {},
      traceSteps: {},
      phaseSections: {},
      inputValue: '',
    });
  },
}));
