import React, { useState, useMemo } from 'react';
import { Copy, RotateCcw, ThumbsUp, ThumbsDown, ChevronDown, ChevronRight, Loader2 } from 'lucide-react';
import type { Message, TraceStep, PhaseSection } from '@/types';
import { useUIStore, useChatStore } from '@/stores';
import { renderMarkdown } from '@/utils/markdown';
import './SyhaMessage.css';

interface SyhaMessageProps {
  message: Message;
}

// ─── Phase display metadata ───
const phaseMeta: Record<string, { icon: string; borderColor: string; bg: string; accent: string }> = {
  orchestrator:  { icon: '🚀', borderColor: '#BFDBFE', bg: 'rgba(59,130,246,0.025)', accent: '#1D4ED8' },
  planning:      { icon: '📋', borderColor: '#DDD6FE', bg: 'rgba(139,92,246,0.025)', accent: '#6D28D9' },
  worker_exec:   { icon: '🤖', borderColor: '#A7F3D0', bg: 'rgba(16,185,129,0.025)', accent: '#047857' },
  worker_dispatch: { icon: '📤', borderColor: '#BAE6FD', bg: 'rgba(14,165,233,0.025)', accent: '#0284C7' },
  tool_exec:     { icon: '🔧', borderColor: '#FED7AA', bg: 'rgba(249,115,22,0.025)', accent: '#C2410C' },
  skill_exec:    { icon: '⚡', borderColor: '#FDE68A', bg: 'rgba(245,158,11,0.04)', accent: '#B45309' },
  cli_exec:      { icon: '💻', borderColor: '#E2E8F0', bg: 'rgba(100,116,139,0.025)', accent: '#475569' },
  code_exec:     { icon: '🐍', borderColor: '#D1FAE5', bg: 'rgba(5,150,105,0.025)', accent: '#065F46' },
  collection:    { icon: '📥', borderColor: '#C7D2FE', bg: 'rgba(99,102,241,0.025)', accent: '#4338CA' },
  reflection:    { icon: '🪞', borderColor: '#E9D5FF', bg: 'rgba(147,51,234,0.025)', accent: '#7C3AED' },
  synthesis:     { icon: '🔗', borderColor: '#CFFAFE', bg: 'rgba(6,182,212,0.025)', accent: '#0E7490' },
  answer:        { icon: '💬', borderColor: '#BBF7D0', bg: 'rgba(34,197,94,0.025)', accent: '#15803D' },
  error:         { icon: '❌', borderColor: '#FECACA', bg: 'rgba(220,38,38,0.04)', accent: '#B91C1C' },
};

const defaultMeta = { icon: '📍', borderColor: '#E8ECF1', bg: 'rgba(0,0,0,0.01)', accent: '#64748B' };

/** Normalize text: strip control chars, convert tabs to spaces */
function normalizeText(text: string): string {
  return text
    .replace(/\r\n/g, '\n')
    .replace(/\r/g, '\n')
    .replace(/\t/g, '    ')
    .replace(/\0/g, '')
    .replace(/[\u0000-\u0008\u000B\u000C\u000E-\u001F]/g, '');
}

/** Strip <think> blocks */
function extractThinkBlocks(text: string): [string, string] {
  let cleaned = text;
  const parts: string[] = [];
  while (true) {
    const start = cleaned.indexOf('<think>');
    if (start < 0) break;
    const end = cleaned.indexOf('</think>', start + 7);
    if (end < 0) { cleaned = cleaned.slice(0, start) + cleaned.slice(start + 7); break; }
    parts.push(cleaned.slice(start + 7, end));
    cleaned = cleaned.slice(0, start) + cleaned.slice(end + 8);
  }
  cleaned = cleaned.replace(/<\/think>/g, '');
  return [cleaned, parts.join('\n')];
}

