import React, { useEffect, useState, useCallback } from 'react';
import { X } from 'lucide-react';
import { useUIStore } from '@/stores';
import { api } from '@/utils/api';

const MODEL_OPTIONS = ['deepseek-chat', 'gpt-4', 'gpt-3.5-turbo', 'claude-3-opus', 'claude-3-sonnet'];
const AGENT_TYPE_OPTIONS = ['OpenAIFunctionsAgent', 'OneShotZeroAgent', 'ConversationalAgent', 'Custom'];

export const AgentTab: React.FC = () => {
  const [agents, setAgents] = useState<any[]>([]);
  const addToast = useUIStore((s) => s.addToast);
  const [showCreate, setShowCreate] = useState(false);
  const [form, setForm] = useState({
    name: '', description: '', model: 'deepseek-chat', agent_type: 'OpenAIFunctionsAgent',
    temperature: 0.7, max_tokens: 4096, system_prompt: '', tools: '',
  });

  const loadAgents = useCallback(async () => {
    try {
      const data = await api.listAgents();
      setAgents(Array.isArray(data) ? data : []);
    } catch { /* ignore */ }
  }, []);

  useEffect(() => {
    loadAgents();
    const onFocus = () => loadAgents();
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [loadAgents]);

  const handleDelete = async (id: string) => {
    try {
      await api.deleteAgent(id);
      addToast({ type: 'success', message: 'Agent 已删除' });
      loadAgents();
    } catch {
      addToast({ type: 'error', message: '删除失败' });
    }
  };

  const handleCreate = async () => {
    if (!form.name.trim() || !form.description.trim()) {
      addToast({ type: 'error', message: '请填写名称和描述' });
      return;
    }
    try {
      const agent = {
        agent_id: '',
        agent_name: form.name.trim(),
        agent_version: '1.0.0',
        agent_description: form.description.trim(),
        agent_type: form.agent_type,
        model: form.model,
        temperature: form.temperature,
        max_tokens: form.max_tokens,
        tools: form.tools.split(/[,，]/).map((s: string) => s.trim()).filter(Boolean),
        input_variables: ['input'],
        output_variables: ['output'],
        prompt_template: form.system_prompt.trim(),
        max_iterations: 20,
        max_tokens_per_session: 200000,
        timeout_seconds: 600,
        repetition_limit: 3,
        return_intermediate_steps: true,
        enable_multi_agent: false,
        auto_inject: false,
        trigger_keywords: [],
        status: 'idle',
        active: true,
      };
      await api.createAgent(agent);
      addToast({ type: 'success', message: `Agent「${agent.agent_name}」已保存到 syha-data/agents/` });
      setShowCreate(false);
      setForm({ name:'', description:'', model:'deepseek-chat', agent_type:'OpenAIFunctionsAgent',
        temperature:0.7, max_tokens:4096, system_prompt:'', tools:'' });
      loadAgents();
    } catch (e: any) {
      addToast({ type: 'error', message: `保存失败: ${e?.message || e}` });
    }
  };

  const safeAgents = Array.isArray(agents) ? agents : [];

  return (
    <div>
      <div className="panel-header-row">
        <h2 className="panel-title">Agent 管理</h2>
        <button className="panel-action-btn" onClick={()=>setShowCreate(true)}>+ 新建</button>
      </div>

      {/* Create Agent Dialog */}
      {showCreate && (
        <div className="modal-overlay" onClick={()=>setShowCreate(false)}>
          <div className="modal-content" onClick={e=>e.stopPropagation()} style={{ maxWidth: '540px', maxHeight: '80vh', overflow:'auto' }}>
            <div className="modal-header">
              <h3>创建新 Agent</h3>
              <button className="modal-close" onClick={()=>setShowCreate(false)}><X size={18}/></button>
            </div>
            <div className="modal-body" style={{ display:'flex', flexDirection:'column', gap:'10px' }}>
              <div className="form-row">
                <label>名称 *</label>
                <input className="mcp-input" value={form.name} onChange={e=>setForm({...form,name:e.target.value})} placeholder="如：代码审查智能体"/>
              </div>
              <div className="form-row">
                <label>描述 *</label>
                <input className="mcp-input" value={form.description} onChange={e=>setForm({...form,description:e.target.value})} placeholder="Agent 的职责和能力概述"/>
              </div>
              <div className="form-row">
                <label>Agent 类型</label>
                <select className="mcp-input" value={form.agent_type} onChange={e=>setForm({...form,agent_type:e.target.value})}>
                  {AGENT_TYPE_OPTIONS.map(t=><option key={t} value={t}>{t}</option>)}
                </select>
              </div>
              <div className="form-row">
                <label>模型</label>
                <select className="mcp-input" value={form.model} onChange={e=>setForm({...form,model:e.target.value})}>
                  {MODEL_OPTIONS.map(m=><option key={m} value={m}>{m}</option>)}
                </select>
              </div>
              <div className="form-row">
                <label>温度 ({form.temperature})</label>
                <input type="range" min="0" max="2" step="0.1" className="settings-slider"
                  value={form.temperature} onChange={e=>setForm({...form,temperature:parseFloat(e.target.value)})}/>
              </div>
              <div className="form-row">
                <label>最大 Token 数</label>
                <input type="number" className="mcp-input" min={512} max={128000}
                  value={form.max_tokens} onChange={e=>setForm({...form,max_tokens:parseInt(e.target.value)||4096})}/>
              </div>
              <div className="form-row">
                <label>工具列表（逗号分隔）</label>
                <input className="mcp-input" value={form.tools} onChange={e=>setForm({...form,tools:e.target.value})} placeholder="如：file_read, shell_exec, code_exec"/>
              </div>
              <div className="form-row">
                <label>系统提示词（可选）</label>
                <textarea className="mcp-input" rows={3} value={form.system_prompt} onChange={e=>setForm({...form,system_prompt:e.target.value})} placeholder="Agent 的专用系统提示词"/>
              </div>
            </div>
            <div className="modal-footer">
              <button className="mcp-action-btn" onClick={()=>setShowCreate(false)}>取消</button>
              <button className="mcp-action-btn" style={{ background:'var(--color-accent)', color:'#fff' }} onClick={handleCreate}>保存到库</button>
            </div>
          </div>
        </div>
      )}

      {safeAgents.length === 0 ? (
        <p style={{ padding: '16px', fontSize: '13px', color: 'var(--color-text-secondary)' }}>
          暂无 Agent 配置 — 点击「+ 新建」添加自定义智能体，Agent 将保存到 ./syha-data/agents/ 目录
        </p>
      ) : (
        <div style={{ padding: '8px' }}>
          {safeAgents.map((agent) => (
            <div key={agent.agent_id} className={`agent-card ${agent.status === 'idle' ? 'agent-card-inactive' : ''}`} style={{ position: 'relative', marginBottom: '8px' }}>
              <div className="agent-card-header">
                <span className={`agent-card-dot ${agent.status === 'running' ? 'agent-running' : 'agent-waiting'}`} />
                <span className="agent-card-name">{agent.agent_name}</span>
                <span className={`agent-card-tag ${agent.status === 'running' ? 'tag-info' : ''}`}>
                  {agent.status === 'running' ? '运行中' : agent.status === 'idle' ? '空闲' : '已停止'}
                </span>
              </div>
              <div className="agent-card-desc">{agent.agent_description}</div>
              <div className="agent-card-meta" style={{ display:'flex', gap:'12px', flexWrap:'wrap' }}>
                <span>类型: {agent.agent_type}</span>
                <span>模型: {agent.model}</span>
                <span>温度: {agent.temperature}</span>
                {agent.tools?.length > 0 && <span>工具: {agent.tools.join(', ')}</span>}
              </div>
              <div className="agent-card-actions">
                <button className="mcp-action-btn">配置</button>
                <button className="mcp-action-btn">查看日志</button>
                <button className="mcp-action-btn mcp-action-danger" onClick={() => handleDelete(agent.agent_id)}>删除</button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
};
