import React, { useEffect, useState } from 'react';
import type { AgentConfig, Skill, Memory } from '@/types';
import { api } from '@/utils/api';
import { useSessionStore, useUIStore } from '@/stores';
import './Panels.css';

export const WorkspaceTab: React.FC = () => {
  const selectedId = useSessionStore((s) => s.selectedId);
  const sessions = useSessionStore((s) => s.sessions);
  const addToast = useUIStore((s) => s.addToast);
  const [agents, setAgents] = useState<AgentConfig[]>([]);
  const [skills, setSkills] = useState<Skill[]>([]);
  const [memories, setMemories] = useState<Memory[]>([]);
  const [loading, setLoading] = useState(true);

  const currentSession = sessions.find((s) => s.id === selectedId);

  const loadData = () => {
    setLoading(true);
    Promise.all([
      api.getAgentConfigs().then(r => Array.isArray(r) ? r : []).catch(() => []),
      api.listSkills().then(r => Array.isArray(r) ? r : []).catch(() => []),
      api.getMemories().then(r => Array.isArray(r) ? r : []).catch(() => []),
    ]).then(([a, s, m]) => {
      setAgents(a);
      setSkills(s);
      setMemories(m);
      setLoading(false);
    });
  };

  useEffect(() => {
    loadData();
  }, [selectedId]);

  // Subscribe to memory:updated events so the workspace refreshes
  // automatically after the LLM extracts new long-term memories
  // from a conversation turn (runs async after SendMessage returns).
  useEffect(() => {
    const w = window as any;
    const runtime = w.runtime;
    if (!runtime || !runtime.EventsOn) return;

    const handler = (_data: any) => {
      // Reload memories (and all workspace data) when extraction completes
      loadData();
    };

    runtime.EventsOn('memory:updated', handler);
    return () => {
      if (runtime.EventsOff) {
        runtime.EventsOff('memory:updated', handler);
      }
    };
  }, []);
  const handleDeleteSkill = async (id: string) => {
    await api.deleteSkill(id);
    loadData();
  };

  const handleDeleteAgent = async (id: string) => {
    await api.deleteAgentConfig(id);
    loadData();
  };

  if (loading) {
    return (
      <div>
        <h2 className="panel-title">工作区</h2>
        <p style={{ padding: '16px', color: 'var(--color-text-secondary)', fontSize: '13px' }}>
          正在加载工作区数据...
        </p>
      </div>
    );
  }

  return (
    <div>
      <h2 className="panel-title">工作区</h2>

      {/* 当前会话 */}
      <div className="panel-section">
        <div className="panel-section-title">📋 当前会话</div>
        <div className="panel-section-content">
          {currentSession ? (
            <>
              <div className="workspace-session-name">{currentSession.title}</div>
              <div className="workspace-session-stats">
                消息: {currentSession.message_count} · Token: {currentSession.token_count}
              </div>
            </>
          ) : (
            <p style={{ fontSize: '13px', color: 'var(--color-text-secondary)' }}>
              未选择会话
            </p>
          )}
        </div>
      </div>

      <div className="panel-divider" />

      {/* 活跃智能体 */}
      <div className="panel-section">
        <div className="panel-section-title">🎯 活跃智能体</div>
        {agents.length > 0 ? (
          agents.map((agent) => (
            <div key={agent.id} className="workspace-agent" style={{ position: 'relative' }}>
              <span className={`agent-dot agent-${agent.status === 'running' ? 'running' : agent.status === 'idle' ? 'done' : 'waiting'}`} />
              <div className="agent-info" style={{ flex: 1 }}>
                <div className="agent-name">{agent.name}</div>
                <div className="agent-status">{agent.status === 'running' ? '运行中' : agent.status === 'idle' ? '空闲' : '已停止'}</div>
              </div>
              <button
                onClick={() => handleDeleteAgent(agent.id)}
                title="删除"
                style={{ background: 'none', border: 'none', color: '#94A3B8', cursor: 'pointer', fontSize: '16px', padding: '2px 6px' }}
              >🗑</button>
            </div>
          ))
        ) : (
          <p style={{ fontSize: '13px', color: 'var(--color-text-secondary)', padding: '8px 0' }}>
            暂无活跃智能体
          </p>
        )}
      </div>

      <div className="panel-divider" />

      {/* 匹配技能 */}
      <div className="panel-section">
        <div className="panel-section-title">🧩 匹配技能 ({skills.length})</div>
        {skills.length > 0 ? (
          skills.map((skill) => (
            <div key={skill.id} className="workspace-skill" style={{ position: 'relative' }}>
              <div style={{ flex: 1 }}>
                <div className="skill-name">{skill.icon} {skill.name}</div>
                <span className={`skill-match skill-match-${skill.success_rate >= 0.9 ? 'high' : skill.success_rate >= 0.7 ? 'mid' : 'low'}`}>
                  {(skill.success_rate * 100).toFixed(0)}% 匹配
                </span>
              </div>
              <button
                onClick={() => handleDeleteSkill(skill.id)}
                title="删除"
                style={{ background: 'none', border: 'none', color: '#94A3B8', cursor: 'pointer', fontSize: '16px', padding: '2px 6px' }}
              >🗑</button>
            </div>
          ))
        ) : (
          <p style={{ fontSize: '13px', color: 'var(--color-text-secondary)', padding: '8px 0' }}>
            暂无匹配技能
          </p>
        )}
      </div>

      <div className="panel-divider" />

      {/* 相关记忆 */}
      <div className="panel-section">
        <div className="panel-section-title" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <span>🗄️ 相关记忆 ({memories.length})</span>
          {memories.length > 0 && (
            <button
              onClick={async () => {
                if (!window.confirm('确定要清除所有记忆吗？此操作不可撤销，但不会影响会话历史记录。')) return;
                try {
                  await api.forgetAllMemories();
                  addToast({ type: 'info', message: '所有记忆已清除' });
                  loadData();
                } catch {
                  addToast({ type: 'error', message: '清除记忆失败' });
                }
              }}
              style={{
                fontSize: '11px',
                padding: '2px 8px',
                background: 'transparent',
                border: '1px solid var(--color-border)',
                borderRadius: '4px',
                color: 'var(--color-text-tertiary)',
                cursor: 'pointer',
              }}
              title="一键清除所有记忆（不影响会话历史）"
            >
              🗑 清除全部
            </button>
          )}
        </div>
        {memories.length > 0 ? (
          <div className="workspace-memories">
            {memories.map((m) => (
              <div key={m.id} className="memory-item">{m.content}</div>
            ))}
          </div>
        ) : (
          <p style={{ fontSize: '13px', color: 'var(--color-text-secondary)', padding: '8px 0' }}>
            暂无相关记忆
          </p>
        )}
      </div>
    </div>
  );
};
