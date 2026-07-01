import React, { useEffect, useCallback } from 'react';
import { Shield, AlertTriangle, X, Check } from 'lucide-react';
import type { ConfirmRequest } from '@/utils/api';
import './ConfirmDialog.css';

interface ConfirmDialogProps {
  /** The confirmation request from the backend */
  req: ConfirmRequest;
  /** Approve the operation */
  onApprove: () => void;
  /** Deny the operation */
  onDeny: () => void;
  /** Seconds remaining before auto-deny (0 = no countdown or already expired) */
  remainingSeconds: number;
}

/** Truncate a string for display, showing full length on hover */
function truncate(s: string, max: number): string {
  if (s.length <= max) return s;
  return s.slice(0, max) + '…';
}

/** Format tool name for human display */
function formatToolName(name: string): string {
  const map: Record<string, string> = {
    file_delete: '删除文件',
    file_write: '写入文件',
    shell_exec: '执行 Shell 命令',
    code_exec: '执行代码',
  };
  return map[name] || name;
}

/** Format tool input for display */
function formatToolInput(toolName: string, input: string): string {
  if (toolName === 'file_delete' || toolName === 'file_write') {
    // The first line is typically the file path
    const lines = input.split('\n');
    return lines[0] || input;
  }
  return truncate(input, 100);
}

export const ConfirmDialog: React.FC<ConfirmDialogProps> = ({
  req,
  onApprove,
  onDeny,
  remainingSeconds,
}) => {
  const handleKeyDown = useCallback((e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      onDeny();
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.metaKey) {
      e.preventDefault();
      onApprove();
    }
  }, [onApprove, onDeny]);

  useEffect(() => {
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [handleKeyDown]);

  const displayName = formatToolName(req.tool_name);
  const displayPath = formatToolInput(req.tool_name, req.tool_input);

  return (
    <div className="confirm-overlay" onClick={onDeny}>
      <div className="confirm-dialog" onClick={(e) => e.stopPropagation()}>
        <div className="confirm-header">
          <div className="confirm-header-left">
            <Shield size={18} className="confirm-shield-icon" />
            <span className="confirm-title">安全确认</span>
          </div>
          <button className="confirm-close-btn" onClick={onDeny} title="拒绝操作 (Esc)">
            <X size={16} />
          </button>
        </div>

        <div className="confirm-body">
          <div className="confirm-warning">
            <AlertTriangle size={20} />
            <span>AI 请求执行高风险操作，需要您的确认</span>
          </div>

          <div className="confirm-detail">
            <span className="confirm-label">操作</span>
            <span className="confirm-value confirm-tool-name">{displayName}</span>
          </div>
          <div className="confirm-detail">
            <span className="confirm-label">目标</span>
            <span className="confirm-value confirm-path" title={req.tool_input}>
              {displayPath}
            </span>
          </div>
          <div className="confirm-detail">
            <span className="confirm-label">原因</span>
            <span className="confirm-value confirm-reason">{req.reason}</span>
          </div>
        </div>

        <div className="confirm-footer">
          <div className="confirm-footer-info">
            {remainingSeconds > 0 && (
              <span className="confirm-timer">
                {remainingSeconds}s 后自动拒绝
              </span>
            )}
          </div>
          <div className="confirm-footer-actions">
            <button className="confirm-btn confirm-btn-deny" onClick={onDeny}>
              <X size={14} /> 拒绝
            </button>
            <button className="confirm-btn confirm-btn-approve" onClick={onApprove} autoFocus>
              <Check size={14} /> 允许
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