/** Convert trace steps to phase sections for completed messages */
function traceStepsToPhases(steps: TraceStep[]): PhaseSection[] {
  if (!steps || steps.length === 0) return [];
  const groups: Map<string, PhaseSection> = new Map();
  const groupOrder: string[] = [];

  for (const step of steps) {
    const group = getPhaseGroup(step.phase, step.tool_name);
    let content = step.content || '';
    // Extract meaningful content from plan/reflection fields (backend sends
    // these separately from the generic "content" field).
    if (step.phase === 'plan_created' && step.plan && step.plan.length > 0) {
      content = step.plan.map((t) => `- **[${t.id}] ${t.role}**: ${t.description}`).join('\n');
    }
    if (step.phase === 'reflection' && step.reflection) {
      content = step.reflection;
    }
    if (step.tool_name) content = (content ? content + '\n' : '') + `调用: ${step.tool_name}`;
    if (step.tool_input) content += '\n' + step.tool_input.slice(0, 200);
    if (step.tool_output) content += '\n结果: ' + step.tool_output.slice(0, 300);

    if (groups.has(group)) {
      const existing = groups.get(group)!;
      existing.content = existing.content ? existing.content + '\n' + content : content;
      if (step.tool_name) { existing.toolName = step.tool_name; existing.toolInput = step.tool_input; existing.toolOutput = step.tool_output; }
      existing.status = 'completed';
    } else {
      const meta = getPhaseMeta(group);
      groupOrder.push(group);
      groups.set(group, {
        id: `${group}-${steps.indexOf(step)}`,
        phaseGroup: group,
        label: meta.label,
        icon: meta.icon,
        content,
        detail: step.duration_ms ? `${step.duration_ms}ms` : '',
        toolName: step.tool_name,
        toolInput: step.tool_input,
        toolOutput: step.tool_output,
        status: 'completed',
        timestamp: Date.now(),
      });
    }
  }
  return groupOrder.map(g => groups.get(g)!);
}

function getPhaseGroup(phase: string, toolName?: string): string {
  if (toolName) {
    const tl = toolName.toLowerCase();
    if (tl.includes('skill')) return 'skill_exec';
    if (tl.includes('shell')) return 'cli_exec';
    if (tl.includes('code')) return 'code_exec';
  }
  const m: Record<string, string> = {
    orchestrator_start: 'orchestrator', planning: 'planning', plan_created: 'planning',
    worker_dispatch: 'worker_dispatch', worker_start: 'worker_exec', worker_reasoning: 'worker_exec',
    worker_tool_call: 'tool_exec', worker_tool_result: 'tool_exec', worker_complete: 'worker_exec',
    collection: 'collection', reflection: 'reflection', synthesis: 'synthesis', final_answer: 'answer',
    error: 'error', iteration: 'worker_exec', llm_reasoning: 'worker_exec',
    tool_call: 'tool_exec', tool_result: 'tool_exec', repetition_detected: 'worker_exec',
    file_output_intent: 'worker_exec', file_verified: 'worker_exec',
  };
  return m[phase] || 'worker_exec';
}

function getPhaseMeta(group: string): { label: string; icon: string } {
  const m: Record<string, { label: string; icon: string }> = {
    orchestrator: { label: '编排器', icon: '🚀' }, planning: { label: '规划', icon: '📋' },
    worker_exec: { label: '执行', icon: '🤖' }, worker_dispatch: { label: '调度', icon: '📤' },
    tool_exec: { label: '工具', icon: '🔧' }, skill_exec: { label: '技能', icon: '⚡' },
    cli_exec: { label: 'CLI', icon: '💻' }, code_exec: { label: '代码', icon: '🐍' },
    collection: { label: '收集', icon: '📥' }, reflection: { label: '反思', icon: '🪞' },
    synthesis: { label: '汇总', icon: '🔗' }, answer: { label: '回答', icon: '💬' },
    error: { label: '错误', icon: '❌' },
  };
  return m[group] || { label: group, icon: '📍' };
}

/** Content preview limited to ~8 lines */
function limitContent(text: string, maxLen = 640): string {
  const normalized = normalizeText(text);
  if (normalized.length <= maxLen) return normalized;
  return normalized.slice(0, maxLen) + '\n⋯ (内容已截断)';
}

