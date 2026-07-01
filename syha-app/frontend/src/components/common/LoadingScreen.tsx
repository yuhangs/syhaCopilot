import React, { useEffect, useState } from 'react';
import './LoadingScreen.css';

interface LoadingScreenProps {
  /** Current startup phase for contextual messaging */
  phase?: 'detecting' | 'connecting' | 'ready';
}

const PHASE_MESSAGES: Record<string, { status: string; sub: string }> = {
  detecting: { status: '正在检测运行环境...', sub: '检测 Wails 运行时' },
  connecting: { status: '正在初始化 Wails 运行时...', sub: '建立 IPC 通信通道' },
  ready: { status: '正在启动 syha...', sub: '加载记忆系统...' },
};

export const LoadingScreen: React.FC<LoadingScreenProps> = ({ phase = 'detecting' }) => {
  const [percent, setPercent] = useState(0);
  const [dotCount, setDotCount] = useState(0);
  const messages = PHASE_MESSAGES[phase] || PHASE_MESSAGES.detecting;

  useEffect(() => {
    const interval = setInterval(() => {
      setPercent((prev) => {
        if (prev >= 100) {
          clearInterval(interval);
          return 100;
        }
        // Slow down as we approach 100%
        const increment = prev < 30 ? 2 : prev < 60 ? 1.5 : prev < 85 ? 1 : 0.5;
        return Math.min(prev + increment, 100);
      });
    }, 30);

    return () => clearInterval(interval);
  }, []);

  // Animated dots for status text
  useEffect(() => {
    const dotInterval = setInterval(() => {
      setDotCount((prev) => (prev + 1) % 4);
    }, 500);
    return () => clearInterval(dotInterval);
  }, []);

  return (
    <div className="loading-screen">
      <div className="loading-logo">🧠</div>
      <div className="loading-title">syha</div>
      <div className="loading-bar-wrapper">
        <div className="loading-bar">
          <div className="loading-bar-fill" style={{ width: `${percent}%` }} />
        </div>
        <div className="loading-percent">{Math.round(percent)}%</div>
      </div>
      <div className="loading-status">
        {messages.status}{'.'.repeat(dotCount)}
      </div>
      <div className="loading-sub">{messages.sub}</div>
    </div>
  );
};
