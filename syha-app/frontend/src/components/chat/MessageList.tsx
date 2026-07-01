import React, { useEffect, useRef, useState, useCallback } from 'react';
import { ArrowDown, Trash2 } from 'lucide-react';
import type { Message } from '@/types';
import { useChatStore, useUIStore } from '@/stores';
import { UserMessage } from './UserMessage';
import { SyhaMessage } from './SyhaMessage';
import { SystemMessage } from './SystemMessage';

interface MessageListProps {
  messages: Message[];
  sending: boolean;
  /** Session ID needed to read per-session streamContent */
  sessionId: string;
  /** Callback after a message is deleted, to refresh the session token count */
  onMessageDeleted?: () => void;
}

/** Distance in px from the bottom at which we consider the user "following". */
const FOLLOW_THRESHOLD = 60;

export const MessageList: React.FC<MessageListProps> = ({ messages, sending, sessionId, onMessageDeleted }) => {
  const bottomRef = useRef<HTMLDivElement>(null);
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const containerRef = useRef<HTMLDivElement>(null);
  const streamContent = useChatStore((s) => s.sessionData[sessionId]?.streamContent || '');
  const deleteMessage = useChatStore((s) => s.deleteMessage);
  const addToast = useUIStore((s) => s.addToast);

  // ─── Smart auto-scroll ───
  const userScrolledUpRef = useRef(false);
  const [showScrollBtn, setShowScrollBtn] = useState(false);
  const prevSendingRef = useRef(sending);

  // When a new send starts, reset scroll state and jump to bottom
  useEffect(() => {
    if (sending && !prevSendingRef.current) {
      userScrolledUpRef.current = false;
      setShowScrollBtn(false);
      messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' });
    }
    prevSendingRef.current = sending;
  }, [sending]);

  // Scroll handler: detect when the user manually scrolls away from bottom
  const handleScroll = useCallback(() => {
    const el = containerRef.current;
    if (!el) return;
    const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (distFromBottom <= FOLLOW_THRESHOLD) {
      // User is following the bottom
      userScrolledUpRef.current = false;
      setShowScrollBtn(false);
    } else {
      // User scrolled up — stop auto-scroll
      userScrolledUpRef.current = true;
      if (sending) setShowScrollBtn(true);
    }
  }, [sending]);

  // Auto-scroll on new messages (only if user is following)
  useEffect(() => {
    if (!userScrolledUpRef.current) {
      messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' });
    }
  }, [messages.length]);

  // Continuous auto-scroll during streaming (only if user is following)
  useEffect(() => {
    if (sending && !userScrolledUpRef.current) {
      messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' });
    }
  }, [sending, streamContent]);

  // Scroll to bottom and resume tracking
  const scrollToBottom = useCallback(() => {
    userScrolledUpRef.current = false;
    setShowScrollBtn(false);
    messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, []);

  const handleDeleteMessage = useCallback(async (msg: Message) => {
    if (msg.id.startsWith('temp-') || msg.id.startsWith('placeholder-')) return;
    try {
      await deleteMessage(sessionId, msg.id);
      onMessageDeleted?.();
      addToast({ type: 'info', message: '消息已删除' });
    } catch {
      addToast({ type: 'error', message: '删除消息失败' });
    }
  }, [sessionId, deleteMessage, onMessageDeleted, addToast]);

  return (
    <div className="chat-messages" ref={containerRef} onScroll={handleScroll}>
      <SystemMessage text="── 会话已创建 ──" />

      {messages.map((msg) => {
        const isPlaceholder = msg.id.startsWith('temp-') || msg.id.startsWith('placeholder-');
        const content = (
          <div key={msg.id} className="message-wrapper">
            {msg.role === 'user' && <UserMessage message={msg} />}
            {msg.role === 'syha' && <SyhaMessage message={msg} />}
            {msg.role === 'system' && <SystemMessage text={msg.content} />}
            {!isPlaceholder && (
              <button
                className="message-delete-btn"
                title="删除此消息"
                onClick={() => handleDeleteMessage(msg)}
              >
                <Trash2 size={13} />
              </button>
            )}
          </div>
        );
        return content;
      })}

      {/* Scroll anchor */}
      <div ref={bottomRef} />
      <div ref={messagesEndRef} />

      {/* Scroll-to-bottom floating button */}
      {showScrollBtn && (
        <button className="chat-scroll-bottom-btn" onClick={scrollToBottom} title="滚动到最新">
          <ArrowDown size={16} />
        </button>
      )}
    </div>
  );
};
