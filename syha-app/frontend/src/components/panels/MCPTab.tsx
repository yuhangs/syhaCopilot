import React, { useEffect } from 'react';
import { useMCPStore, useUIStore } from '@/stores';
import { api } from '@/utils/api';

export const MCPTab: React.FC = () => {
  const { servers, fetchServers } = useMCPStore();
  const addToast = useUIStore((s) => s.addToast);

  useEffect(() => { fetchServers(); }, [fetchServers]);

  const handleDelete = async (id: string) => {
    try {
      await api.removeMCPServer(id);
      addToast({ type: 'success', message: 'MCP 服务器已删除' });
      fetchServers();
    } catch {
      addToast({ type: 'error', message: '删除失败' });
    }
  };

  // Null-safe calculations
  const safeServers = Array.isArray(servers) ? servers : [];
  const connected = safeServers.filter(s => s.status === 'connected').length;
  const disconnected = safeServers.filter(s => s.status !== 'connected').length;
  const totalTools = safeServers.reduce((sum, s) => sum + (Array.isArray(s.tools) ? s.tools.length : 0), 0);

  return (
    <div>
      <div className="panel-header-row">
        <h2 className="panel-title">MCP 管理</h2>
        <button className="panel-action-btn">+ 添加</button>
      </div>

      <div className="panel-section">
        <div className="panel-section-title">概览</div>
        <div className="mcp-stats">
          <StatBox label="已连接" value={connected} color="#10B981" />
          <StatBox label="断开" value={disconnected} color="#F59E0B" />
          <StatBox label="可用工具" value={totalTools} color="#3B82C4" />
        </div>
      </div>

      <div className="panel-divider" />

      <div className="panel-section">
        <div className="panel-section-title">MCP 服务器列表</div>
        {safeServers.length === 0 ? (
          <p style={{ fontSize: '13px', color: 'var(--color-text-secondary)', padding: '8px 0' }}>暂无 MCP 服务器</p>
        ) : (
          <div className="mcp-server-list">
            {safeServers.map((server) => (
              <div key={server.id} className={`mcp-server-card ${server.status === 'error' ? 'mcp-server-disconnected' : ''}`}>
                <div className="mcp-server-header">
                  <span className={`mcp-server-dot ${server.status === 'connected' ? 'mcp-dot-ok' : 'mcp-dot-err'}`} />
                  <span className="mcp-server-name">{server.name}</span>
                  <span className={`mcp-server-tag ${server.status === 'connected' ? 'tag-success' : 'tag-error'}`}>
                    {server.status === 'connected' ? '已连接' : '已断开'}
                  </span>
                </div>
                <div className="mcp-server-url">{server.url}</div>
                {Array.isArray(server.tools) && server.tools.length > 0 && (
                  <div className="mcp-server-tools">
                    {server.tools.map((tool, i) => (
                      <span key={i} className="mcp-tool-item">{tool}</span>
                    ))}
                  </div>
                )}
                {server.error_msg && <div className="mcp-server-error">{server.error_msg}</div>}
                <div className="mcp-server-actions">
                  <button className="mcp-action-btn">编辑</button>
                  <button className="mcp-action-btn">测试连接</button>
                  <button className="mcp-action-btn mcp-action-danger" onClick={() => handleDelete(server.id)}>删除</button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};

const StatBox: React.FC<{ label: string; value: number; color: string }> = ({ label, value, color }) => (
  <div className="mcp-stat">
    <span className="mcp-stat-value" style={{ color }}>{value}</span>
    <span className="mcp-stat-label">{label}</span>
  </div>
);
