import React, { useEffect, useState, useCallback, useRef } from 'react';
import { TopBanner } from './components/layout/TopBanner';
import { CenterPanel } from './components/layout/CenterPanel';
import { RightPanel } from './components/layout/RightPanel';
import { ToastContainer } from './components/common/ToastContainer';
import { LoadingScreen } from './components/common/LoadingScreen';
import { ErrorBoundary } from './components/common/ErrorBoundary';
import { BrowserToolbar } from './components/browser/BrowserToolbar';
import { useUIStore, useSessionStore } from './stores';
import { isWails, diagnoseRuntime } from './utils/api';
import type { RuntimeDiagnostic } from './utils/api';
import { logError, logUnhandledRejection } from './utils/errorLog';
import { initClipboard } from './utils/clipboard';
import './App.css';

/**
 * App root component — production startup flow:
 * 1. Show LoadingScreen while detecting Wails runtime
 * 2. Verify Wails runtime is available via window.go bridge
 * 3. Show single unified diagnostic banner if runtime is broken
 * 4. Enter main UI when runtime is ready
 */
const App: React.FC = () => {
  const loading = useUIStore((s) => s.loading);
  const setLoading = useUIStore((s) => s.setLoading);
  const setConnectionStatus = useUIStore((s) => s.setConnectionStatus);
  const addToast = useUIStore((s) => s.addToast);

  const [startupPhase, setStartupPhase] = useState<'detecting' | 'connecting' | 'ready'>('detecting');
  const [runtimeDiag, setRuntimeDiag] = useState<RuntimeDiagnostic | null>(null);
  const [runtimeError, setRuntimeError] = useState(false);

  useEffect(() => {
    let cancelled = false;

    // Initialize clipboard support (right-click copy/paste)
    initClipboard();

    // Register global error handlers for backend logging
    const onError = (event: ErrorEvent) => {
      logError('window.onerror', event.error || event.message);
    };
    const onRejection = (event: PromiseRejectionEvent) => {
      logUnhandledRejection(event);
    };
    window.addEventListener('error', onError);
    window.addEventListener('unhandledrejection', onRejection);

    const initialize = async () => {
      setLoading(true);
      setStartupPhase('detecting');

      // Step 1: diagnose runtime
      const diag = diagnoseRuntime();
      if (!cancelled) {
        setRuntimeDiag(diag);
        if (!diag.available) {
          setRuntimeError(true);
          console.error('[App] Wails runtime diagnostic:', diag);
        }
      }

      const wailsAvailable = isWails();
      const status = wailsAvailable ? 'wails' as const : 'offline' as const;

      if (!cancelled) {
        setConnectionStatus(status);
        setStartupPhase('connecting');
      }

      if (!cancelled) {
        if (wailsAvailable) {
          addToast({ type: 'success', message: '已连接到 syha 运行时' });
          // Preload sessions so CenterPanel can restore last conversation
          useSessionStore.getState().fetchSessions().catch((err) => {
            console.error('[App] Failed to load sessions:', err);
          });
        }
        // If runtime is broken, show one single toast — the banner has full details
        else {
          addToast({
            type: 'error',
            message: `运行时异常: ${diag.hint}`,
          });
        }
        setStartupPhase('ready');
      }

      // Brief delay for smooth loading transition
      if (!cancelled) {
        await new Promise((resolve) => setTimeout(resolve, 300));
        if (!cancelled) setLoading(false);
      }
    };

    initialize().catch((err) => {
      console.error('[App] Startup failed:', err);
      if (!cancelled) {
        setRuntimeError(true);
        addToast({
          type: 'error',
          message: `启动失败: ${err instanceof Error ? err.message : '未知错误'}`,
        });
        setLoading(false);
      }
    });

    return () => {
      cancelled = true;
      window.removeEventListener('error', onError);
      window.removeEventListener('unhandledrejection', onRejection);
    };
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  if (loading) {
    return <LoadingScreen phase={startupPhase} />;
  }

  return (
    <AppLayout
      runtimeError={runtimeError}
      runtimeDiag={runtimeDiag}
      setRuntimeError={setRuntimeError}
      setRuntimeDiag={setRuntimeDiag}
    />
  );
};

// ==================== App Layout with Resizable Split ====================

const SIDEBAR_DEFAULT_WIDTH = 340;
const SIDEBAR_MIN_WIDTH = 260;
const SIDEBAR_MAX_WIDTH = 600;

interface AppLayoutProps {
  runtimeError: boolean;
  runtimeDiag: RuntimeDiagnostic | null;
  setRuntimeError: (v: boolean) => void;
  setRuntimeDiag: (v: RuntimeDiagnostic | null) => void;
}

const AppLayout: React.FC<AppLayoutProps> = ({ runtimeError, runtimeDiag, setRuntimeError, setRuntimeDiag }) => {
  const rightPanelOpen = useUIStore((s) => s.rightPanelOpen);
  const [sidebarWidth, setSidebarWidth] = useState(SIDEBAR_DEFAULT_WIDTH);
  const dragging = useRef(false);
  const rafRef = useRef(0);

  const handleRightMouseDown = useCallback((e: React.MouseEvent) => {
    e.preventDefault();
    dragging.current = true;
    document.body.style.cursor = 'col-resize';
    document.body.style.userSelect = 'none';

    const onMove = (ev: MouseEvent) => {
      if (!dragging.current) return;
      cancelAnimationFrame(rafRef.current);
      rafRef.current = requestAnimationFrame(() => {
        const container = (ev.target as HTMLElement).closest('.main-content');
        const rect = container?.getBoundingClientRect();
        if (!rect) return;
        const newWidth = rect.right - ev.clientX;
        setSidebarWidth(Math.max(SIDEBAR_MIN_WIDTH, Math.min(SIDEBAR_MAX_WIDTH, newWidth)));
      });
    };

    const onUp = () => {
      dragging.current = false;
      document.body.style.cursor = '';
      document.body.style.userSelect = '';
      document.removeEventListener('mousemove', onMove);
      document.removeEventListener('mouseup', onUp);
    };

    document.addEventListener('mousemove', onMove);
    document.addEventListener('mouseup', onUp);
  }, []);

  return (
    <ErrorBoundary>
      <div className="app-container">

        {runtimeError && runtimeDiag && (
          <RuntimeErrorBanner
            diag={runtimeDiag}
            onRetry={() => {
              setRuntimeError(false);
              setRuntimeDiag(null);
              window.location.reload();
            }}
            onDismiss={() => setRuntimeError(false)}
          />
        )}

        {!runtimeError && <TopBanner />}

        {!runtimeError && (
          <ErrorBoundary fallback={null}>
            <BrowserToolbar />
          </ErrorBoundary>
        )}

        <div className="main-content">
          <ErrorBoundary fallback={<PanelFallback icon="💬" title="聊天区域加载异常" />}>
            <CenterPanel />
          </ErrorBoundary>

          {rightPanelOpen && (
            <div className="resize-handle" onMouseDown={handleRightMouseDown} />
          )}

          <ErrorBoundary fallback={<PanelFallback icon="⚙️" title="面板加载失败" />}>
            <div style={{ width: rightPanelOpen ? sidebarWidth : 0, flexShrink: 0, overflow: 'hidden', transition: rightPanelOpen ? 'none' : 'width 0.3s ease' }}>
              <RightPanel />
            </div>
          </ErrorBoundary>
        </div>

        <ToastContainer />
      </div>
    </ErrorBoundary>
  );
};

// ==================== Runtime Error Banner ====================

interface RuntimeErrorBannerProps {
  diag: RuntimeDiagnostic;
  onRetry: () => void;
  onDismiss: () => void;
}

const RuntimeErrorBanner: React.FC<RuntimeErrorBannerProps> = ({ diag, onRetry, onDismiss }) => {
  return (
    <div style={{
      background: 'linear-gradient(135deg, #FEF2F2 0%, #FEE2E2 100%)',
      borderBottom: '2px solid #FCA5A5',
      padding: '14px 24px',
      display: 'flex',
      flexDirection: 'column',
      gap: '6px',
    }}>
      {/* Header row */}
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
          <span style={{ fontSize: '18px' }}>⚠️</span>
          <strong style={{ fontSize: '14px', color: '#991B1B' }}>
            运行环境异常 — 核心功能不可用
          </strong>
        </div>
        <div style={{ display: 'flex', gap: '8px' }}>
          <button onClick={onRetry} style={{
            padding: '5px 14px', background: '#DC2626', color: '#FFF',
            border: 'none', borderRadius: '6px', fontSize: '13px',
            fontWeight: 500, cursor: 'pointer',
          }}>
            重新加载应用
          </button>
          <button onClick={onDismiss} style={{
            padding: '5px 12px', background: 'transparent', color: '#991B1B',
            border: '1px solid #FCA5A5', borderRadius: '6px',
            fontSize: '13px', cursor: 'pointer',
          }}>
            忽略
          </button>
        </div>
      </div>

      {/* Error detail */}
      <div style={{ fontSize: '13px', color: '#7F1D1D', lineHeight: 1.6 }}>
        <strong>{diag.hint}</strong>
      </div>

      {/* Missing chain visualization */}
      <div style={{
        fontSize: '12px', fontFamily: 'monospace',
        display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: '4px',
      }}>
        <span style={{ color: '#991B1B' }}>缺失组件链：</span>
        {['window', 'go', 'api', 'Handler'].map((part, i) => {
          const fullPath = ['window', 'go', 'api', 'Handler'].slice(0, i + 1).join('.');
          const isMissing = diag.missingParts.some(m => m === fullPath);
          return (
            <React.Fragment key={part}>
              {i > 0 && <span style={{ color: '#9CA3AF' }}>→</span>}
              <code style={{
                background: isMissing ? '#FCA5A5' : '#D1FAE5',
                padding: '1px 6px', borderRadius: '4px',
                color: isMissing ? '#991B1B' : '#065F46',
                fontWeight: isMissing ? 600 : 400,
              }}>
                {part}
              </code>
            </React.Fragment>
          );
        })}
      </div>

      {/* Fix instructions */}
      <div style={{
        fontSize: '12px', color: '#991B1B',
        background: '#FEF2F2', padding: '8px 12px',
        borderRadius: '6px', border: '1px dashed #FCA5A5',
        lineHeight: 1.8,
      }}>
        <strong>修复建议：</strong>
        {diag.missingParts.includes('window.go') ? (
          <div style={{ marginTop: '4px' }}>
            请双击 <code style={{ background: '#FEE2E2', padding: '1px 4px', borderRadius: '3px' }}>build\bin\syha.exe</code> 以桌面应用方式启动，而非在浏览器中访问。
          </div>
        ) : (
          <div style={{ marginTop: '4px' }}>
            <div>1. 执行 <code style={{ background: '#FEE2E2', padding: '1px 4px', borderRadius: '3px' }}>wails version</code> 和检查 <code style={{ background: '#FEE2E2', padding: '1px 4px', borderRadius: '3px' }}>go.mod</code>，确保 CLI 与库版本一致</div>
            <div>2. 执行 <code style={{ background: '#FEE2E2', padding: '1px 4px', borderRadius: '3px' }}>wails generate module</code> 重新生成绑定文件</div>
            <div>3. 执行 <code style={{ background: '#FEE2E2', padding: '1px 4px', borderRadius: '3px' }}>wails build -clean</code> 清理后重新构建</div>
            <div>4. 查看 <code style={{ background: '#FEE2E2', padding: '1px 4px', borderRadius: '3px' }}>syha-server.log</code> 排查后端异常</div>
          </div>
        )}
      </div>
    </div>
  );
};

// ==================== Panel Fallback ====================

const PanelFallback: React.FC<{ icon: string; title: string }> = ({ icon, title }) => (
  <aside style={{
    display: 'flex', flexDirection: 'column',
    alignItems: 'center', justifyContent: 'center',
    padding: '24px', textAlign: 'center',
  }}>
    <div style={{ fontSize: '32px', marginBottom: '12px', opacity: 0.6 }}>{icon}</div>
    <p style={{ fontSize: '13px', color: 'var(--color-text-secondary)', marginBottom: '8px' }}>{title}</p>
    <button
      onClick={() => window.location.reload()}
      style={{
        padding: '6px 16px', background: 'var(--color-primary)', color: '#FFF',
        border: 'none', borderRadius: '6px', fontSize: '13px', cursor: 'pointer',
      }}
    >
      刷新页面
    </button>
  </aside>
);

export default App;
