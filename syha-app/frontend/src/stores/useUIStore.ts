import { create } from 'zustand';
import type { RightPanelTab, Toast } from '@/types';

type ConnectionStatus = 'wails' | 'offline';

interface UIState {
  rightPanelOpen: boolean;
  rightPanelTab: RightPanelTab;
  toasts: Toast[];
  loading: boolean;
  connectionStatus: ConnectionStatus;
  setRightPanelOpen: (open: boolean) => void;
  toggleRightPanel: () => void;
  setRightPanelTab: (tab: RightPanelTab) => void;
  addToast: (toast: Omit<Toast, 'id'>) => void;
  removeToast: (id: string) => void;
  setLoading: (loading: boolean) => void;
  setConnectionStatus: (status: ConnectionStatus) => void;
}

let toastCounter = 0;

export const useUIStore = create<UIState>((set) => ({
  rightPanelOpen: true,
  rightPanelTab: 'workspace',
  toasts: [],
  loading: false,
  connectionStatus: 'offline',

  setRightPanelOpen: (open: boolean) => {
    set({ rightPanelOpen: open });
  },

  toggleRightPanel: () => {
    set((state) => ({ rightPanelOpen: !state.rightPanelOpen }));
  },

  setRightPanelTab: (tab: RightPanelTab) => {
    set({ rightPanelTab: tab });
  },

  addToast: (toast: Omit<Toast, 'id'>) => {
    const id = `toast-${++toastCounter}-${Date.now()}`;
    const newToast: Toast = { ...toast, id };
    set((state) => ({ toasts: [...state.toasts, newToast] }));

    // Auto-remove after duration
    const duration = toast.type === 'error' ? 5000 : 3000;
    setTimeout(() => {
      set((state) => ({
        toasts: state.toasts.filter((t) => t.id !== id),
      }));
    }, duration);
  },

  removeToast: (id: string) => {
    set((state) => ({
      toasts: state.toasts.filter((t) => t.id !== id),
    }));
  },

  setLoading: (loading: boolean) => {
    set({ loading });
  },

  setConnectionStatus: (status: ConnectionStatus) => {
    set({ connectionStatus: status });
  },
}));
