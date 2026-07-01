import React, { useEffect, useCallback } from 'react';
import { Globe, X, Check } from 'lucide-react';
import './LoginRequiredModal.css';

interface LoginRequiredModalProps {
  /** Login URL (optional, for display) */
  loginUrl?: string;
  /** Called when user confirms login is complete */
  onConfirm: () => void;
  /** Called when user cancels */
  onCancel: () => void;
}

export const LoginRequiredModal: React.FC<LoginRequiredModalProps> = ({
  loginUrl,
  onConfirm,
  onCancel,
}) => {
  const handleKeyDown = useCallback((e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      onCancel();
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.metaKey) {
      e.preventDefault();
      onConfirm();
    }
  }, [onConfirm, onCancel]);

  useEffect(() => {
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [handleKeyDown]);

  return (
    <div className="login-modal-overlay" onClick={onCancel}>
      <div className="login-modal-dialog" onClick={(e) => e.stopPropagation()}>
        <div className="login-modal-header">
          <div className="login-modal-header-left">
            <Globe size={18} className="login-modal-icon" />
            <span className="login-modal-title">需要登录</span>
          </div>
          <button className="login-modal-close-btn" onClick={onCancel} title="取消 (Esc)">
            <X size={16} />
          </button>
        </div>

        <div className="login-modal-body">
          <div className="login-modal-notice">
            <Globe size={20} />
            <div className="login-modal-notice-text">
              <p className="login-modal-notice-title">网站需要登录才能继续操作</p>
              <p className="login-modal-notice-desc">
                syha 检测到当前网站需要登录。请在打开的浏览器窗口中手动完成登录，
                登录完成后回到此窗口点击「已完成登录」。
              </p>
            </div>
          </div>

          {loginUrl && (
            <div className="login-modal-url">
              <span className="login-modal-label">登录页面</span>
              <span className="login-modal-value" title={loginUrl}>
                {loginUrl}
              </span>
            </div>
          )}

          <div className="login-modal-tips">
            <p className="login-modal-tips-title">温馨提示</p>
            <ul>
              <li>浏览器窗口已打开并定位到登录页面</li>
              <li>请您自行输入账号密码（syha 不会也不应获取您的密码）</li>
              <li>登录成功后，回到此窗口点击确认，syha 将继续执行任务</li>
            </ul>
          </div>
        </div>

        <div className="login-modal-footer">
          <div className="login-modal-footer-info">
            <span className="login-modal-hint">完成后请确认，syha 正在等待……</span>
          </div>
          <div className="login-modal-footer-actions">
            <button className="login-modal-btn login-modal-btn-cancel" onClick={onCancel}>
              <X size={14} /> 取消
            </button>
            <button className="login-modal-btn login-modal-btn-confirm" onClick={onConfirm} autoFocus>
              <Check size={14} /> 已完成登录
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
