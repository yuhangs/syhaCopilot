import React, { useEffect, useState, useCallback } from 'react';
import { api } from '@/utils/api';
import './Panels.css';

interface AuditRecord {
  id: string;
  command: string;
  risk_level: string;
  risk_score: number;
  action: string;
  matches: string[];
  timestamp: string;
}

interface SecurityRule {
  name: string;
  level: string;
  score: number;
  describe: string;
}

export const SecurityTab: React.FC = () => {
  const [records, setRecords] = useState<AuditRecord[]>([]);
  const [rules, setRules] = useState<SecurityRule[]>([]);
  const [filter, setFilter] = useState('全部');
  const [loading, setLoading] = useState(true);

  const stats = {
    blocked: records.filter(r => r.action === 'blocked').length,
    allowed: records.filter(r => r.action === 'allowed').length,
    total: records.length,
  };

  const loadData = useCallback(async () => {
    try {
      const [recs, ruleData] = await Promise.all([
        api.getSecurityRecords(filter),
        api.getSecurityRules(),
      ]);
      setRecords(Array.isArray(recs) ? (recs as unknown as AuditRecord[]) : []);
      setRules(ruleData?.rules || []);
    } catch { /* ignore */ }
    setLoading(false);
  }, [filter]);

  useEffect(() => { loadData(); }, [loadData]);

  const riskTagClass = (level: string) => {
    switch (level) {
      case 'critical': return 'risk-critical';
      case 'high': return 'risk-high';
      case 'medium': return 'risk-medium';
      default: return 'risk-low';
    }
  };

  const actionLabel = (action: string) => {
    switch (action) {
      case 'blocked': return '已拦截';
      case 'allowed': return '已放行';
      case 'confirmed': return '已确认';
      default: return action;
    }
  };

  const actionColor = (action: string) => {
    switch (action) {
      case 'blocked': return '#EF4444';
      case 'allowed': return '#10B981';
      case 'confirmed': return '#F59E0B';
      default: return '#94A3B8';
    }
  };

  if (loading) {
    return <div><h2 className="panel-title">安全审计</h2><p style={{ padding: '16px', fontSize: '13px', color: 'var(--color-text-secondary)' }}>加载中...</p></div>;
  }

  return (
    <div>
      <h2 className="panel-title">安全审计</h2>

      {/* ===== Filter ===== */}
      <div style={{ display: 'flex', gap: '8px', padding: '8px 0' }}>
        {['全部', 'blocked', 'allowed'].map(f => (
          <button
            key={f}
            onClick={() => setFilter(f === '全部' ? '' : f)}
            style={{
              padding: '3px 10px', fontSize: '11px', borderRadius: '4px', border: '1px solid #E2E8F0',
              background: (filter === f || (filter === '' && f === '全部')) ? '#2563A8' : '#FFF',
              color: (filter === f || (filter === '' && f === '全部')) ? '#FFF' : '#475569',
              cursor: 'pointer',
            }}
          >
            {f === '全部' ? '全部' : f === 'blocked' ? '已拦截' : '已放行'}
          </button>
        ))}
      </div>

      {/* ===== Statistics ===== */}
      <div className="panel-section">
        <div className="panel-section-title">📊 运行统计</div>
        <div style={{ display: 'flex', gap: '12px', padding: '8px 0' }}>
          <StatBox label="🛑 已拦截" value={stats.blocked} color="#EF4444" />
          <StatBox label="✅ 已放行" value={stats.allowed} color="#10B981" />
          <StatBox label="📋 总计" value={stats.total} color="#3B82C4" />
        </div>
      </div>

      <div className="panel-divider" />

      {/* ===== Audit Records (real-time) ===== */}
      <div className="panel-section">
        <div className="panel-section-title">📝 审计记录</div>
        {records.length === 0 ? (
          <p style={{ fontSize: '13px', color: 'var(--color-text-secondary)', padding: '8px 0' }}>
            暂无审计记录 — 当syha执行CLI命令时会自动记录
          </p>
        ) : (
          <div style={{ maxHeight: '240px', overflowY: 'auto' }}>
            {records.map(r => (
              <div key={r.id} style={{
                display: 'flex', alignItems: 'flex-start', gap: '8px', padding: '6px 0',
                borderBottom: '1px solid #F1F5F9', fontSize: '12px',
              }}>
                <span style={{ color: actionColor(r.action), fontSize: '14px', flexShrink: 0 }}>
                  {r.action === 'blocked' ? '🛑' : '✅'}
                </span>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <div style={{
                    fontFamily: 'monospace', fontSize: '11px', color: '#0F172A',
                    wordBreak: 'break-all', marginBottom: '2px',
                  }}>
                    {r.command}
                  </div>
                  <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                    <span className={`risk-tag ${riskTagClass(r.risk_level)}`} style={{ fontSize: '10px', padding: '1px 5px' }}>
                      {r.risk_level.toUpperCase()}
                    </span>
                    <span style={{ color: actionColor(r.action) }}>{actionLabel(r.action)}</span>
                    {r.matches?.length > 0 && (
                      <span style={{ color: '#94A3B8', fontSize: '10px' }}>
                        匹配: {r.matches.join(', ')}
                      </span>
                    )}
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="panel-divider" />

      {/* ===== Active Rule List ===== */}
      <div className="panel-section">
        <div className="panel-section-title">🛡 拦截规则清单 ({rules.length}条)</div>
        <div style={{ maxHeight: '200px', overflowY: 'auto' }}>
          {rules.map(rule => (
            <div key={rule.name} style={{
              display: 'flex', alignItems: 'center', gap: '8px', padding: '4px 0',
              fontSize: '12px',
            }}>
              <span className={`risk-tag ${riskTagClass(rule.level)}`} style={{ fontSize: '10px', padding: '1px 5px', flexShrink: 0 }}>
                {rule.level.toUpperCase()}
              </span>
              <span style={{ color: '#0F172A' }}>{rule.describe}</span>
              <span style={{ marginLeft: 'auto', color: '#94A3B8', fontSize: '10px', flexShrink: 0 }}>
                {rule.score.toFixed(1)}
              </span>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
};

const StatBox: React.FC<{ label: string; value: number; color: string }> = ({ label, value, color }) => (
  <div style={{
    flex: 1, textAlign: 'center', padding: '8px', borderRadius: '8px',
    background: '#F8FAFC', border: '1px solid #E2E8F0',
  }}>
    <div style={{ fontSize: '11px', color: '#64748B', marginBottom: '4px' }}>{label}</div>
    <div style={{ fontSize: '20px', fontWeight: 600, color }}>{value}</div>
  </div>
);
