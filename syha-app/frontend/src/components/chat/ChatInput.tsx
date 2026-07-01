import React, { useRef, useCallback, KeyboardEvent } from 'react';
import { Send } from 'lucide-react';
import { useChatStore } from '@/stores';

interface ChatInputProps {
  onSend: (content: string) => void;
  disabled?: boolean;
}

export const ChatInput: React.FC<ChatInputProps> = ({ onSend, disabled }) => {
  const { inputValue, setInputValue } = useChatStore();
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const handleInput = useCallback((e: React.ChangeEvent<HTMLTextAreaElement>) => {
    setInputValue(e.target.value);
    const el = e.target;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 200)}px`;
  }, [setInputValue]);

  const handleSend = useCallback(() => {
    if (inputValue.trim() && !disabled) {
      onSend(inputValue);
      if (textareaRef.current) {
        textareaRef.current.style.height = '44px';
      }
    }
  }, [inputValue, disabled, onSend]);

  const handleKeyDown = useCallback((e: KeyboardEvent<HTMLTextAreaElement>) => {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault();
      handleSend();
    }
  }, [handleSend]);

  return (
    <div className="chat-input-area">
      <div className="input-container">
        <textarea
          ref={textareaRef}
          className="chat-input"
          placeholder="💬 输入指令... (Shift+Enter 换行)"
          rows={1}
          value={inputValue}
          onChange={handleInput}
          onKeyDown={handleKeyDown}
          disabled={disabled}
        />
      </div>
      <div className="input-footer">
        <div className="input-footer-right">
          <button
            className="input-send-btn"
            title="发送 (Ctrl+Enter)"
            onClick={handleSend}
            disabled={disabled || !inputValue.trim()}
          >
            <Send size={18} />
          </button>
        </div>
      </div>
      <div className="input-info">
        Token 估算: {estimateTokens(inputValue)} | Shift+Enter 换行 | Ctrl+Enter 发送
      </div>
    </div>
  );
};

function estimateTokens(text: string): number {
  // Rough estimation: ~1.3 tokens per Chinese character, ~0.75 per English word
  const chineseChars = (text.match(/[\u4e00-\u9fff]/g) || []).length;
  const otherChars = text.replace(/[\u4e00-\u9fff]/g, '').length;
  return Math.ceil(chineseChars * 1.3 + otherChars * 0.25);
}
