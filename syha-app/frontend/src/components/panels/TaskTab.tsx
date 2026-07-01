import React, { useEffect, useState, useRef, useCallback } from 'react';
import {
  ChevronDown, ChevronRight, Zap, Brain, Clock,
  Bot, Play, CheckCircle, XCircle, FileText, AlertTriangle, Loader
} from 'lucide-react';
import { subscribeAgentEvents, type AgentProgressEvent } from '@/utils/api';
import { useSessionStore } from '@/stores';
import type { TraceStep } from '@/types';
import './Panels.css';

// ─── Types ───

type StepType = 'reasoning' | 'tool_call' | 'tool_result' | 'error' | 'system_prompt';

interface WorkerStep {
  id: string;
  type: StepType;
  iteration: number;
  timestamp: string;
  content?: string;
  toolName?: string;
  toolInput?: string;
  toolOutput?: string;
  toolError?: string;
  durationMs?: number;
}

type WorkerStatus = 'pending' | 'running' | 'done' | 'error';

interface WorkerState {
  id: string;
  role: string;
  status: WorkerStatus;
  systemPrompt?: string;
  description?: string;
  steps: WorkerStep[];
  startTime?: string;
  endTime?: string;
  durationMs?: number;
}

interface OrchestratorPlan {
  workerCount: number;
  workers: Array<{ id: string; role: string; description: string }>;
}

// ─── Per-session cache (preserved across session switches) ───

interface TaskSessionCache {
  isMultiAgent: boolean;
  taskStatus: 'idle' | 'running' | 'completed' | 'error';
  userInput: string;
  plan: OrchestratorPlan | null;
  workers: Record<string, WorkerState>;
  singleSteps: WorkerStep[];
  orchestratorSteps: WorkerStep[];
  expandedWorkers: string[];
  expandedSteps: string[];
  stepIdCounter: number;
}

// ─── Phase label helpers ───

const PHASE_WORKER_START = 'worker_start';
const PHASE_WORKER_COMPLETE = 'worker_complete';
const PHASE_WORKER_REASONING = 'worker_reasoning';
const PHASE_WORKER_TOOL_CALL = 'worker_tool_call';
const PHASE_WORKER_TOOL_RESULT = 'worker_tool_result';
const PHASE_WORKER_SYSTEM_PROMPT = 'worker_system_prompt';
const PHASE_PLAN_CREATED = 'plan_created';
const PHASE_PLANNING = 'planning';
const PHASE_REPLANNING = 'replanning';
const PHASE_REFLECTION = 'reflection';
const PHASE_SYNTHESIS = 'synthesis';
const PHASE_COLLECTION = 'collection';
const PHASE_FINAL_ANSWER = 'final_answer';
const PHASE_ERROR = 'error';
const PHASE_TOOL_CALL = 'tool_call';
const PHASE_TOOL_RESULT = 'tool_result';
const PHASE_LLM_REASONING = 'llm_reasoning';

// ─── Component ───