// ─── PhaseSectionPanel: single collapsible phase section ───
const PhaseSectionPanel: React.FC<{
  section: PhaseSection;
  isFirst: boolean;
}> = ({ section, isFirst }) => {
  const [expanded, setExpanded] = useState(false);
  const style = phaseMeta[section.phaseGroup] || defaultMeta;
  const isRunning = section.status === 'running';
  const isError = section.status === 'error';

  const displayContent = limitContent(section.content);

  // Tool call mini-info
  const toolInfo = section.toolName ? (
    <span className="syha-phase-tooltag">{section.toolName}</span>
  ) : null;

  return (
    <div
      className={`syha-phase-panel${isFirst ? ' syha-phase-first' : ''}${isRunning ? ' syha-phase-running' : ''}${isError ? ' syha-phase-error' : ''}`}
      style={{ borderColor: style.borderColor, background: style.bg }}
    >
      <div className="syha-phase-header" onClick={() => setExpanded(!expanded)}>
        <span className="syha-phase-icon">{section.icon}</span>
        <span className="syha-phase-label" style={{ color: style.accent }}>{section.label}</span>
        {toolInfo}
        {isRunning && <Loader2 size={10} className="syha-phase-spinner" />}
        {section.detail && <span className="syha-phase-detail">{section.detail}</span>}
        <span className="syha-phase-chevron">
          {expanded ? <ChevronDown size={10} /> : <ChevronRight size={10} />}
        </span>
      </div>
      {expanded && (
        <div className="syha-phase-body">
          <div className="syha-phase-text">
            {renderMarkdown(displayContent)}
          </div>
          {section.toolInput && (
            <div className="syha-phase-tool-preview">
              <span className="syha-phase-tool-label">输入:</span>
              <code>{section.toolInput.slice(0, 200)}</code>
            </div>
          )}
          {section.toolOutput && (
            <div className="syha-phase-tool-output-preview">
              <span className="syha-phase-tool-label">输出:</span>
              <code>{section.toolOutput.slice(0, 300)}</code>
            </div>
          )}
        </div>
      )}
    </div>
  );
};

/** Split phases at the answer boundary. Answer is never rendered as a panel. */
function splitAnswerPhases(phases: PhaseSection[]): { before: PhaseSection[]; after: PhaseSection[] } {
  const answerIdx = phases.findIndex(p => p.phaseGroup === 'answer');
  if (answerIdx >= 0) {
    return { before: phases.slice(0, answerIdx), after: phases.slice(answerIdx + 1) };
  }
  return { before: phases, after: [] };
}

