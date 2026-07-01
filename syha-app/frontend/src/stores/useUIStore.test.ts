import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { useUIStore } from './useUIStore';

describe('useUIStore', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    useUIStore.setState({
      rightPanelOpen: true,
      rightPanelTab: 'workspace',
      toasts: [],
      loading: false,
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  describe('right panel', () => {
    it('should toggle right panel', () => {
      const state = useUIStore.getState();
      expect(state.rightPanelOpen).toBe(true);

      state.toggleRightPanel();
      expect(useUIStore.getState().rightPanelOpen).toBe(false);

      useUIStore.getState().toggleRightPanel();
      expect(useUIStore.getState().rightPanelOpen).toBe(true);
    });

    it('should set right panel open state', () => {
      useUIStore.getState().setRightPanelOpen(false);
      expect(useUIStore.getState().rightPanelOpen).toBe(false);
    });

    it('should set right panel tab', () => {
      useUIStore.getState().setRightPanelTab('task');
      expect(useUIStore.getState().rightPanelTab).toBe('task');
    });
  });

  describe('toasts', () => {
    it('should add and auto-remove toast', () => {
      const state = useUIStore.getState();
      state.addToast({ type: 'success', message: '操作成功' });

      expect(useUIStore.getState().toasts).toHaveLength(1);
      expect(useUIStore.getState().toasts[0].type).toBe('success');

      // Fast-forward past auto-remove duration
      vi.advanceTimersByTime(3500);
      expect(useUIStore.getState().toasts).toHaveLength(0);
    });

    it('should keep error toasts longer', () => {
      useUIStore.getState().addToast({ type: 'error', message: '错误' });

      vi.advanceTimersByTime(3500);
      expect(useUIStore.getState().toasts).toHaveLength(1);

      vi.advanceTimersByTime(2000);
      expect(useUIStore.getState().toasts).toHaveLength(0);
    });

    it('should manually remove toast', () => {
      const state = useUIStore.getState();
      state.addToast({ type: 'info', message: '信息' });
      const toastId = useUIStore.getState().toasts[0].id;

      useUIStore.getState().removeToast(toastId);
      expect(useUIStore.getState().toasts).toHaveLength(0);
    });

    it('should handle multiple toasts', () => {
      const state = useUIStore.getState();
      state.addToast({ type: 'success', message: '1' });
      state.addToast({ type: 'error', message: '2' });
      state.addToast({ type: 'info', message: '3' });

      expect(useUIStore.getState().toasts).toHaveLength(3);
    });
  });

  describe('loading', () => {
    it('should set loading state', () => {
      useUIStore.getState().setLoading(true);
      expect(useUIStore.getState().loading).toBe(true);

      useUIStore.getState().setLoading(false);
      expect(useUIStore.getState().loading).toBe(false);
    });
  });
});
