import React, { useState, useEffect, useCallback, useRef } from 'react';
import type { AppConfig, ModelConfig, EmailTestResult } from '@/types';
import { api } from '@/utils/api';
import { logCatch } from '@/utils/errorLog';

const CONFIG_LOAD_TIMEOUT_MS = 8000;

export const SettingsTab: React.FC = () => {
  const [config, setConfig] = useState<AppConfig | null>(null);
  const [showProxyPwd, setShowProxyPwd] = useState(false);
  const [saving, setSaving] = useState(false);
  const [savedMsg, setSavedMsg] = useState('');
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState('');
  const [testingProxy, setTestingProxy] = useState(false);
  const [proxyTestResult, setProxyTestResult] = useState('');
  const [loadingError, setLoadingError] = useState<string | null>(null);
  const [loadingTimedOut, setLoadingTimedOut] = useState(false);
  const [testingEmail, setTestingEmail] = useState(false);
  const [emailTestResult, setEmailTestResult] = useState<EmailTestResult | null>(null);
  const [showEmailPwd, setShowEmailPwd] = useState(false);
  const loadAttempted = useRef(false);

  // Multi-model state
  const [editingModelIndex, setEditingModelIndex] = useState<number | null>(null);
  const [showAddForm, setShowAddForm] = useState(false);
  const [addProvider, setAddProvider] = useState('openai-compatible');

  const loadConfig = useCallback(() => {
    setLoadingError(null);
    setLoadingTimedOut(false);

    const timeoutId = setTimeout(() => {
      setLoadingTimedOut(true);
      setLoadingError('配置加载超时 — 后端服务未响应。请检查 Wails 运行时是否正常。');
    }, CONFIG_LOAD_TIMEOUT_MS);

    api.getConfig()
      .then((cfg) => {
        clearTimeout(timeoutId);
        // Backward compat: if old "model" field exists, migrate it
        if ((cfg as any).model && !cfg.models) {
          (cfg as any).models = [{ ...(cfg as any).model, id: 'default-model' }];
          (cfg as any).active_model_id = 'default-model';
          delete (cfg as any).model;
        }
        setConfig(cfg);
        setLoadingError(null);
      })
      .catch((err) => {
        clearTimeout(timeoutId);
        const msg = err instanceof Error ? err.message : String(err);
        setLoadingError(msg);
        console.error('[SettingsTab] Failed to load config:', err);
        logCatch('SettingsTab.loadConfig', err);
      });
  }, []);

  useEffect(() => {
    if (!loadAttempted.current) {
      loadAttempted.current = true;
      loadConfig();
    }
  }, [loadConfig]);

  // Update a specific model by index
  const updateModelByIndex = useCallback((idx: number, partial: Partial<ModelConfig>) => {
    setConfig((prev) => {
      if (!prev) return prev;
      const models = [...prev.models];
      models[idx] = { ...models[idx], ...partial };
      return { ...prev, models };
    });
  }, []);

  const updateProxy = useCallback((partial: Partial<AppConfig['proxy']>) => {
    setConfig((prev) => {
      if (!prev) return prev;
      return { ...prev, proxy: { ...prev.proxy, ...partial } };
    });
  }, []);

  const updateAgent = useCallback((partial: Partial<AppConfig['agent']>) => {
    setConfig((prev) => {
      if (!prev) return prev;
      return { ...prev, agent: { ...prev.agent, ...partial } };
    });
  }, []);

  const updateExecution = useCallback((partial: Partial<AppConfig['execution']>) => {
    setConfig((prev) => {
      if (!prev) return prev;
      return { ...prev, execution: { ...prev.execution, ...partial } };
    });
  }, []);

  const updateEmail = useCallback((partial: Partial<AppConfig['email']>) => {
    setConfig((prev) => {
      if (!prev) return prev;
      return { ...prev, email: { ...prev.email, ...partial } };
    });
  }, []);

  const handleTestEmail = useCallback(async () => {
    if (!config) return;
    setTestingEmail(true);
    setEmailTestResult(null);
    try {
      // Save config first so the backend uses latest settings
      await api.updateConfig(config);
      const result = await api.testEmailConnection();
      setEmailTestResult(result);
    } catch (err) {
      setEmailTestResult({
        success: false,
        receive_ok: false,
        send_ok: false,
        receive_msg: '测试失败: ' + (err instanceof Error ? err.message : String(err)),
        send_msg: '',
      });
      logCatch('SettingsTab.handleTestEmail', err);
    } finally {
      setTestingEmail(false);
    }
  }, [config]);

  const handleSave = useCallback(async () => {
    if (!config) return;
    setSaving(true);
    setSavedMsg('');
    try {
      await api.updateConfig(config);
      setSavedMsg('✅ 已保存');
      setTimeout(() => setSavedMsg(''), 2000);
    } catch (err) {
      setSavedMsg('❌ 保存失败');
      logCatch('SettingsTab.handleSave', err);
    } finally {
      setSaving(false);
    }
  }, [config]);

  const handleTestConnection = useCallback(async (modelIdx: number) => {
    if (!config) return;
    const model = config.models[modelIdx];
    if (!model) return;
    setTesting(true);
    setTestResult('');
    try {
      // Save first
      await api.updateConfig(config);
      const isEnterprise = model.provider === 'enterprise';
      
      // Only require proxy test if the model is actually configured to use proxy
      if (isEnterprise && model.use_proxy) {
        const proxyResult = await api.testProxyConnection();
        if (!proxyResult.success) {
          setTestResult(`❌ ${proxyResult.message}`);
          return;
        }
      }

      const result = isEnterprise
        ? await api.testEnterpriseGateway(model.id)
        : await api.testDeepSeekConnection(model.id);

      if (result.success) {
        setTestResult(`✅ 连接成功 (${result.model_name})`);
        if (isEnterprise && result.model_name) {
          updateModelByIndex(modelIdx, { gateway_model: result.model_name });
        }
      } else {
        setTestResult(`❌ ${result.message}`);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setTestResult(`❌ ${msg}`);
      logCatch('SettingsTab.testConnection', err);
    } finally {
      setTesting(false);
      setTimeout(() => setTestResult(''), 6000);
    }
  }, [config, updateModelByIndex]);

  const handleAddModel = useCallback(async () => {
    if (!config) return;
    const id = `model-${Date.now().toString(36)}`;
    const defaults: ModelConfig = addProvider === 'enterprise' ? {
      id, provider: 'enterprise', model: '', base_url: '',
      api_key: '', temperature: 0.7, max_tokens: 4096, use_proxy: false,
      gateway_url: 'http://25.33.38.101:31004/gateway/largeModel',
      secret_key: '', gateway_model: '', p13_account: '', p13_password: '',
      biz_branch_code: '00000',
    } : {
      id, provider: 'openai-compatible', model: '', base_url: 'https://api.openai.com/v1',
      api_key: '', temperature: 0.7, max_tokens: 4096, use_proxy: true,
      gateway_url: '', secret_key: '', gateway_model: '', p13_account: '', p13_password: '',
      biz_branch_code: '',
    };
    try {
      const updatedCfg = await api.addModel(defaults);
      setConfig(updatedCfg);
      setShowAddForm(false);
      setEditingModelIndex(updatedCfg.models.length - 1);
      setSavedMsg('✅ 模型已添加');
      setTimeout(() => setSavedMsg(''), 2000);
    } catch (err) {
      setSavedMsg('❌ 添加失败');
      logCatch('SettingsTab.handleAddModel', err);
    }
  }, [config, addProvider]);

  const handleRemoveModel = useCallback(async (modelID: string) => {
    if (!config || config.models.length <= 1) return;
    try {
      const updatedCfg = await api.removeModel(modelID);
      setConfig(updatedCfg);
      setEditingModelIndex(null);
      setSavedMsg('✅ 模型已删除');
      setTimeout(() => setSavedMsg(''), 2000);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setSavedMsg(`❌ ${msg}`);
      logCatch('SettingsTab.handleRemoveModel', err);
    }
  }, [config]);

  const handleSetActive = useCallback(async (modelID: string) => {
    if (!config) return;
    try {
      const updatedCfg = await api.setActiveModel(modelID);
      setConfig(updatedCfg);
      setSavedMsg('✅ 已切换激活模型');
      setTimeout(() => setSavedMsg(''), 2000);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      // Show the backend error directly so users see what's missing
      if (msg.includes('邮箱') || msg.includes('测试连接') || msg.includes('启用邮箱')) {
        setSavedMsg(`⚠️ ${msg}`);
      } else {
        setSavedMsg(`❌ ${msg}`);
      }
      // Keep email-related warnings visible longer
      setTimeout(() => setSavedMsg(''), msg.includes('邮箱') ? 10000 : 4000);
      logCatch('SettingsTab.handleSetActive', err);
    }
  }, [config]);

  const handleTestProxy = useCallback(async () => {
    if (!config) return;
    setTestingProxy(true);
    setProxyTestResult('');
    try {
      await api.updateConfig(config);
      const result = await api.testProxyConnection();
      if (result.success) {
        setProxyTestResult('✅ 代理连接成功');
      } else {
        setProxyTestResult(`❌ ${result.message}`);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setProxyTestResult(`❌ ${msg}`);
      logCatch('SettingsTab.testProxy', err);
    } finally {
      setTestingProxy(false);
      setTimeout(() => setProxyTestResult(''), 6000);
    }
  }, [config]);

  // Loading state
  if (!config && !loadingError) {
    return (
      <div>
        <h2 className="panel-title">设置</h2>
        <div style={{
          display: 'flex', flexDirection: 'column',
          alignItems: 'center', justifyContent: 'center',
          padding: '32px 16px', textAlign: 'center',
        }}>
          <div style={{
            width: '32px', height: '32px',
            border: '3px solid #E2E8F0',
            borderTopColor: 'var(--color-primary, #2563A8)',
            borderRadius: '50%', animation: 'spin 0.8s linear infinite',
            marginBottom: '12px',
          }} />
          <p style={{ fontSize: '13px', color: 'var(--color-text-secondary)', marginBottom: '4px' }}>
            正在加载配置...
          </p>
          <p style={{ fontSize: '11px', color: 'var(--color-text-secondary)', opacity: 0.6 }}>
            {loadingTimedOut ? '等待后端响应超时' : '从后端获取应用配置'}
          </p>
        </div>
      </div>
    );
  }

  // Error state
  if (loadingError) {
    return (
      <div>
        <h2 className="panel-title">设置</h2>
        <div style={{
          display: 'flex', flexDirection: 'column',
          alignItems: 'center', justifyContent: 'center',
          padding: '24px 16px', textAlign: 'center',
        }}>
          <div style={{ fontSize: '32px', marginBottom: '8px' }}>⚠️</div>
          <p style={{ fontSize: '14px', fontWeight: 600, color: '#991B1B', marginBottom: '6px' }}>
            配置加载失败
          </p>
          <p style={{ fontSize: '12px', color: '#7F1D1D', marginBottom: '4px', lineHeight: 1.5, maxWidth: '260px' }}>
            {loadingError}
          </p>
          <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', justifyContent: 'center', marginTop: '12px' }}>
            <button onClick={loadConfig} style={{
              padding: '6px 16px', background: '#DC2626', color: '#FFF',
              border: 'none', borderRadius: '6px', fontSize: '13px', fontWeight: 500, cursor: 'pointer',
            }}>重试</button>
            <button onClick={() => { setLoadingError(null); setConfig(null); }} style={{
              padding: '6px 16px', background: 'transparent', color: '#991B1B',
              border: '1px solid #FCA5A5', borderRadius: '6px', fontSize: '13px', cursor: 'pointer',
            }}>取消</button>
          </div>
        </div>
      </div>
    );
  }

  const { agent, proxy, execution, email } = config!;

  // Build action buttons row
  const renderActionButtons = () => (
    <div style={{
      display: 'flex', alignItems: 'center', gap: '8px', marginTop: '16px', flexWrap: 'wrap',
    }}>
      <button className="settings-save-btn" onClick={handleSave} disabled={saving}>
        {saving ? '保存中...' : '💾 保存配置'}
      </button>
      {savedMsg && (
        <span style={{ fontSize: '12px', color: savedMsg.startsWith('✅') ? '#059669' : '#DC2626' }}>
          {savedMsg}
        </span>
      )}
      {testResult && (
        <span style={{ fontSize: '12px', color: testResult.startsWith('✅') ? '#166534' : '#991B1B' }}>
          {testResult}
        </span>
      )}
    </div>
  );

  return (
    <div>
      <h2 className="panel-title">设置</h2>

      <SettingsGroup title="▼ 模型配置" defaultOpen>
        {/* Model cards */}
        {config!.models.map((m, idx) => {
          const isActive = m.id === config!.active_model_id;
          const isEditing = editingModelIndex === idx;
          const isEnterprise = m.provider === 'enterprise';
          return (
            <div key={m.id} style={{
              border: `1px solid ${isActive ? '#3B82F6' : '#E2E8F0'}`,
              borderRadius: '8px', marginBottom: '8px', overflow: 'hidden',
              background: isActive ? '#F0F7FF' : '#FAFBFC',
            }}>
              {/* Card header */}
              <div
                onClick={() => setEditingModelIndex(isEditing ? null : idx)}
                style={{
                  display: 'flex', alignItems: 'center', justifyContent: 'space-between',
                  padding: '8px 12px', cursor: 'pointer',
                  borderBottom: isEditing ? '1px solid #E2E8F0' : 'none',
                }}
              >
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  <span style={{ fontSize: isEditing ? '14px' : '13px' }}>
                    {isEditing ? '▼' : '▶'}
                  </span>
                  <span style={{ fontSize: '13px', fontWeight: 500 }}>
                    {m.id}
                  </span>
                  {isActive && (
                    <span style={{
                      fontSize: '10px', fontWeight: 600, color: '#FFF',
                      background: '#3B82F6', padding: '1px 8px', borderRadius: '10px',
                    }}>
                      激活
                    </span>
                  )}
                </div>
                <div style={{ display: 'flex', gap: '6px', fontSize: '12px' }}>
                  {!isActive && (
                    <button
                      onClick={(e) => { e.stopPropagation(); handleSetActive(m.id); }}
                      style={{
                        padding: '3px 8px', background: '#EFF6FF', color: '#2563A8',
                        border: '1px solid #BFDBFE', borderRadius: '4px',
                        cursor: 'pointer', fontSize: '11px', fontWeight: 500,
                      }}
                      title="设为激活模型"
                    >
                      启用
                    </button>
                  )}
                  <button
                    onClick={(e) => { e.stopPropagation(); handleRemoveModel(m.id); }}
                    disabled={config!.models.length <= 1}
                    style={{
                      padding: '3px 10px', background: '#FEF2F2', color: '#991B1B',
                      border: '1px solid #FECACA', borderRadius: '4px',
                      cursor: config!.models.length <= 1 ? 'not-allowed' : 'pointer',
                      fontSize: '11px', fontWeight: 500,
                      opacity: config!.models.length <= 1 ? 0.4 : 1,
                    }}
                    title={config!.models.length <= 1 ? '无法删除最后一个模型' : '删除此模型'}
                  >
                    删除
                  </button>
                  {config!.models.length <= 1 && (
                    <span style={{ fontSize: '10px', color: 'var(--color-text-tertiary)' }}>
                      至少保留一个
                    </span>
                  )}
                </div>
              </div>

              {/* Expandable form */}
              {isEditing && (
                <div style={{ padding: '10px 12px' }}>
                  {/* Provider selector (move between template types) */}
                  <div className="settings-field">
                    <label className="settings-label">类型</label>
                    <select
                      className="settings-select"
                      value={m.provider}
                      onChange={(e) => updateModelByIndex(idx, {
                        provider: e.target.value,
                        model: '', gateway_model: '',
                      })}
                    >
                      <option value="openai-compatible">OpenAI 兼容</option>
                      <option value="enterprise">内网大模型网关</option>
                    </select>
                  </div>

                  {isEnterprise ? (
                    <>
                      <div className="settings-field">
                        <label className="settings-label">网关地址</label>
                        <input type="text" className="settings-input"
                          value={m.gateway_url || ''}
                          onChange={(e) => updateModelByIndex(idx, { gateway_url: e.target.value })}
                          placeholder="http://25.33.38.101:31004/gateway/largeModel"
                          autoComplete="off"
                        />
                      </div>
                      <div className="settings-field">
                        <label className="settings-label">授权密钥</label>
                        <div className="settings-password">
                          <input type="password" className="settings-input"
                            value={m.secret_key || ''}
                            onChange={(e) => updateModelByIndex(idx, {
                              secret_key: e.target.value, gateway_model: '',
                            })}
                            placeholder="输入网关授权密钥"
                            autoComplete="off"
                          />
                        </div>
                      </div>
                      {m.gateway_model && (
                        <div className="settings-field">
                          <label className="settings-label">识别模型</label>
                          <input type="text" className="settings-input" value={m.gateway_model}
                            readOnly disabled
                            style={{ background: '#F1F5F9', cursor: 'not-allowed' }}
                          />
                        </div>
                      )}
                    </>
                  ) : (
                    <>
                      <div className="settings-field">
                        <label className="settings-label">模型名称</label>
                        <input type="text" className="settings-input"
                          value={m.model || ''}
                          onChange={(e) => updateModelByIndex(idx, { model: e.target.value })}
                          placeholder="gpt-4o"
                          autoComplete="off"
                        />
                      </div>
                      <div className="settings-field">
                        <label className="settings-label">API 地址</label>
                        <input type="text" className="settings-input"
                          value={m.base_url || ''}
                          onChange={(e) => updateModelByIndex(idx, { base_url: e.target.value })}
                          placeholder="https://api.openai.com/v1"
                          autoComplete="off"
                        />
                      </div>
                      <div className="settings-field">
                        <label className="settings-label">API Key</label>
                        <div className="settings-password">
                          <input type="password" className="settings-input"
                            value={m.api_key || ''}
                            onChange={(e) => updateModelByIndex(idx, { api_key: e.target.value })}
                            placeholder="sk-..."
                            autoComplete="off"
                          />
                        </div>
                      </div>
                    </>
                  )}

                  {/* Common: Temperature */}
                  <div className="settings-field">
                    <label className="settings-label">
                      温度 <span className="settings-value">{(m.temperature ?? 0.7).toFixed(1)}</span>
                    </label>
                    <input type="range" className="settings-slider" min="0" max="2" step="0.1"
                      value={m.temperature ?? 0.7}
                      onChange={(e) => updateModelByIndex(idx, { temperature: parseFloat(e.target.value) })}
                    />
                  </div>

                  {/* Use proxy checkbox */}
                  <div className="settings-field">
                    <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                      <input type="checkbox"
                        checked={m.use_proxy || false}
                        onChange={(e) => updateModelByIndex(idx, { use_proxy: e.target.checked })}
                        style={{ width: '16px', height: '16px', cursor: 'pointer' }}
                      />
                      通过代理访问
                    </label>
                  </div>

                  {/* Per-model test connection */}
                  <button
                    onClick={() => handleTestConnection(idx)}
                    disabled={testing}
                    style={{
                      padding: '5px 12px', background: '#2563A8', color: '#FFF',
                      border: 'none', borderRadius: '6px', fontSize: '12px', fontWeight: 500,
                      cursor: testing ? 'default' : 'pointer', marginTop: '8px',
                    }}
                  >
                    {testing ? '测试中...' : '🔄 测试连接'}
                  </button>
                </div>
              )}
            </div>
          );
        })}

        {/* Add model button */}
        {!showAddForm ? (
          <button
            onClick={() => setShowAddForm(true)}
            style={{
              width: '100%', padding: '8px', marginTop: '8px',
              background: 'transparent', color: '#2563A8', border: '2px dashed #BFDBFE',
              borderRadius: '8px', cursor: 'pointer', fontSize: '13px', fontWeight: 500,
            }}
          >
            + 添加模型
          </button>
        ) : (
          <div style={{
            border: '2px dashed #BFDBFE', borderRadius: '8px', padding: '12px', marginTop: '8px',
          }}>
            <div className="settings-field">
              <label className="settings-label">选择模板</label>
              <select className="settings-select" value={addProvider}
                onChange={(e) => setAddProvider(e.target.value)}
              >
                <option value="openai-compatible">OpenAI 兼容模板</option>
                <option value="enterprise">内网大模型网关模板</option>
              </select>
            </div>
            <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginBottom: '10px' }}>
              {addProvider === 'enterprise'
                ? '需要配置网关地址和授权密钥，通过测试连接自动识别模型名称。'
                : '适用于所有 OpenAI 兼容 API，填写 API 地址、模型名和密钥即可。'}
            </p>
            <div style={{ display: 'flex', gap: '8px' }}>
              <button onClick={handleAddModel} style={{
                padding: '6px 16px', background: '#2563A8', color: '#FFF',
                border: 'none', borderRadius: '6px', fontSize: '12px', fontWeight: 500, cursor: 'pointer',
              }}>
                ✓ 确认添加
              </button>
              <button onClick={() => setShowAddForm(false)} style={{
                padding: '6px 16px', background: 'transparent', color: '#6B7280',
                border: '1px solid #D1D5DB', borderRadius: '6px', fontSize: '12px', cursor: 'pointer',
              }}>
                取消
              </button>
            </div>
          </div>
        )}

        {renderActionButtons()}
      </SettingsGroup>

      <SettingsGroup title="▶ Agent 行为">
        <div className="settings-field">
          <label className="settings-label">最大迭代步数</label>
          <input type="number" className="settings-input"
            value={agent.max_iterations}
            onChange={(e) => updateAgent({ max_iterations: parseInt(e.target.value, 10) || 20 })}
            min={3} max={100}
          />
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
            Agent 每次任务的最大执行步数（默认 20，超出后自动停止）
          </p>
        </div>
        <div className="settings-field">
          <label className="settings-label">重规划次数</label>
          <input type="number" className="settings-input"
            value={agent.max_replan_rounds ?? 3}
            onChange={(e) => updateAgent({ max_replan_rounds: parseInt(e.target.value, 10) || 3 })}
            min={1} max={10}
          />
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
            多 Agent 模式下，结果不充分时可重新规划并执行的最大次数（默认 3，设为 1 禁用重规划）
          </p>
        </div>
        <div className="settings-field">
          <label className="settings-label">超时时间 (秒)</label>
          <input type="number" className="settings-input"
            value={agent.timeout_seconds}
            onChange={(e) => updateAgent({ timeout_seconds: parseInt(e.target.value, 10) || 600 })}
            min={30} max={3600}
          />
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
            Agent 单次 HTTP 请求的最大等待时间（默认 600 秒）
          </p>
        </div>
        <div className="settings-field">
          <label className="settings-label">操作死循环检测</label>
          <input type="number" className="settings-input"
            value={agent.repetition_limit}
            onChange={(e) => updateAgent({ repetition_limit: parseInt(e.target.value, 10) || 3 })}
            min={1} max={10}
          />
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
            检测操作循环（相同工具+相同入参+相同出参）重复多少次后判定为死循环并终止（默认 3）
          </p>
        </div>
        <div className="settings-field">
          <label className="settings-label">浏览器快速通道迭代次数</label>
          <input type="number" className="settings-input"
            value={agent.max_browser_iterations ?? 8}
            onChange={(e) => updateAgent({ max_browser_iterations: parseInt(e.target.value, 10) || 8 })}
            min={3} max={50}
          />
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
            浏览器操作任务的工具调用最大轮数（默认 8，超出后强制给出结果）
          </p>
        </div>
        <div className="settings-field">
          <label className="settings-label">邮件处理迭代次数</label>
          <input type="number" className="settings-input"
            value={agent.max_email_iterations ?? 10}
            onChange={(e) => updateAgent({ max_email_iterations: parseInt(e.target.value, 10) || 10 })}
            min={3} max={50}
          />
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
            邮件处理任务的工具调用最大轮数（默认 10，超出后强制给出结果）
          </p>
        </div>

        <div style={{ marginTop: '12px', display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
          <button className="settings-save-btn" onClick={handleSave} disabled={saving}>
            {saving ? '保存中...' : '💾 保存配置'}
          </button>
          {savedMsg && (
            <span style={{ fontSize: '12px', color: savedMsg.startsWith('✅') ? '#059669' : '#DC2626' }}>
              {savedMsg}
            </span>
          )}
        </div>
      </SettingsGroup>

      <SettingsGroup title="▶ 代理设置">
        <div className="settings-field">
          <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
            <input
              type="checkbox"
              checked={proxy.enabled || false}
              onChange={(e) => updateProxy({ enabled: e.target.checked })}
              style={{ width: '16px', height: '16px', cursor: 'pointer' }}
            />
            启用代理
          </label>
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px', marginLeft: '24px' }}>
            开启后，LLM 外网模型和子进程外网访问将经过代理服务器
          </p>
        </div>

        {proxy.enabled && (
          <>
            <div className="settings-field">
              <label className="settings-label">代理地址（URL）</label>
              <input
                type="text"
                className="settings-input"
                value={proxy.url || ''}
                onChange={(e) => updateProxy({ url: e.target.value })}
                placeholder="http://proxy.company.com:8080"
                autoComplete="off"
              />
              <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
                格式：http://地址:端口，需要包含协议头
              </p>
            </div>

            <div className="settings-field">
              <label className="settings-label">用户名（可选）</label>
              <input
                type="text"
                className="settings-input"
                value={proxy.username || ''}
                onChange={(e) => updateProxy({ username: e.target.value })}
                placeholder="domain\\user 或 user"
                autoComplete="off"
              />
            </div>

            <div className="settings-field">
              <label className="settings-label">密码（可选）</label>
              <div className="settings-password">
                <input
                  type={showProxyPwd ? 'text' : 'password'}
                  className="settings-input"
                  value={proxy.password || ''}
                  onChange={(e) => updateProxy({ password: e.target.value })}
                  placeholder="代理认证密码"
                  autoComplete="off"
                />
                <button
                  className="settings-password-toggle"
                  onClick={() => setShowProxyPwd((v) => !v)}
                  type="button"
                  title={showProxyPwd ? '隐藏' : '显示'}
                >
                  {showProxyPwd ? '🙈' : '👁'}
                </button>
              </div>
            </div>

            <div className="settings-field">
              <label className="settings-label">不走代理的地址（NO_PROXY）</label>
              <input
                type="text"
                className="settings-input"
                value={proxy.no_proxy || ''}
                onChange={(e) => updateProxy({ no_proxy: e.target.value })}
                placeholder="localhost,127.0.0.1,10.0.0.0/8,*.internal.com"
                autoComplete="off"
              />
              <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
                逗号分隔，支持通配符（*.internal.com）和 CIDR（10.0.0.0/8）
              </p>
            </div>

            <div className="settings-divider" />

            <div className="settings-field">
              <label className="settings-label">pip 镜像源</label>
              <input
                type="text"
                className="settings-input"
                value={proxy.pip_mirror_url || ''}
                onChange={(e) => updateProxy({ pip_mirror_url: e.target.value })}
                placeholder="https://mirrors.tencent.com/pypi/simple/"
                autoComplete="off"
              />
              <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
                留空使用 PyPI 官方源。建议使用国内镜像加速（腾讯 / 清华 / 阿里云）
              </p>
            </div>

            <div className="settings-field">
              <label className="settings-label">npm 镜像源</label>
              <input
                type="text"
                className="settings-input"
                value={proxy.npm_registry_url || ''}
                onChange={(e) => updateProxy({ npm_registry_url: e.target.value })}
                placeholder="https://mirrors.tencent.com/npm/"
                autoComplete="off"
              />
              <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
                留空使用 npm 官方源。建议使用国内镜像加速
              </p>
            </div>

            <div style={{
              background: '#FFF3CD', border: '1px solid #FFC107',
              borderRadius: '6px', padding: '8px 12px', marginTop: '8px',
              fontSize: '11px', color: '#856404', lineHeight: 1.5,
            }}>
              💡 提示：内网模型请在「模型配置」中关闭「当前模型通过代理访问」选项。<br />
              🔒 MCP 服务出于安全限制仅支持内网直连，不经过代理。
            </div>
          </>
        )}

        <div style={{ marginTop: '12px', display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
          <button className="settings-save-btn" onClick={handleSave} disabled={saving}>
            {saving ? '保存中...' : '💾 保存配置'}
          </button>
          <button
            className="settings-test-btn"
            onClick={handleTestProxy}
            disabled={testingProxy || !proxy.enabled || !proxy.url}
            title={!proxy.enabled || !proxy.url ? '请先启用代理并填写地址' : '测试代理服务器连通性'}
          >
            {testingProxy ? '测试中...' : '🔍 测试代理连接'}
          </button>
          {savedMsg && (
            <span style={{ marginLeft: '8px', fontSize: '12px', color: 'var(--color-text-secondary)' }}>
              {savedMsg}
            </span>
          )}
          {proxyTestResult && (
            <span style={{ marginLeft: '8px', fontSize: '12px', color: proxyTestResult.startsWith('✅') ? '#059669' : '#DC2626' }}>
              {proxyTestResult}
            </span>
          )}
        </div>
      </SettingsGroup>

      <SettingsGroup title="▶ 浏览器自动化" defaultOpen>
        <div className="settings-field">
          <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
            <input
              type="checkbox"
              checked={execution.enable_browser || false}
              onChange={(e) => updateExecution({ enable_browser: e.target.checked })}
              style={{ width: '16px', height: '16px', cursor: 'pointer' }}
            />
            启用浏览器自动化
          </label>
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px', marginLeft: '24px' }}>
            开启后，Agent 可通过 Chromium 浏览器进行网页搜索、信息抓取、页面操作等自动化任务
          </p>
        </div>

        {execution.enable_browser && (
          <>
            <div className="settings-field">
              <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                <input
                  type="checkbox"
                  checked={execution.browser_headless || false}
                  onChange={(e) => updateExecution({ browser_headless: e.target.checked })}
                  style={{ width: '16px', height: '16px', cursor: 'pointer' }}
                />
                无头模式（后台运行，不显示窗口）
              </label>
              <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px', marginLeft: '24px' }}>
                关闭无头模式时，浏览器窗口可见，适合调试或需要手动交互的场景
              </p>
            </div>

            <div className="settings-field">
              <label className="settings-label">浏览器操作超时（秒）</label>
              <input type="number" className="settings-input"
                value={execution.browser_timeout || 30}
                onChange={(e) => updateExecution({ browser_timeout: parseInt(e.target.value, 10) || 30 })}
                min={5} max={120}
              />
              <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
                单次浏览器操作的最大等待时间（默认 30 秒）
              </p>
            </div>

            <div className="settings-field">
              <label className="settings-label">登录等待超时（秒）</label>
              <input type="number" className="settings-input"
                value={execution.browser_login_timeout || 300}
                onChange={(e) => updateExecution({ browser_login_timeout: parseInt(e.target.value, 10) || 300 })}
                min={30} max={900}
              />
              <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
                遇到登录页面时，等待用户手动登录的最大时间（默认 300 秒）
              </p>
            </div>

            <div style={{
              background: '#F0FDF4', border: '1px solid #86EFAC',
              borderRadius: '6px', padding: '8px 12px', marginTop: '8px',
              fontSize: '11px', color: '#166534', lineHeight: 1.5,
            }}>
              💡 提示：浏览器需安装 Chromium 或 Chrome。启用后重启应用生效。<br />
              🌐 浏览器可执行：网页导航、内容抓取、点击链接、填写表单等操作。
            </div>
          </>
        )}

        <div style={{ marginTop: '12px', display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
          <button className="settings-save-btn" onClick={handleSave} disabled={saving}>
            {saving ? '保存中...' : '💾 保存配置'}
          </button>
          {savedMsg && (
            <span style={{ fontSize: '12px', color: savedMsg.startsWith('✅') ? '#059669' : '#DC2626' }}>
              {savedMsg}
            </span>
          )}
        </div>
      </SettingsGroup>

      <SettingsGroup title="▶ 邮箱配置" defaultOpen>
        <div className="settings-field">
          <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
            <input
              type="checkbox"
              checked={email.enabled || false}
              onChange={(e) => updateEmail({ enabled: e.target.checked })}
              style={{ width: '16px', height: '16px', cursor: 'pointer' }}
            />
            启用邮箱功能
          </label>
          <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px', marginLeft: '24px' }}>
            开启后，Agent 可通过 email_search、email_send 等工具进行邮件查询和发送
          </p>
        </div>

        {email.enabled && (
          <>
            {/* 收件协议 */}
            <div style={{ marginTop: '12px', padding: '10px', background: '#f9fafb', borderRadius: '6px', border: '1px solid #e5e7eb' }}>
              <div style={{ fontSize: '12px', fontWeight: 600, marginBottom: '8px', color: '#374151' }}>📥 收件设置</div>

              <div className="settings-field">
                <label className="settings-label">协议</label>
                <select className="settings-input"
                  value="pop3"
                  disabled
                  style={{ background: '#f3f4f6', color: '#6b7280', cursor: 'not-allowed' }}>
                  <option value="pop3">POP3（预设）</option>
                </select>
                <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
                  收件协议固定为 POP3，不可更改
                </p>
              </div>

              <div style={{ display: 'flex', gap: '8px' }}>
                <div className="settings-field" style={{ flex: 3 }}>
                  <label className="settings-label">收件服务器地址</label>
                  <input type="text" className="settings-input"
                    value={email.receive_server || 'cpicmail.cpic.com.cn'}
                    readOnly
                    disabled
                    style={{ background: '#f3f4f6', color: '#6b7280', cursor: 'not-allowed' }}
                    title="收件服务器地址固定为 cpicmail.cpic.com.cn，不可更改"
                  />
                </div>
                <div className="settings-field" style={{ flex: 1 }}>
                  <label className="settings-label">端口</label>
                  <input type="number" className="settings-input"
                    value={email.receive_port || 110}
                    readOnly
                    disabled
                    style={{ background: '#f3f4f6', color: '#6b7280', cursor: 'not-allowed' }}
                    title="收件端口固定为 110，不可更改"
                  />
                </div>
              </div>

              <div className="settings-field">
                <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  <input type="checkbox"
                    checked={email.receive_tls !== false}
                    onChange={(e) => updateEmail({ receive_tls: e.target.checked })}
                    style={{ width: '14px', height: '14px', cursor: 'pointer' }}
                  />
                  使用 TLS 加密连接
                </label>
              </div>

              <div className="settings-field">
                <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  <input type="checkbox"
                    checked={email.require_receive_auth !== false}
                    onChange={(e) => updateEmail({ require_receive_auth: e.target.checked })}
                    style={{ width: '14px', height: '14px', cursor: 'pointer' }}
                  />
                  收件需要认证
                </label>
              </div>
            </div>

            {/* 发件设置 */}
            <div style={{ marginTop: '12px', padding: '10px', background: '#f9fafb', borderRadius: '6px', border: '1px solid #e5e7eb' }}>
              <div style={{ fontSize: '12px', fontWeight: 600, marginBottom: '8px', color: '#374151' }}>📤 发件设置 (SMTP)</div>

              <div style={{ display: 'flex', gap: '8px' }}>
                <div className="settings-field" style={{ flex: 3 }}>
                  <label className="settings-label">SMTP 服务器地址</label>
                  <input type="text" className="settings-input"
                    value={email.smtp_host || ''}
                    onChange={(e) => updateEmail({ smtp_host: e.target.value })}
                    placeholder="smtp.example.com"
                  />
                </div>
                <div className="settings-field" style={{ flex: 1 }}>
                  <label className="settings-label">端口</label>
                  <input type="number" className="settings-input"
                    value={email.smtp_port || 465}
                    onChange={(e) => updateEmail({ smtp_port: parseInt(e.target.value, 10) || 465 })}
                    min={1} max={65535}
                  />
                </div>
              </div>

              <div className="settings-field">
                <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  <input type="checkbox"
                    checked={email.smtp_tls !== false}
                    onChange={(e) => updateEmail({ smtp_tls: e.target.checked })}
                    style={{ width: '14px', height: '14px', cursor: 'pointer' }}
                  />
                  使用 TLS/SSL 加密
                </label>
              </div>

              <div className="settings-field">
                <label className="settings-label" style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  <input type="checkbox"
                    checked={email.require_auth !== false}
                    onChange={(e) => updateEmail({ require_auth: e.target.checked })}
                    style={{ width: '14px', height: '14px', cursor: 'pointer' }}
                  />
                  发件需要认证
                </label>
              </div>
            </div>

            {/* 账号信息 */}
            <div style={{ marginTop: '12px', padding: '10px', background: '#f9fafb', borderRadius: '6px', border: '1px solid #e5e7eb' }}>
              <div style={{ fontSize: '12px', fontWeight: 600, marginBottom: '8px', color: '#374151' }}>🔑 账号信息</div>

              <div className="settings-field">
                <label className="settings-label">邮箱账号</label>
                <input type="email" className="settings-input"
                  value={email.account || ''}
                  onChange={(e) => updateEmail({ account: e.target.value })}
                  placeholder="user@example.com"
                />
              </div>

              <div className="settings-field">
                <label className="settings-label">密码</label>
                <div style={{ display: 'flex', gap: '4px' }}>
                  <input
                    type={showEmailPwd ? 'text' : 'password'}
                    className="settings-input" style={{ flex: 1 }}
                    value={email.password || ''}
                    onChange={(e) => updateEmail({ password: e.target.value })}
                    placeholder="邮箱密码或授权码"
                  />
                  <button
                    onClick={() => setShowEmailPwd(!showEmailPwd)}
                    style={{
                      padding: '4px 10px', border: '1px solid #d1d5db',
                      borderRadius: '4px', background: '#fff', cursor: 'pointer',
                      fontSize: '11px', whiteSpace: 'nowrap',
                    }}
                  >{showEmailPwd ? '隐藏' : '显示'}</button>
                </div>
              </div>

              <div className="settings-field">
                <label className="settings-label">搜索结果上限</label>
                <input type="number" className="settings-input"
                  value={email.max_search_results || 50}
                  onChange={(e) => updateEmail({ max_search_results: parseInt(e.target.value, 10) || 50 })}
                  min={10} max={500}
                />
                <p style={{ fontSize: '11px', color: 'var(--color-text-tertiary)', marginTop: '4px' }}>
                  单次邮件搜索返回的最大数量（10-500，默认 50）
                </p>
              </div>
            </div>

            {/* 测试连接 */}
            <div style={{ marginTop: '12px', display: 'flex', flexDirection: 'column', gap: '8px' }}>
              <button
                onClick={handleTestEmail}
                disabled={testingEmail || !email.receive_server || !email.smtp_host || !email.account}
                style={{
                  padding: '8px 16px',
                  background: testingEmail ? '#9ca3af' : '#2563eb',
                  color: '#fff', border: 'none', borderRadius: '6px',
                  cursor: testingEmail ? 'not-allowed' : 'pointer',
                  fontSize: '13px', fontWeight: 500,
                }}
              >
                {testingEmail ? '⏳ 测试中...' : '🔍 测试连接'}
              </button>

              {emailTestResult && (
                <div style={{
                  padding: '10px 12px', borderRadius: '6px', fontSize: '12px', lineHeight: 1.6,
                  background: emailTestResult.success ? '#F0FDF4' : '#FEF2F2',
                  border: `1px solid ${emailTestResult.success ? '#86EFAC' : '#FECACA'}`,
                  color: emailTestResult.success ? '#166534' : '#991B1B',
                }}>
                  <div style={{ fontWeight: 600, marginBottom: '4px' }}>
                    {emailTestResult.success ? '✅ 连接测试全部通过' : '❌ 连接测试失败'}
                  </div>
                  <div>📥 收件: {emailTestResult.receive_ok ? '✅ ' : '❌ '}{emailTestResult.receive_msg}</div>
                  <div>📤 发件: {emailTestResult.send_ok ? '✅ ' : '❌ '}{emailTestResult.send_msg}</div>
                </div>
              )}
            </div>

          </>
        )}

        <div style={{ marginTop: '12px', display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
          <button className="settings-save-btn" onClick={handleSave} disabled={saving}>
            {saving ? '保存中...' : '💾 保存配置'}
          </button>
          {savedMsg && (
            <span style={{ fontSize: '12px', color: savedMsg.startsWith('✅') ? '#059669' : '#DC2626' }}>
              {savedMsg}
            </span>
          )}
        </div>
      </SettingsGroup>

      <SettingsGroup title="▶ 安全策略" />
      <SettingsGroup title="▶ 代码执行" />
      <SettingsGroup title="▶ 界面" />
      <SettingsGroup title="▶ 关于" />
    </div>
  );
};

interface SettingsGroupProps {
  title: string;
  defaultOpen?: boolean;
  children?: React.ReactNode;
}

const SettingsGroup: React.FC<SettingsGroupProps> = ({ title, defaultOpen, children }) => {
  const [open, setOpen] = useState(defaultOpen || false);

  return (
    <div className={`settings-group ${open ? 'settings-group-open' : ''}`}>
      <div className="settings-group-header" onClick={() => setOpen(!open)}>
        {title.replace(/^[▶▼]/, open ? '▼' : '▶')}
      </div>
      {open && children && (
        <div className="settings-group-body">{children}</div>
      )}
    </div>
  );
};