export const TaskTab: React.FC = () => {
  const selectedId = useSessionStore((s) => s.selectedId);

  // ── Per-session cache ref (survives re-renders, NOT reset on session switch) ──
  const cacheRef = useRef<Record<string, TaskSessionCache>>({});

  // ── Current session's state (derived from cache) ──
  const [isMultiAgent, setIsMultiAgent] = useState(false);
  const [taskStatus, setTaskStatus] = useState<'idle' | 'running' | 'completed' | 'error'>('idle');
  const [userInput, setUserInput] = useState('');
  const [plan, setPlan] = useState<OrchestratorPlan | null>(null);
  const [workers, setWorkers] = useState<Record<string, WorkerState>>({});
  const [singleSteps, setSingleSteps] = useState<WorkerStep[]>([]);
  const [orchestratorSteps, setOrchestratorSteps] = useState<WorkerStep[]>([]);
  const [expandedWorkers, setExpandedWorkers] = useState<Set<string>>(new Set());
  const [expandedSteps, setExpandedSteps] = useState<Set<string>>(new Set());

  const unsubRef = useRef<(() => void) | null>(null);
  const prevSessionRef = useRef<string>('');
  const stepIdCounter = useRef(0);
  const isMultiAgentRef = useRef(false);

  const nextStepId = useCallback(() => `step-${++stepIdCounter.current}`, []);

  // ── Save current state to cache ──
  const saveToCache = useCallback((sid: string) => {
    cacheRef.current[sid] = {
      isMultiAgent,
      taskStatus,
      userInput,
      plan,
      workers,
      singleSteps,
      orchestratorSteps,
      expandedWorkers: Array.from(expandedWorkers),
      expandedSteps: Array.from(expandedSteps),
      stepIdCounter: stepIdCounter.current,
    };
  }, [isMultiAgent, taskStatus, userInput, plan, workers,
      singleSteps, orchestratorSteps, expandedWorkers, expandedSteps]);

  // ── Restore state from cache ──
  const restoreFromCache = useCallback((sid: string) => {
    const c = cacheRef.current[sid];
    if (!c) {
      resetAll();
      return;
    }
    setIsMultiAgent(c.isMultiAgent);
    isMultiAgentRef.current = c.isMultiAgent;
    setTaskStatus(c.taskStatus);
    setUserInput(c.userInput);
    setPlan(c.plan);
    setWorkers(c.workers);
    setSingleSteps(c.singleSteps);
    setOrchestratorSteps(c.orchestratorSteps);
    setExpandedWorkers(new Set(c.expandedWorkers));
    setExpandedSteps(new Set(c.expandedSteps));
    stepIdCounter.current = c.stepIdCounter;
  }, []);

  // ── Reset all state ──
  const resetAll = useCallback(() => {
    setIsMultiAgent(false);
    isMultiAgentRef.current = false;
    setTaskStatus('idle');
    setUserInput('');
    setPlan(null);
    setWorkers({});
    setSingleSteps([]);
    setOrchestratorSteps([]);
    setExpandedWorkers(new Set());
    setExpandedSteps(new Set());
    stepIdCounter.current = 0;
  }, []);

  // ── Session switch: save → restore → resubscribe ──
  useEffect(() => {
    const prevId = prevSessionRef.current;

    // Save previous session's state to cache
    if (prevId) {
      saveToCache(prevId);
    }

    // Cleanup old subscription
    if (unsubRef.current) {
      unsubRef.current();
      unsubRef.current = null;
    }

    if (selectedId) {
      // Restore cached state (or reset)
      restoreFromCache(selectedId);
      prevSessionRef.current = selectedId;
    } else {
      resetAll();
      prevSessionRef.current = '';
      return;
    }
  }, [selectedId]); // eslint-disable-line react-hooks/exhaustive-deps

  // ── Subscribe to agent events (re-subscribes on session change) ──
  useEffect(() => {
    if (!selectedId) return;

    if (unsubRef.current) {
      unsubRef.current();
      unsubRef.current = null;
    }

    const unsub = subscribeAgentEvents(selectedId, {
      onProgress: (event: AgentProgressEvent) => {
        console.log('[TaskTab] onProgress', JSON.stringify({
          tool: event.Tool, log: event.Log?.slice(0, 80),
          isMultiAgentRef: isMultiAgentRef.current,
          singleStepsLen: singleSteps.length,
        }));
        setTaskStatus('running');
        setUserInput(prev => prev || event.Log || '');

        if (!isMultiAgentRef.current) {
          const step: WorkerStep = {
            id: nextStepId(),
            type: 'tool_call',
            iteration: singleSteps.length,
            timestamp: new Date().toISOString(),
            toolName: event.Tool || '',
            toolInput: event.ToolInput || '',
            content: event.Log || '',
          };
          // FIXED: Removed direct mutation of previous state (prev[...] = ...).
          // Mutating prev directly is a React anti-pattern that causes stale renders.
          setSingleSteps(prev => [...prev, step]);
          setExpandedSteps(prev => { const n = new Set(prev); n.add(step.id); return n; });
        }
      },

      onTrace: (traceJSON: string) => {
        try {
          const trace: TraceStep = typeof traceJSON === 'string' ? JSON.parse(traceJSON) : traceJSON;
          // Guard: ensure this trace event belongs to the active session
          if (trace.session_id && trace.session_id !== selectedId) {
            console.log('[TaskTab] onTrace FILTERED (wrong session)', trace.session_id, '!=', selectedId);
            return;
          }
          setTaskStatus('running');

          // Always sync is_multi_agent from trace events — the trace carries
          // the authoritative mode flag.
          if (trace.is_multi_agent !== undefined) {
            console.log('[TaskTab] onTrace syncing is_multi_agent:', !!trace.is_multi_agent, 'phase:', trace.phase, 'wid:', trace.worker_id);
            setIsMultiAgent(!!trace.is_multi_agent);
            isMultiAgentRef.current = !!trace.is_multi_agent;
          }
          // We inline the handlers to avoid stale closures
          handleTraceFromEvent(trace);
        } catch { /* ignore */ }
      },

      onTaskInfo: (infoJSON: string) => {
        try {
          const info = typeof infoJSON === 'string' ? JSON.parse(infoJSON) : infoJSON;
          console.log('[TaskTab] onTaskInfo', JSON.stringify({
            phase: info.phase, is_multi: info.is_multi_agent, worker_count: info.worker_count,
            worker_id: info.worker_id, plan_len: info.plan?.length, tool: info.tool_name,
            iteration: info.iteration,
          }));
          setTaskStatus('running');

          // Sync multi-agent flag — agent:task_info arrives on a different Wails channel
          // than agent:trace, so it may arrive before/after. Always sync is_multi_agent.
          if (info.is_multi_agent !== undefined) {
            setIsMultiAgent(!!info.is_multi_agent);
            isMultiAgentRef.current = !!info.is_multi_agent;
          }

          const phase = info.phase || '';
          const wid = info.worker_id || '';

          // ---- plan_created: set plan + initialize workers ----
          if (phase === 'plan_created' && info.worker_count && info.plan) {
            console.log('[TaskTab] onTaskInfo → plan_created, initializing', info.worker_count, 'workers');
            setPlan({
              workerCount: info.worker_count,
              workers: info.plan.map((p: any) => ({
                id: p.id,
                role: p.role,
                description: p.description,
              })),
            });
            const initWorkers: Record<string, WorkerState> = {};
            for (const p of info.plan) {
              initWorkers[p.id] = {
                id: p.id,
                role: p.role,
                status: 'pending' as WorkerStatus,
                description: p.description,
                steps: [],
              };
              setExpandedWorkers(prev => { const n = new Set(prev); n.add(p.id); return n; });
            }
            setWorkers(initWorkers);
            return;
          }

          // ---- worker_start ----
          if (phase === 'worker_start' && wid) {
            console.log('[TaskTab] onTaskInfo → worker_start, wid:', wid, 'role:', info.worker_role);
            setWorkers(prev => {
              const w = prev[wid];
              if (!w) return { ...prev, [wid]: { id: wid, role: info.worker_role || wid, status: 'running', steps: [], startTime: info.timestamp } };
              return { ...prev, [wid]: { ...w, status: 'running' as WorkerStatus, startTime: info.timestamp || w.startTime } };
            });
            return;
          }

          // ---- worker_complete ----
          if (phase === 'worker_complete' && wid) {
            console.log('[TaskTab] onTaskInfo → worker_complete, wid:', wid, 'duration:', info.duration_ms);
            setWorkers(prev => {
              const w = prev[wid];
              if (!w) return prev;
              return { ...prev, [wid]: { ...w, status: 'done' as WorkerStatus, endTime: info.timestamp, durationMs: info.duration_ms } };
            });
            return;
          }

          // ---- worker_reasoning: add step ----
          if (phase === 'worker_reasoning' && wid && info.content) {
            const step: WorkerStep = {
              id: `${wid}-reasoning-${info.timestamp || Date.now()}`,
              type: 'reasoning',
              iteration: info.iteration ?? 0,
              timestamp: info.timestamp || new Date().toISOString(),
              content: info.content,
              durationMs: info.duration_ms,
            };
            setWorkers(prev => {
              const w = prev[wid];
              if (!w) return prev;
              return { ...prev, [wid]: { ...w, steps: [...w.steps, step] } };
            });
            setExpandedSteps(prev => { const n = new Set(prev); n.add(step.id); return n; });
            return;
          }

          // ---- worker_tool_call: add step ----
          if (phase === 'worker_tool_call' && wid && info.tool_name) {
            const step: WorkerStep = {
              id: `${wid}-toolcall-${info.timestamp || Date.now()}`,
              type: 'tool_call',
              iteration: info.iteration ?? 0,
              timestamp: info.timestamp || new Date().toISOString(),
              toolName: info.tool_name,
              toolInput: info.tool_input || '',
              durationMs: info.duration_ms,
            };
            setWorkers(prev => {
              const w = prev[wid];
              if (!w) return prev;
              return { ...prev, [wid]: { ...w, steps: [...w.steps, step] } };
            });
            setExpandedSteps(prev => { const n = new Set(prev); n.add(step.id); return n; });
            return;
          }

          // ---- worker_tool_result: add step ----
          if (phase === 'worker_tool_result' && wid && info.tool_name) {
            const step: WorkerStep = {
              id: `${wid}-toolresult-${info.timestamp || Date.now()}`,
              type: info.tool_error ? 'error' : 'tool_result',
              iteration: info.iteration ?? 0,
              timestamp: info.timestamp || new Date().toISOString(),
              toolName: info.tool_name,
              toolOutput: info.tool_output || '',
              toolError: info.tool_error || '',
              durationMs: info.duration_ms,
            };
            setWorkers(prev => {
              const w = prev[wid];
              if (!w) return prev;
              return { ...prev, [wid]: { ...w, steps: [...w.steps, step] } };
            });
            return;
          }
        } catch { /* ignore */ }
      },

      onError: (error: string) => {
        console.log('[TaskTab] onError', error?.slice(0, 120));
        setTaskStatus('error');
        setOrchestratorSteps(prev => [...prev, {
          id: nextStepId(),
          type: 'error',
          iteration: 0,
          timestamp: new Date().toISOString(),
          content: error,
        }]);
      },

      onStopped: () => {
        console.log('[TaskTab] onStopped', JSON.stringify({
          isMultiAgent: isMultiAgentRef.current,
          workers: Object.keys(workers).length,
          singleSteps: singleSteps.length,
          orchSteps: orchestratorSteps.length,
          taskStatus,
        }));
        setTaskStatus('completed');
        setWorkers(prev => {
          const next = { ...prev };
          for (const key of Object.keys(next)) {
            if (next[key].status === 'running') {
              next[key] = { ...next[key], status: 'done', endTime: new Date().toISOString() };
            }
          }
          return next;
        });
      },

      onTaskReset: () => {
        console.log('[TaskTab] onTaskReset — clearing ALL task state for new run (session:', selectedId, ')');
        // Reset EVERYTHING to initial state — this is a brand new task.
        // Also clear the session cache so stale state from a previous run cannot
        // leak back if the user switches sessions and returns later.
        if (selectedId) {
          if (cacheRef.current[selectedId]) {
            console.log('[TaskTab] onTaskReset — also clearing session cache for', selectedId);
          }
          delete cacheRef.current[selectedId];
        }
        setTaskStatus('running');
        setUserInput('');
        setIsMultiAgent(false);
        isMultiAgentRef.current = false;
        setWorkers({});
        setSingleSteps([]);
        setOrchestratorSteps([]);
        setPlan(null);
        setExpandedWorkers(new Set());
        setExpandedSteps(new Set());
        stepIdCounter.current = 0;
      },

      onReasoning: () => { /* handled via trace */ },
      onAnswer: () => { /* handled via chat */ },
    });

    unsubRef.current = unsub;
    return () => { unsub(); unsubRef.current = null; };
  }, [selectedId, nextStepId]); // eslint-disable-line react-hooks/exhaustive-deps

  // ── Inline trace handler (uses functional setState to avoid stale closures) ──

  const handleTraceFromEvent = useCallback((trace: TraceStep) => {
    const wid = trace.worker_id || '';
    const phase = trace.phase;

    // ── Orchestrator-level phases (applies to both single and multi-agent) ──
    // Also includes single-agent envelope phases: orchestrator_start, iteration, repetition.
    if ([PHASE_PLANNING, PHASE_REPLANNING, PHASE_REFLECTION, PHASE_SYNTHESIS, PHASE_COLLECTION,
        PHASE_FINAL_ANSWER, PHASE_ERROR, 'orchestrator_start', 'iteration', 'repetition_detected'].includes(phase)) {
      console.log('[TaskTab] handleTrace → orch phase:', phase, 'content:', trace.content?.slice(0, 80));
      const labelMap: Record<string, string> = {
        planning: '规划中',
        replanning: '重新规划',
        reflection: '反思评估',
        synthesis: '综合汇总',
        collection: '结果收集',
        final_answer: '最终答案',
        error: '错误',
        orchestrator_start: '编排器启动',
        iteration: '迭代轮次',
        repetition_detected: '检测到重复',
      };
      setOrchestratorSteps(prev => [...prev, {
        id: `${phase}-${trace.timestamp}`,
        type: phase === PHASE_ERROR ? 'error' : 'reasoning',
        iteration: trace.iteration ?? 0,
        timestamp: trace.timestamp,
        content: `[${labelMap[phase] || phase}] ${trace.content || ''}`,
        durationMs: trace.duration_ms,
      }]);
      return;
    }

    // Plan created (multi-agent only)
    if (phase === PHASE_PLAN_CREATED) {
      console.log('[TaskTab] plan_created — workerCount:', trace.worker_count, 'plan:', trace.plan?.length, 'workers');
      if (trace.plan) {
        setPlan({
          workerCount: trace.worker_count || trace.plan.length,
          workers: trace.plan.map(p => ({
            id: p.id, role: p.role, description: p.description,
          })),
        });
        const initWorkers: Record<string, WorkerState> = {};
        for (const p of trace.plan) {
          initWorkers[p.id] = {
            id: p.id,
            role: p.role,
            status: 'pending',
            description: p.description,
            steps: [],
          };
          setExpandedWorkers(prev => { const n = new Set(prev); n.add(p.id); return n; });
        }
        setWorkers(initWorkers);
      }
      return;
    }

    // ── Single-agent trace phases (no worker_id) ──
    // IMPORTANT: must be handled BEFORE the worker-level guard below, because
    // single-agent traces never have a worker_id set.
    if (phase === PHASE_LLM_REASONING && trace.content) {
      console.log('[TaskTab] handleTrace → llm_reasoning (single-agent), iter:', trace.iteration, 'contentLen:', trace.content.length);
      setSingleSteps(prev => [...prev, {
        id: `llm-${trace.timestamp}`,
        type: 'reasoning',
        iteration: trace.iteration ?? 0,
        timestamp: trace.timestamp,
        content: trace.content,
        durationMs: trace.duration_ms,
      }]);
      return;
    }
    if (phase === PHASE_TOOL_CALL && trace.tool_name) {
      console.log('[TaskTab] handleTrace → tool_call (single-agent), tool:', trace.tool_name, 'iter:', trace.iteration);
      setSingleSteps(prev => [...prev, {
        id: `tc-${trace.timestamp}`,
        type: 'tool_call',
        iteration: trace.iteration ?? 0,
        timestamp: trace.timestamp,
        toolName: trace.tool_name,
        toolInput: trace.tool_input || '',
        durationMs: trace.duration_ms,
      }]);
      return;
    }
    if (phase === PHASE_TOOL_RESULT && trace.tool_name) {
      console.log('[TaskTab] handleTrace → tool_result (single-agent), tool:', trace.tool_name, 'iter:', trace.iteration);
      setSingleSteps(prev => [...prev, {
        id: `tr-${trace.timestamp}`,
        type: trace.tool_error ? 'error' : 'tool_result',
        iteration: trace.iteration ?? 0,
        timestamp: trace.timestamp,
        toolName: trace.tool_name,
        toolOutput: trace.tool_output || '',
        toolError: trace.tool_error || '',
        durationMs: trace.duration_ms,
      }]);
      return;
    }

    // ── Worker-level phases (multi-agent only, require worker_id) ──
    if (!wid) return;

    if (phase === PHASE_WORKER_SYSTEM_PROMPT) {
      setWorkers(prev => {
        const w = prev[wid];
        if (!w) return { ...prev, [wid]: { id: wid, role: wid, status: 'running', steps: [], systemPrompt: trace.content || '', startTime: trace.timestamp } };
        return { ...prev, [wid]: { ...w, systemPrompt: trace.content || '', status: 'running', startTime: trace.timestamp } };
      });
      return;
    }
    if (phase === PHASE_WORKER_START) {
      console.log('[TaskTab] handleTrace → worker_start wid:', wid, 'role:', trace.worker_role, 'iter:', trace.iteration);
      setWorkers(prev => {
        const w = prev[wid];
        if (!w) return { ...prev, [wid]: { id: wid, role: wid, status: 'running', steps: [], startTime: trace.timestamp } };
        return { ...prev, [wid]: { ...w, status: 'running', startTime: trace.timestamp } };
      });
      return;
    }
    if (phase === PHASE_WORKER_COMPLETE) {
      console.log('[TaskTab] handleTrace → worker_complete wid:', wid, 'duration:', trace.duration_ms);
      setWorkers(prev => {
        const w = prev[wid];
        if (!w) return prev;
        return { ...prev, [wid]: { ...w, status: 'done', endTime: trace.timestamp, durationMs: trace.duration_ms } };
      });
      return;
    }
    if (phase === PHASE_WORKER_REASONING) {
      const step: WorkerStep = {
        id: `${wid}-reasoning-${trace.timestamp}`,
        type: 'reasoning',
        iteration: trace.iteration ?? 0,
        timestamp: trace.timestamp,
        content: trace.content || '',
        durationMs: trace.duration_ms,
      };
      setWorkers(prev => {
        const w = prev[wid];
        if (!w) return prev;
        return { ...prev, [wid]: { ...w, steps: [...w.steps, step] } };
      });
      setExpandedSteps(prev => { const n = new Set(prev); n.add(step.id); return n; });
      return;
    }
    if (phase === PHASE_WORKER_TOOL_CALL) {
      const step: WorkerStep = {
        id: `${wid}-toolcall-${trace.timestamp}`,
        type: 'tool_call',
        iteration: trace.iteration ?? 0,
        timestamp: trace.timestamp,
        toolName: trace.tool_name || '',
        toolInput: trace.tool_input || '',
      };
      setWorkers(prev => {
        const w = prev[wid];
        if (!w) return prev;
        return { ...prev, [wid]: { ...w, steps: [...w.steps, step] } };
      });
      setExpandedSteps(prev => { const n = new Set(prev); n.add(step.id); return n; });
      return;
    }
    if (phase === PHASE_WORKER_TOOL_RESULT) {
      const step: WorkerStep = {
        id: `${wid}-toolresult-${trace.timestamp}`,
        type: trace.tool_error ? 'error' : 'tool_result',
        iteration: trace.iteration ?? 0,
        timestamp: trace.timestamp,
        toolName: trace.tool_name || '',
        toolOutput: trace.tool_output || '',
        toolError: trace.tool_error || '',
        durationMs: trace.duration_ms,
      };
      setWorkers(prev => {
        const w = prev[wid];
        if (!w) return prev;
        return { ...prev, [wid]: { ...w, steps: [...w.steps, step] } };
      });
      return;
    }

    // Unknown phase — log for debugging
    console.warn('[TaskTab] handleTrace → unhandled phase:', phase, 'wid:', wid);
  }, []);

  // ── UI helpers ──

  const toggleWorker = (id: string) => {
    setExpandedWorkers(prev => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id); else next.add(id);
      return next;
    });
  };

  const toggleStep = (id: string) => {
    setExpandedSteps(prev => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id); else next.add(id);
      return next;
    });
  };

  const completedWorkers = Object.values(workers).filter(w => w.status === 'done').length;
  const totalWorkers = Object.keys(workers).length || plan?.workerCount || 0;
  const workerProgress = totalWorkers > 0 ? Math.round((completedWorkers / totalWorkers) * 100) : 0;

  const workerStatusIcon = (status: WorkerStatus) => {
    switch (status) {
      case 'done': return <CheckCircle size={14} style={{ color: '#10B981' }} />;
      case 'running': return <Loader size={14} style={{ color: '#3B82F6' }} className="animate-spin" />;
      case 'error': return <XCircle size={14} style={{ color: '#EF4444' }} />;
      default: return <div className="wf-dot-pending" />;
    }
  };

  const stepIcon = (type: StepType) => {
    switch (type) {
      case 'reasoning': return <Brain size={12} />;
      case 'tool_call': return <Play size={12} />;
      case 'tool_result': return <Zap size={12} />;
      case 'error': return <AlertTriangle size={12} />;
      case 'system_prompt': return <FileText size={12} />;
      default: return null;
    }
  };

  const stepLabel = (type: StepType) => {
    switch (type) {
      case 'reasoning': return '推理';
      case 'tool_call': return '工具调用';
      case 'tool_result': return '执行结果';
      case 'error': return '错误';
      case 'system_prompt': return '系统提示词';
      default: return type;
    }
  };

  const stepStatusColor = (type: StepType) => {
    switch (type) {
      case 'reasoning': return '#8B5CF6';
      case 'tool_call': return '#3B82F6';
      case 'tool_result': return '#10B981';
      case 'error': return '#EF4444';
      case 'system_prompt': return '#F59E0B';
      default: return '#94A3B8';
    }
  };

  // ── Empty state ──

  if (!selectedId) {
    return (
      <div>
        <h2 className="panel-title">任务</h2>
        <p style={{ padding: '16px', color: 'var(--color-text-secondary)', fontSize: '13px' }}>
          选择会话后查看任务
        </p>
      </div>
    );
  }

  const hasContent = totalWorkers > 0 || singleSteps.length > 0 || orchestratorSteps.length > 0;

  if (!hasContent && taskStatus === 'idle') {
    return (
      <div>
        <h2 className="panel-title">任务</h2>
        <p style={{ padding: '16px', color: 'var(--color-text-secondary)', fontSize: '13px' }}>
          当前会话暂无任务，发送消息开始执行
        </p>
      </div>
    );
  }

  const isRunning = taskStatus === 'running';

  // ── Render ──

  return (
    <div className="task-tab-root">
      <div className="task-tab-header">
        <div className="task-tab-header-left">
          <h2 className="panel-title">任务</h2>
          <span className={`task-status-badge task-status-${taskStatus === 'error' ? 'failed' : isRunning ? 'running' : 'completed'}`}>
            {taskStatus === 'error' ? '异常' : isRunning ? '执行中' : '已完成'}
          </span>
        </div>
        {totalWorkers > 0 && (
          <div className="task-progress-mini">
            <div className="task-progress-bar">
              <div className="task-progress-fill" style={{
                width: `${workerProgress}%`,
                transition: 'width 0.3s ease-out',
                background: isRunning ? 'linear-gradient(90deg, #3B82F6, #6366F1)' : '#10B981',
              }} />
            </div>
            <span className="task-progress-text">{completedWorkers}/{totalWorkers}</span>
          </div>
        )}
      </div>

      {userInput && (
        <div className="task-user-input" style={{ marginBottom: 8 }}>
          <span style={{ fontSize: '11px', color: '#64748B', fontWeight: 600 }}>任务: </span>
          <span style={{ fontSize: '12px' }}>{userInput.slice(0, 120)}{userInput.length > 120 ? '...' : ''}</span>
        </div>
      )}

      {orchestratorSteps.length > 0 && (
        <div className="task-orchestrator-phases">
          {orchestratorSteps.map(step => (
            <div key={step.id} className={`task-phase-step ${step.type === 'error' ? 'phase-error' : ''}`}>
              <span className="phase-dot" style={{ background: stepStatusColor(step.type) }} />
              <span className="phase-text" style={{ fontSize: '11px', color: 'var(--color-text-secondary)' }}>
                {step.content?.slice(0, 100)}
              </span>
            </div>
          ))}
        </div>
      )}

      {totalWorkers > 0 && (
        <div className="task-summary">
          <Bot size={14} />
          <span>
            已创建 <strong>{totalWorkers}</strong> 个子Agent（Worker）
            {isMultiAgent && ' — 多Agent协作模式'}
            {!isMultiAgent && ' — 单Agent模式'}
          </span>
        </div>
      )}

      {/* Multi-agent workers tree */}
      {isMultiAgent && totalWorkers > 0 && (
        <div className="task-workers">
          {Object.values(workers).map(worker => {
            const isExpanded = expandedWorkers.has(worker.id);
            const isWorkerRunning = worker.status === 'running';
            const borderColor = worker.status === 'done' ? '#10B981'
              : worker.status === 'error' ? '#EF4444'
              : isWorkerRunning ? '#3B82F6'
              : '#CBD5E1';

            return (
              <div key={worker.id} className="task-worker-node">
                <div
                  className="task-worker-header"
                  onClick={() => toggleWorker(worker.id)}
                  style={{ borderLeftColor: borderColor }}
                >
                  <span className="task-worker-chevron">
                    {isExpanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                  </span>
                  <span className="task-worker-icon">{workerStatusIcon(worker.status)}</span>
                  <span className="task-worker-name">
                    <Bot size={11} style={{ marginRight: 4 }} />
                    {worker.role || worker.id}
                  </span>
                  <span className="task-worker-badge">
                    {worker.status === 'done' ? '完成' : worker.status === 'running' ? '执行中' : worker.status === 'error' ? '失败' : '等待'}
                  </span>
                  {worker.steps.length > 0 && (
                    <span className="task-worker-step-count">{worker.steps.length} 步</span>
                  )}
                  {worker.durationMs && (
                    <span className="task-worker-duration">
                      <Clock size={10} /> {worker.durationMs}ms
                    </span>
                  )}
                </div>

                {isExpanded && (
                  <div className="task-worker-body">
                    {worker.description && (
                      <div className="task-worker-desc">
                        <FileText size={11} /> {worker.description}
                      </div>
                    )}
                    {worker.systemPrompt && (
                      <div className="task-worker-prompt">
                        <div className="task-step-label">
                          <FileText size={11} /> 系统提示词（发送给LLM）
                        </div>
                        <pre className="task-prompt-content">{worker.systemPrompt.slice(0, 800)}
                          {worker.systemPrompt.length > 800 ? '\n...[截断]' : ''}</pre>
                      </div>
                    )}
                    {worker.steps.length > 0 && (
                      <div className="task-worker-steps">
                        {worker.steps.map((step) => {
                          const isStepExpanded = expandedSteps.has(step.id);
                          const color = stepStatusColor(step.type);
                          return (
                            <div key={step.id} className="task-worker-step">
                              <div
                                className="task-step-header"
                                onClick={() => toggleStep(step.id)}
                                style={{ borderLeftColor: color }}
                              >
                                <span className="task-step-chevron">
                                  {isStepExpanded ? <ChevronDown size={10} /> : <ChevronRight size={10} />}
                                </span>
                                <span className="task-step-icon" style={{ color }}>{stepIcon(step.type)}</span>
                                <span className="task-step-title">
                                  {step.type === 'reasoning' && `第 ${step.iteration + 1} 轮推理`}
                                  {step.type === 'tool_call' && `调用: ${step.toolName}`}
                                  {step.type === 'tool_result' && `${step.toolName} 结果`}
                                  {step.type === 'error' && `错误: ${step.toolName}`}
                                </span>
                                <span className="task-step-tag" style={{ background: color + '18', color }}>
                                  {stepLabel(step.type)}
                                </span>
                                {step.durationMs && (
                                  <span className="task-step-time">{step.durationMs}ms</span>
                                )}
                              </div>
                              {isStepExpanded && (
                                <div className="task-step-body">
                                  {step.type === 'reasoning' && step.content && (
                                    <div className="task-step-reasoning">{step.content.slice(0, 2000)}
                                      {step.content.length > 2000 ? '\n...[截断]' : ''}</div>
                                  )}
                                  {(step.type === 'tool_call' || step.type === 'tool_result') && step.toolInput && (
                                    <div className="task-step-section">
                                      <div className="task-step-label">输入</div>
                                      <pre className="task-step-code">{step.toolInput.slice(0, 500)}</pre>
                                    </div>
                                  )}
                                  {step.type === 'tool_result' && step.toolOutput && (
                                    <div className="task-step-section">
                                      <div className="task-step-label">输出</div>
                                      <div className="task-step-output">{step.toolOutput.slice(0, 1000)}</div>
                                    </div>
                                  )}
                                  {step.type === 'error' && step.toolError && (
                                    <div className="task-step-section">
                                      <div className="task-step-label">错误详情</div>
                                      <div className="task-step-error-content">{step.toolError}</div>
                                    </div>
                                  )}
                                </div>
                              )}
                            </div>
                          );
                        })}
                      </div>
                    )}
                    {worker.steps.length === 0 && worker.status === 'running' && (
                      <div className="task-worker-empty">
                        <Loader size={12} className="animate-spin" /> 等待子Agent启动...
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      {/* Single-agent steps */}
      {!isMultiAgent && singleSteps.length > 0 && (
        <div className="task-single-steps">
          {singleSteps.map(step => {
            const isExpanded = expandedSteps.has(step.id);
            const color = stepStatusColor(step.type);
            return (
              <div key={step.id} className="task-worker-step">
                <div
                  className="task-step-header"
                  onClick={() => toggleStep(step.id)}
                  style={{ borderLeftColor: color }}
                >
                  <span className="task-step-chevron">
                    {isExpanded ? <ChevronDown size={10} /> : <ChevronRight size={10} />}
                  </span>
                  <span className="task-step-icon" style={{ color }}>{stepIcon(step.type)}</span>
                  <span className="task-step-title">
                    {step.type === 'reasoning' && 'LLM推理'}
                    {step.type === 'tool_call' && `调用: ${step.toolName || 'unknown'}`}
                    {step.type === 'tool_result' && `${step.toolName || ''} 结果`}
                    {step.type === 'error' && '错误'}
                  </span>
                  <span className="task-step-tag" style={{ background: color + '18', color }}>
                    {stepLabel(step.type)}
                  </span>
                </div>
                {isExpanded && (
                  <div className="task-step-body">
                    {step.type === 'reasoning' && step.content && (
                      <div className="task-step-reasoning">{step.content.slice(0, 2000)}</div>
                    )}
                    {step.toolInput && (
                      <div className="task-step-section">
                        <div className="task-step-label">输入</div>
                        <pre className="task-step-code">{step.toolInput.slice(0, 500)}</pre>
                      </div>
                    )}
                    {step.toolOutput && (
                      <div className="task-step-section">
                        <div className="task-step-label">输出</div>
                        <div className="task-step-output">{step.toolOutput.slice(0, 1000)}</div>
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      {!isMultiAgent && singleSteps.length === 0 && orchestratorSteps.length > 0 && (
        <div className="task-orchestrator-phases">
          {orchestratorSteps.map(step => (
            <div key={step.id} className="task-phase-step">
              <span className="phase-dot" style={{ background: stepStatusColor(step.type) }} />
              <span className="phase-text">{step.content?.slice(0, 200)}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
};
