import React, { useState, useCallback, useEffect } from 'react';
import { api } from '@/utils/api';
import { useUIStore } from '@/stores';
import './BrowserToolbar.css';

interface BrowserStatus {
  running: boolean;
  page_title: string;
  page_url: string;
  login_url: string;
  enabled: boolean;
  visible: boolean;
}

/**
 * BrowserToolbar — displays browser status and provides controls
 * for the visible browser window that SYHA uses to browse the web
 * alongside the user.
 *
 * Key behaviors:
 * - Shows if the browser feature is enabled
 * - Shows browser running/stopped status
 * - "打开浏览器" button launches a visible Chromium window
 * - Shows current page title and URL when active
 * - Allows navigating to a URL
 * - Polls browser status periodically while running
 */
export const BrowserToolbar: React.FC = () => {
  const [status, setStatus] = useState<BrowserStatus>({
    running: false,
    page_title: '',
    page_url: '',
    login_url: '',
    enabled: false,
    visible: false,
  });
  const [loading, setLoading] = useState(false);
  const [loadingMessage, setLoadingMessage] = useState('');
  const [urlInput, setUrlInput] = useState('');
  const [error, setError] = useState<string | null>(null);
  const addToast = useUIStore((s) => s.addToast);

  const fetchStatus = useCallback(async () => {
    try {
      const s = await api.getBrowserStatus();
      // 🔍 首次 poll 结果打点（仅首次输出）
      if (!(window as any).__syhaBrowserFirstPollDone) {
        (window as any).__syhaBrowserFirstPollDone = true;
        console.log('[perf-browser] FRONTEND first poll result:', {
          timestamp: Date.now(),
          running: s.running,
          enabled: s.enabled,
          visible: s.visible,
        });
      }
      setStatus(s);
      setError(null);
    } catch {
      // silently ignore — browser feature may not be enabled
    }
  }, []);

  // 🔍 组件挂载打点
  useEffect(() => {
    console.log('[perf-browser] FRONTEND BrowserToolbar mounted:', Date.now());
  }, []);

  // Subscribe to browser:status events for real-time launch progress
  useEffect(() => {
    const w = window as any;
    const runtime = w.runtime;
    if (!runtime || !runtime.EventsOn) return;

    const handler = (data: any) => {
      try {
        const parsed = typeof data === 'string' ? JSON.parse(data) : data;
        const phase = parsed.phase || '';
        const message = parsed.message || '';
        // 🔍 前端首次收到 browser:status 事件打点
        if (!(window as any).__syhaBrowserFirstEventDone) {
          (window as any).__syhaBrowserFirstEventDone = true;
          console.log('[perf-browser] FRONTEND first browser:status event received:', {
            timestamp: Date.now(),
            phase,
            message,
          });
        }
        if (phase === 'browser_ready') {
          // Browser is fully ready — clear loading state and refresh status
          setLoading(false);
          setLoadingMessage('');
          fetchStatus();
        } else if (phase === 'browser_error') {
          setError(message);
          setLoading(false);
          setLoadingMessage('');
        } else if (phase === 'browser_starting') {
          setLoadingMessage(message);
        }
      } catch {
        // ignore parse errors
      }
    };

    runtime.EventsOn('browser:status', handler);
    return () => {
      // Wails v2 EventsOff
      if (runtime.EventsOff) {
        runtime.EventsOff('browser:status');
      }
    };
  }, [fetchStatus]);

  // Poll browser status every 2 seconds while running
  useEffect(() => {
    fetchStatus();
    const interval = setInterval(() => {
      fetchStatus();
    }, 2000);
    return () => clearInterval(interval);
  }, [fetchStatus]);

  const handleLaunch = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const result = await api.launchVisibleBrowser();
      setStatus((prev) => ({ ...prev, running: true, visible: true }));
      addToast({ type: 'success', message: result.message || '浏览器已打开' });
      // Refresh status after a moment to get page info
      setTimeout(fetchStatus, 500);
    } catch (err) {
      const msg = err instanceof Error ? err.message : '启动失败';
      setError(msg);
      addToast({ type: 'error', message: msg });
    } finally {
      setLoading(false);
    }
  }, [addToast, fetchStatus]);

  const handleShutdown = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      await api.shutdownBrowser();
      setStatus({ running: false, page_title: '', page_url: '', login_url: '', enabled: true, visible: false });
      addToast({ type: 'info', message: '浏览器已关闭' });
    } catch (err) {
      const msg = err instanceof Error ? err.message : '关闭失败';
      setError(msg);
      addToast({ type: 'error', message: msg });
    } finally {
      setLoading(false);
    }
  }, [addToast]);

  const handleNavigate = useCallback(async () => {
    if (!urlInput.trim()) return;
    let url = urlInput.trim();
    // Auto-prepend https:// if no protocol
    if (!/^https?:\/\//i.test(url)) {
      url = 'https://' + url;
    }
    setLoading(true);
    setError(null);
    try {
      const result = await api.openBrowserPage(url);
      addToast({ type: 'info', message: result.message || `已导航至 ${url}` });
      setUrlInput('');
      setTimeout(fetchStatus, 500);
    } catch (err) {
      const msg = err instanceof Error ? err.message : '导航失败';
      setError(msg);
      addToast({ type: 'error', message: msg });
    } finally {
      setLoading(false);
    }
  }, [urlInput, addToast, fetchStatus]);

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === 'Enter') {
        handleNavigate();
      }
    },
    [handleNavigate],
  );

  // Always render the toolbar — when browser is disabled, show an actionable message
  // so users can discover and enable the feature.

  // Browser feature disabled in settings — show prompt to enable
  if (!status.enabled) {
    return (
      <div className="browser-toolbar browser-toolbar-disabled">
        <div className="browser-toolbar-left">
          <span className="browser-icon">🌐</span>
          <span className="browser-label">浏览器</span>
          <span className="browser-status-badge off">未启用</span>
          <span className="browser-disabled-hint">浏览器功能未开启，请在「设置」面板中启用浏览器自动化</span>
        </div>
        <div className="browser-toolbar-right">
          <button
            className="browser-btn browser-btn-launch"
            onClick={() => {
              // Switch to Settings tab where user can enable browser
              useUIStore.getState().setRightPanelTab('settings');
              useUIStore.getState().setRightPanelOpen(true);
            }}
          >
            ⚙️ 前往设置启用
          </button>
        </div>
      </div>
    );
  }

  // Browser not running — show launch button
  if (!status.running) {
    return (
      <div className="browser-toolbar browser-toolbar-stopped">
        <div className="browser-toolbar-left">
          <span className="browser-icon">🌐</span>
          <span className="browser-label">浏览器</span>
          <span className="browser-status-badge off">未启动</span>
        </div>
        <div className="browser-toolbar-right">
          {error && <span className="browser-error">{error}</span>}
          {loading && loadingMessage && (
            <span className="browser-loading-msg">{loadingMessage}</span>
          )}
          <button
            className="browser-btn browser-btn-launch"
            onClick={handleLaunch}
            disabled={loading}
          >
            {loading ? (loadingMessage || '浏览器正在启动...') : '🔓 打开浏览器'}
          </button>
        </div>
      </div>
    );
  }

  // Browser is running — show page info and controls
  const displayTitle = status.page_title || '新标签页';
  const displayUrl = status.page_url ? (status.page_url.length > 60 ? status.page_url.substring(0, 57) + '...' : status.page_url) : '';

  return (
    <div className={`browser-toolbar browser-toolbar-running${status.login_url ? ' browser-toolbar-login' : ''}`}>
      <div className="browser-toolbar-left">
        <span className="browser-icon" title="浏览器窗口已打开，可以切换到浏览器窗口直接操作">🟢</span>
        <span className="browser-label">
          {status.login_url ? '🔐 等待登录' : displayTitle}
        </span>
        {displayUrl && !status.login_url && (
          <span className="browser-url" title={status.page_url}>{displayUrl}</span>
        )}
        {status.login_url && (
          <span className="browser-login-hint">请在浏览器窗口中完成登录，然后点击「登录完成」</span>
        )}
      </div>
      <div className="browser-toolbar-right">
        {status.login_url && (
          <button
            className="browser-btn browser-btn-login-done"
            onClick={async () => {
              try {
                await api.confirmBrowserLogin();
                fetchStatus();
              } catch {
                // ignore
              }
            }}
          >
            ✅ 登录完成
          </button>
        )}
        <div className="browser-nav">
          <input
            type="text"
            className="browser-url-input"
            placeholder="输入网址后按回车..."
            value={urlInput}
            onChange={(e) => setUrlInput(e.target.value)}
            onKeyDown={handleKeyDown}
            disabled={loading}
          />
          <button
            className="browser-btn browser-btn-go"
            onClick={handleNavigate}
            disabled={loading || !urlInput.trim()}
          >
            {loading ? '...' : '→'}
          </button>
        </div>
        <button
          className="browser-btn browser-btn-stop"
          onClick={handleShutdown}
          disabled={loading}
          title="关闭浏览器窗口"
        >
          ✕
        </button>
      </div>
    </div>
  );
};
