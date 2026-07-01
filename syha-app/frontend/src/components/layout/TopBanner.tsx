import React, { useState, useEffect, useCallback } from 'react';
import './TopBanner.css';

type BannerType = 'warning' | 'error' | 'info' | 'success';
type ConnectionStatus = 'wails' | 'offline';

interface BannerState {
  visible: boolean;
  type: BannerType;
  message: string;
  persistent: boolean;
}

/**
 * TopBanner - displays connectivity status and app-wide notifications.
 *
 * Automatically monitors:
 * - Wails IPC connection status (via custom syha:connection-change event)
 * - Browser online/offline status
 */
export const TopBanner: React.FC = () => {
  const [banner, setBanner] = useState<BannerState>({
    visible: false,
    type: 'warning',
    message: '',
    persistent: false,
  });
  const [dismissed, setDismissed] = useState<string[]>([]);

  const showBanner = useCallback((b: Omit<BannerState, 'persistent'> & { persistent?: boolean }) => {
    if (dismissed.includes(b.message)) return;
    setBanner({
      ...b,
      persistent: b.persistent ?? false,
    });
  }, [dismissed]);

  const dismissBanner = useCallback(() => {
    if (!banner.persistent) {
      setDismissed((prev) => [...prev, banner.message]);
      setBanner((prev) => ({ ...prev, visible: false }));
    }
  }, [banner]);

  // Monitor connection status changes
  useEffect(() => {
    const handleConnectionChange = (e: Event) => {
      const { status } = (e as CustomEvent<{ status: ConnectionStatus }>).detail;

      switch (status) {
        case 'wails':
          // Connected — clear any offline banners
          setBanner((prev) =>
            prev.message.includes('离线') || prev.message.includes('断开')
              ? { ...prev, visible: false }
              : prev,
          );
          break;
        case 'offline':
          showBanner({
            visible: true,
            type: 'warning',
            message: '⚠️ Wails 连接已断开，请重启应用',
            persistent: false,
          });
          break;
      }
    };

    window.addEventListener('syha:connection-change', handleConnectionChange);
    return () => window.removeEventListener('syha:connection-change', handleConnectionChange);
  }, [showBanner]);

  // Monitor browser online/offline status
  useEffect(() => {
    const handleOnline = () => {
      setBanner((prev) =>
        prev.message.includes('网络连接已断开')
          ? { ...prev, visible: false }
          : prev,
      );
      showBanner({
        visible: true,
        type: 'success',
        message: '✅ 网络连接已恢复',
        persistent: false,
      });
      setTimeout(() => {
        setBanner((prev) =>
          prev.message === '✅ 网络连接已恢复'
            ? { ...prev, visible: false }
            : prev,
        );
      }, 3000);
    };

    const handleOffline = () => {
      showBanner({
        visible: true,
        type: 'error',
        message: '❌ 网络连接已断开，AI 推理功能暂不可用',
        persistent: false,
      });
    };

    window.addEventListener('online', handleOnline);
    window.addEventListener('offline', handleOffline);

    return () => {
      window.removeEventListener('online', handleOnline);
      window.removeEventListener('offline', handleOffline);
    };
  }, [showBanner]);

  if (!banner.visible) return null;

  return (
    <div
      className={`top-banner top-banner-${banner.type}`}
      onClick={dismissBanner}
      role="alert"
      aria-live="polite"
    >
      <span>{banner.message}</span>
    </div>
  );
};
