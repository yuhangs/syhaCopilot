import React from 'react';
import { Copy } from 'lucide-react';
import type { Message } from '@/types';
import { useUIStore } from '@/stores';

interface UserMessageProps {
  message: Message;
}

export const UserMessage: React.FC<UserMessageProps> = ({ message }) => {
  const addToast = useUIStore((s) => s.addToast);

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(message.content);
      addToast({ type: 'success', message: '已复制' });
    } catch {
      addToast({ type: 'error', message: '复制失败' });
    }
  };

  return (
    <div className="message-user-wrapper">
      <div
        className="message-user"
        style={{ userSelect: 'text', WebkitUserSelect: 'text' }}
      >
        {message.content}
      </div>
      <div className="message-actions message-actions-right">
        <button className="message-action-btn" title="复制" onClick={handleCopy}>
          <Copy size={15} />
        </button>
      </div>
    </div>
  );
};
