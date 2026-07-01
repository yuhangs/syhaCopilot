import React, { useEffect, useState, useCallback, useRef } from 'react';
import { Search, X } from 'lucide-react';
import { api } from '@/utils/api';
import type { Skill } from '@/types';
import { useUIStore } from '@/stores';
import './Panels.css';

const ICON_OPTIONS = ['📊','📋','🔍','📁','🐍','⚡','🤖','🌐','🛡️','📝','🔧','💡'];
const CATEGORY_OPTIONS = ['data_analysis', 'code_generation', 'file_operation', 'ai_conversation', 'security', 'web_scraping', 'other'];
const CATEGORY_LABELS: Record<string, string> = {
  data_analysis:'数据分析', code_generation:'代码生成', file_operation:'文件操作', ai_conversation:'AI对话', security:'安全', web_scraping:'网页爬虫', other:'其他',
};
const CHAIN_TYPES = ['llm_chain', 'tool_chain', 'conversation_chain', 'sequential_chain'];

export const SkillTab: React.FC = () => {
  const [skills, setSkills] = useState<Skill[]>([]);
  const [loading, setLoading] = useState(true);
  const [search, setSearch] = useState('');
  const [showCreate, setShowCreate] = useState(false);
  const addToast = useUIStore((s) => s.addToast);
  const loadingRef = useRef(false); // guards against concurrent loadSkills calls

  // Create form state
  const [form, setForm] = useState({
    name: '', description: '', icon: '📋', category: 'other', chain_type: 'llm_chain',
    triggerKeywords: '', systemPrompt: '', tools: '', codeTemplate: '',
  });

  const loadSkills = useCallback(async () => {
    if (loadingRef.current) return; // skip if already loading
    loadingRef.current = true;
    try {
      const data = await api.listSkills();
      if (!Array.isArray(data)) {
        setSkills([]);
        return;
      }
      // Deduplicate by ID — guards against Wails bridge duplication
      // or rapid onFocus-triggered concurrent fetch races in WebView2.
      const seen = new Set<string>();
      const unique = data.filter(s => {
        if (!s.id || seen.has(s.id)) return false;
        seen.add(s.id);
        return true;
      });
      setSkills(unique);
    } catch { /* ignore */ }
    finally {
      setLoading(false);
      loadingRef.current = false;
    }
  }, []);

  useEffect(() => {
    loadSkills();
    // Auto-refresh when window regains focus (e.g. user switches back from chat)
    const onFocus = () => loadSkills();
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [loadSkills]);

  const handleDelete = async (id: string) => {
    try {
      await api.deleteSkill(id);
      addToast({ type: 'success', message: '技能已删除' });
      loadSkills();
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
      const skill: Skill = {
        id: '',
        name: form.name.trim(),
        description: form.description.trim(),
        icon: form.icon,
        version: '1.0.0',
        protocol_version: '1.0.0',
        category: form.category,
        chain_type: form.chain_type,
        tags: [],
        trigger_keywords: form.triggerKeywords.split(/[,，]/).map(s=>s.trim()).filter(Boolean),
        system_prompt: form.systemPrompt.trim(),
        tools: form.tools.split(/[,，]/).map(s=>s.trim()).filter(Boolean),
        code_template: form.codeTemplate.trim(),
        usage_count: 0,
        success_rate: 0,
        active: true,
        source: 'manual',
      };
      await api.createSkill(skill);
      addToast({ type: 'success', message: `技能「${skill.name}」已保存到 syha 标准库` });
      setShowCreate(false);
      setForm({ name:'', description:'', icon:'📋', category:'other', chain_type:'llm_chain', triggerKeywords:'', systemPrompt:'', tools:'', codeTemplate:'' });
      loadSkills();
    } catch (e: any) {
      addToast({ type: 'error', message: `保存失败: ${e?.message || e}` });
    }
  };

  const filtered = search
    ? skills.filter(s => s.name.includes(search) || s.description.includes(search))
    : skills;

  // Group skills by source for categorized display
  const builtins = filtered.filter(s => s.source === 'builtin');
  const autoCreated = filtered.filter(s => s.source === 'auto_created');
  const dynamics = filtered.filter(s => s.source !== 'builtin' && s.source !== 'auto_created');

  const renderSkillCards = (skillList: Skill[], label: string, labelColor: string) => {
    if (skillList.length === 0) return null;
    return (
      <div style={{ marginBottom: '8px' }}>
        <div style={{
          fontSize: '11px', fontWeight: 600, color: labelColor,
          padding: '4px 8px', marginBottom: '4px',
          background: 'var(--color-bg3)', borderRadius: '4px',
        }}>{label} · {skillList.length} 个</div>
        <div className="skill-cards">
          {skillList.map(skill => (
            <div key={skill.id} className="skill-card" style={{ position: 'relative' }}>
              <div className="skill-card-icon">{skill.icon}</div>
              <div className="skill-card-name">{skill.name}</div>
              <div className="skill-card-desc">{skill.description}</div>
              {(skill.trigger_keywords?.length > 0) && (
                <div style={{ fontSize:'11px', color:'var(--color-accent)', marginTop:'4px' }}>
                  触发: {skill.trigger_keywords.join(', ')}
                </div>
              )}
              {(skill.category) && (
                <div style={{ fontSize:'11px', color:'var(--color-text-secondary)', marginTop:'2px' }}>
                  {CATEGORY_LABELS[skill.category] || skill.category}
                </div>
              )}
              <div className="skill-card-stats">
                使用 {skill.usage_count} 次 · 成功率 {(skill.success_rate * 100).toFixed(0)}%
              </div>
              <button
                onClick={() => handleDelete(skill.id)}
                title="删除技能"
                style={{
                  position: 'absolute', top: '8px', right: '8px',
                  background: 'none', border: 'none', color: '#94A3B8',
                  cursor: 'pointer', fontSize: '14px', padding: '2px 6px',
                }}
              >🗑</button>
            </div>
          ))}
        </div>
      </div>
    );
  };

  return (
    <div>
      <div className="panel-header-row">
        <h2 className="panel-title">技能</h2>
        <button className="panel-action-btn" onClick={()=>setShowCreate(true)}>+ 新建</button>
      </div>

      <div className="skill-search-container">
        <Search className="search-icon" size={16} />
        <input type="text" placeholder="搜索技能..." className="search-input"
          value={search} onChange={e => setSearch(e.target.value)} />
      </div>

      {/* Create Skill Dialog */}
      {showCreate && (
        <div className="modal-overlay" onClick={()=>setShowCreate(false)}>
          <div className="modal-content" onClick={e=>e.stopPropagation()} style={{ maxWidth: '520px', maxHeight: '80vh', overflow:'auto' }}>
            <div className="modal-header">
              <h3>创建新技能</h3>
              <button className="modal-close" onClick={()=>setShowCreate(false)}><X size={18}/></button>
            </div>
            <div className="modal-body" style={{ display:'flex', flexDirection:'column', gap:'10px' }}>
              <div className="form-row">
                <label>图标</label>
                <div style={{ display:'flex', gap:'4px', flexWrap:'wrap' }}>
                  {ICON_OPTIONS.map(ic => (
                    <button key={ic} onClick={()=>setForm({...form, icon:ic})}
                      style={{
                        fontSize:'18px', padding:'2px 6px', border: form.icon===ic?'2px solid var(--color-accent)':'1px solid var(--color-bd)',
                        borderRadius:'4px', background: form.icon===ic?'var(--color-bg3)':'transparent', cursor:'pointer',
                      }}>{ic}</button>
                  ))}
                </div>
              </div>
              <div className="form-row">
                <label>名称 *</label>
                <input className="mcp-input" value={form.name} onChange={e=>setForm({...form,name:e.target.value})} placeholder="如：CSV 数据分析"/>
              </div>
              <div className="form-row">
                <label>描述 *</label>
                <input className="mcp-input" value={form.description} onChange={e=>setForm({...form,description:e.target.value})} placeholder="技能的功能概述"/>
              </div>
              <div className="form-row">
                <label>分类</label>
                <select className="mcp-input" value={form.category} onChange={e=>setForm({...form,category:e.target.value})}>
                  {CATEGORY_OPTIONS.map(c=><option key={c} value={c}>{CATEGORY_LABELS[c]||c}</option>)}
                </select>
              </div>
              <div className="form-row">
                <label>Chain 类型 (LangChain)</label>
                <select className="mcp-input" value={form.chain_type} onChange={e=>setForm({...form,chain_type:e.target.value})}>
                  {CHAIN_TYPES.map(c=><option key={c} value={c}>{c}</option>)}
                </select>
              </div>
              <div className="form-row">
                <label>触发关键词（逗号分隔）</label>
                <input className="mcp-input" value={form.triggerKeywords} onChange={e=>setForm({...form,triggerKeywords:e.target.value})} placeholder="如：CSV分析, 数据统计"/>
              </div>
              <div className="form-row">
                <label>提示词模板 (Prompt Template) — LangChain Hub 格式</label>
                <textarea className="mcp-input" rows={3} value={form.systemPrompt} onChange={e=>setForm({...form,systemPrompt:e.target.value})} placeholder="当技能被激活时注入给 LLM 的专用提示词模板，支持 {input} 等占位变量"/>
              </div>
              <div className="form-row">
                <label>推荐工具（逗号分隔）</label>
                <input className="mcp-input" value={form.tools} onChange={e=>setForm({...form,tools:e.target.value})} placeholder="如：shell, python"/>
              </div>
              <div className="form-row">
                <label>代码模板（可选）</label>
                <textarea className="mcp-input" rows={4} style={{ fontFamily:'monospace', fontSize:'12px' }} value={form.codeTemplate} onChange={e=>setForm({...form,codeTemplate:e.target.value})} placeholder="技能的代码骨架模板"/>
              </div>
            </div>
            <div className="modal-footer">
              <button className="mcp-action-btn" onClick={()=>setShowCreate(false)}>取消</button>
              <button className="mcp-action-btn" style={{ background:'var(--color-accent)', color:'#fff' }} onClick={handleCreate}>保存到库</button>
            </div>
          </div>
        </div>
      )}

      {loading ? (
        <p style={{ padding: '16px', fontSize: '13px', color: 'var(--color-text-secondary)' }}>加载中...</p>
      ) : filtered.length === 0 ? (
        <p style={{ padding: '16px', fontSize: '13px', color: 'var(--color-text-secondary)' }}>
          {skills.length === 0 ? '暂无技能 — 点击「+ 新建」添加，或让 syha 执行任务后自动沉淀' : '未找到匹配技能'}
        </p>
      ) : (
        <div>
          {renderSkillCards(autoCreated, '🤖 自动创建', '#8B5CF6')}
          {renderSkillCards(dynamics, '📋 自定义', '#3B82F6')}
          {renderSkillCards(builtins, '📦 内置', '#6B7280')}
        </div>
      )}
    </div>
  );
};