// ─── Main Component ───
export const SyhaMessage: React.FC<SyhaMessageProps> = ({ message }) => {
  const addToast = useUIStore((s) => s.addToast);
  const isPlaceholder = message.id.startsWith('placeholder-');

  // Per-session phase sections from store
  const phaseSections = useChatStore((s) => s.phaseSections[message.session_id] || []);
  const streamContent = useChatStore((s) => s.sessionData[message.session_id]?.streamContent || '');
  const answerStreamingStarted = useChatStore((s) => s.sessionData[message.session_id]?.answerStreamingStarted || false);
  const currentStatusMessage = useChatStore((s) => s.sessionData[message.session_id]?.currentStatusMessage || '');

  // Split phases into before-answer panels and after-answer panels (e.g. reflection).
  // The answer itself is never a panel — it renders as streaming/progressive text between them.
  // During streaming: ALL process panels go above the answer (we don't yet know the final order).
  // After completion: use trace_steps order to determine if reflection goes below.
  const { beforePhases, afterPhases } = useMemo(() => {
    if (!isPlaceholder) {
      if (message.trace_steps && message.trace_steps.length > 0) {
        const allPhases = traceStepsToPhases(message.trace_steps);
        const { before, after } = splitAnswerPhases(allPhases);
        // Append reasoning section if present but not already covered
        if (message.reasoning) {
          const hasReasoning = before.some(p => p.phaseGroup === 'worker_exec' && p.label === '深度推理')
            || after.some(p => p.phaseGroup === 'worker_exec' && p.label === '深度推理');
          if (!hasReasoning) {
            before.push({
              id: 'reasoning-completed',
              phaseGroup: 'worker_exec', label: '深度推理', icon: '🧠',
              content: message.reasoning, detail: '', status: 'completed', timestamp: 0,
            });
          }
        }
        return { beforePhases: before, afterPhases: after };
      }
      // No trace steps: reasoning only (above answer)
      const sections: PhaseSection[] = [];
      if (message.reasoning) {
        sections.push({
          id: 'reasoning-completed',
          phaseGroup: 'worker_exec', label: '深度推理', icon: '🧠',
          content: message.reasoning, detail: '', status: 'completed', timestamp: 0,
        });
      }
      return { beforePhases: sections, afterPhases: [] };
    }
    // Streaming placeholder: ALL non-answer phase sections go above the answer.
    // Don't split at answer boundary during streaming — everything is "before".
    const filtered = phaseSections.filter(p => p.phaseGroup !== 'answer');
    return { beforePhases: filtered, afterPhases: [] };
  }, [isPlaceholder, message, phaseSections]);

  // Answer text: streams in real-time during placeholder, cleaned after completion
  const displayAnswer = useMemo(() => {
    if (isPlaceholder) {
      return streamContent || '';
    }
    if (message.content) {
      const [clean] = extractThinkBlocks(message.content);
      return clean;
    }
    return '';
  }, [isPlaceholder, message.content, streamContent]);

  const handleCopy = () => {
    const text = streamContent || message.content || '';
    navigator.clipboard.writeText(text).then(() => {
      addToast({ type: 'success', message: '已复制到剪贴板' });
    });
  };

  return (
    <div className="message-syha-wrapper">
      <div className="message-syha-avatar">🤖</div>
      <div className="message-syha-body">
        <div className="message-syha-name">syha</div>
        <div className="message-syha">

          {/* Panels before the answer (orchestrator, planning, tool calls, reasoning, etc.) */}
          {beforePhases.map((section, idx) => (
            <PhaseSectionPanel
              key={section.id}
              section={section}
              isFirst={idx === 0}
            />
          ))}

          {/* Answer area — streams progressively during generation, static after completion.
              On streaming, waits for the "generating_answer" / "synthesizing" status signal so that
              process text accumulated in streamContent earlier does not leak outside panels. */}
          {((!isPlaceholder && displayAnswer) || (isPlaceholder && answerStreamingStarted && displayAnswer)) && (
            <div className="message-syha-answer">
              <div className="message-syha-answer-label">
                {isPlaceholder ? '💬 正在生成回答...' : '💡 最终回答'}
              </div>
              <div className="message-syha-text">
                {renderMarkdown(displayAnswer)}
              </div>
            </div>
          )}

          {/* Panels after the answer (reflection, synthesis, etc.) */}
          {afterPhases.map((section, idx) => (
            <PhaseSectionPanel
              key={section.id}
              section={section}
              isFirst={idx === 0 && beforePhases.length === 0}
            />
          ))}

          {/* Initial waiting state — shows status message from agent if available */}
          {isPlaceholder && !displayAnswer && beforePhases.length === 0 && (
            <div className="message-syha-text syha-placeholder-pulse">
              {currentStatusMessage || '正在处理...'}
            </div>
          )}
        </div>

        <div className="message-actions">
          <button className="message-action-btn" title="复制" onClick={handleCopy}>
            <Copy size={15} />
          </button>
          <button className="message-action-btn" title="重新生成">
            <RotateCcw size={15} />
          </button>
          <button className="message-action-btn" title="赞">
            <ThumbsUp size={15} />
          </button>
          <button className="message-action-btn" title="踩">
            <ThumbsDown size={15} />
          </button>
        </div>
      </div>
    </div>
  );
};
