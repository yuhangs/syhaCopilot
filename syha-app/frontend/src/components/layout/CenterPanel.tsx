import React, { useCallback, useEffect, useRef, useState } from 'react';
import { PanelRightOpen, PanelRightClose, Square, RotateCcw } from 'lucide-react';
import { useChatStore, useSessionStore, useUIStore } from '@/stores';
import { MessageList } from '../chat/MessageList';
import { ChatInput } from '../chat/ChatInput';
import { ConfirmDialog } from '../chat/ConfirmDialog';
import { LoginRequiredModal } from '../chat/LoginRequiredModal';
import { MessageListSkeleton } from '../common/Skeleton';
import { EmptyState } from '../common/EmptyState';
import './CenterPanel.css';

export const CenterPanel: React.FC = () => {
  const { selectedId } = useSessionStore();
  const {
    loading, error, messages, sending,
    fetchMessages, sendMessage, stopTask, clearHistory,
  } = useChatStore((s) => {
    const sd = s.sessionData[selectedId || ''];
    return {
      loading: sd?.loading || false,
      error: sd?.error || null,
      messages: sd?.messages || [],
      sending: sd?.sending || false,
      fetchMessages: s.fetchMessages,
      sendMessage: s.sendMessage,
      stopTask: s.stopTask,
      clearHistory: s.clearHistory,
    };
  });
  const { rightPanelOpen, toggleRightPanel } = useUIStore();
  const createSession = useSessionStore((s) => s.createSession);
  const selectSession = useSessionStore((s) => s.selectSession);
  const addToast = useUIStore((s) => s.addToast);
  const pendingConfirmReq = useChatStore((s) => s.pendingConfirmReq);
  const confirmToolCall = useChatStore((s) => s.confirmToolCall);
  const pendingLoginUrl = useChatStore((s) => s.pendingLoginUrl);
  const confirmBrowserLogin = useChatStore((s) => s.confirmBrowserLogin);
  const cancelBrowserLogin = useChatStore((s) => s.cancelBrowserLogin);

  // Countdown for auto-deny (60 seconds)
  const [confirmCountdown, setConfirmCountdown] = useState(60);
  const countdownRef = useRef<ReturnType<typeof setInterval> | null>(null);

  useEffect(() => {
    if (pendingConfirmReq) {
      setConfirmCountdown(60);
      countdownRef.current = setInterval(() => {
        setConfirmCountdown((prev) => {
          if (prev <= 1) {
            // Auto-deny on timeout
            confirmToolCall(false);
            return 0;
          }
          return prev - 1;
        });
      }, 1000);
    } else {
      if (countdownRef.current) {
        clearInterval(countdownRef.current);
        countdownRef.current = null;
      }
      setConfirmCountdown(60);
    }
    return () => {
      if (countdownRef.current) {
        clearInterval(countdownRef.current);
        countdownRef.current = null;
      }
    };
  }, [pendingConfirmReq, confirmToolCall]);

  useEffect(() => {
    if (selectedId) fetchMessages(selectedId);
  }, [selectedId, fetchMessages]);

  const handleSend = useCallback((content: string) => {
    if (selectedId && content.trim()) {
      sendMessage(selectedId, content.trim());
    }
  }, [selectedId, sendMessage]);

  // Quick-start: create session from welcome screen input
  const handleQuickStart = useCallback(async (content: string) => {
    if (!content.trim()) return;
    try {
      const title = content.trim().slice(0, 30) + (content.trim().length > 30 ? '...' : '');
      const session = await createSession(title);
      selectSession(session.id);
      setTimeout(() => sendMessage(session.id, content.trim()), 100);
    } catch (err) {
      addToast({
        type: 'error',
        message: `创建会话失败: ${err instanceof Error ? err.message : '未知错误'}`,
      });
    }
  }, [createSession, selectSession, sendMessage, addToast]);

  // Keyboard shortcuts
  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key === 'E') {
        e.preventDefault();
        toggleRightPanel();
      }
      if (e.key === 'Escape' && rightPanelOpen) {
        useUIStore.getState().setRightPanelOpen(false);
      }
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [rightPanelOpen, toggleRightPanel]);

  const handleClearHistory = useCallback(async () => {
    if (!selectedId) return;
    if (!window.confirm('确定要清除当前会话的所有历史记录吗？此操作不可撤销。')) return;
    try {
      await clearHistory(selectedId);
      addToast({ type: 'info', message: '会话历史已清除' });
    } catch {
      addToast({ type: 'error', message: '清除历史失败' });
    }
  }, [selectedId, clearHistory, addToast]);

  const refreshVersionRef = useRef(0);
  const handleMessageDeleted = useCallback(() => {
    refreshVersionRef.current += 1;
    // Refresh session stats after deletion
    useSessionStore.getState().fetchSessions().catch(() => {});
  }, []);

  const headerActions = (
    <div className="chat-header-actions">
      <button
        className="chat-header-btn"
        title="清除会话历史记录"
        onClick={handleClearHistory}
        disabled={messages.length === 0 || sending}
      >
        <RotateCcw size={16} />
      </button>
      <button
        className="chat-header-btn"
        title="切换右栏 (Ctrl+Shift+E)"
        onClick={toggleRightPanel}
        style={{ color: rightPanelOpen ? undefined : 'var(--color-primary)' }}
      >
        {rightPanelOpen ? <PanelRightClose size={18} /> : <PanelRightOpen size={18} />}
      </button>
    </div>
  );

  // Security confirmation dialog — renders at root level regardless of session state
  const confirmDialog = pendingConfirmReq ? (
    <ConfirmDialog
      req={pendingConfirmReq}
      onApprove={() => confirmToolCall(true)}
      onDeny={() => confirmToolCall(false)}
      remainingSeconds={confirmCountdown}
    />
  ) : null;

  // Browser login required modal
  const loginModal = pendingLoginUrl ? (
    <LoginRequiredModal
      loginUrl={pendingLoginUrl}
      onConfirm={confirmBrowserLogin}
      onCancel={cancelBrowserLogin}
    />
  ) : null;

  // No session selected — show welcome with functional input
  if (!selectedId) {
    return (
      <>
        {confirmDialog}
        {loginModal}
        <main className="center-panel">
          <div className="chat-container">
            <div className="chat-header">
              {headerActions}
            </div>
            <div className="chat-messages" style={{ justifyContent: 'center', alignItems: 'center' }}>
              <EmptyState
                icon="🧠"
                title="开始与 syha 对话"
                description="在下方输入框中输入你的问题，按 Ctrl+Enter 发送。新会话将自动创建。"
              />
            </div>
            <ChatInput onSend={handleQuickStart} disabled={false} />
          </div>
        </main>
      </>
    );
  }

  return (
    <>
      {confirmDialog}
      {loginModal}
      <main className="center-panel">
        <div className="chat-container">
          <div className="chat-header">
            {headerActions}
          </div>

          {loading && <MessageListSkeleton />}

        {!loading && error && (
          <div className="chat-messages" style={{ justifyContent: 'center', alignItems: 'center' }}>
            <EmptyState
              icon="⚠️"
              title="消息加载失败"
              description={error}
              action={{ label: '重试', onClick: () => fetchMessages(selectedId) }}
            />
          </div>
        )}

        {!loading && !error && (
          <>
            <MessageList
              messages={messages}
              sending={sending}
              sessionId={selectedId}
              onMessageDeleted={handleMessageDeleted}
            />
            {sending && selectedId && (
              <div className="chat-cancel-bar">
                <button className="chat-cancel-btn" onClick={() => stopTask(selectedId)}>
                  <Square size={14} /> 停止执行
                </button>
              </div>
            )}
            <ChatInput onSend={handleSend} disabled={!selectedId || sending} />
          </>
        )}

        {/* Keep input visible even in loading/error states, pushed to bottom */}
        {(loading || error) && (
          <ChatInput onSend={handleSend} disabled={true} />
        )}
      </div>
    </main>
    </>
  );
};
