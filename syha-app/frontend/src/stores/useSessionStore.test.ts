import { describe, it, expect, beforeEach, vi } from 'vitest';
import { useSessionStore } from './useSessionStore';
import { api } from '@/utils/api';

vi.mock('@/utils/api', () => ({
  api: {
    getSessions: vi.fn(),
    createSession: vi.fn(),
    deleteSession: vi.fn(),
  },
}));

describe('useSessionStore', () => {
  const mockSessions = [
    { id: '1', title: '测试会话', emoji: '🧠', status: 'active' as const, message_count: 5, token_count: 1000, created_at: '2026-05-29T10:00:00Z', updated_at: '2026-05-29T14:00:00Z', archived: false },
    { id: '2', title: '旧会话', emoji: '📝', status: 'active' as const, message_count: 2, token_count: 500, created_at: '2026-05-20T10:00:00Z', updated_at: '2026-05-20T12:00:00Z', archived: false },
  ];

  beforeEach(() => {
    vi.clearAllMocks();
    useSessionStore.setState({
      sessions: [],
      groups: [],
      selectedId: null,
      loading: false,
      error: null,
    });
  });

  describe('fetchSessions', () => {
    it('should fetch and group sessions by date', async () => {
      vi.mocked(api.getSessions).mockResolvedValue(mockSessions);

      await useSessionStore.getState().fetchSessions();

      const state = useSessionStore.getState();
      expect(state.sessions).toHaveLength(2);
      expect(state.groups.length).toBeGreaterThan(0);
      expect(state.loading).toBe(false);
      expect(state.error).toBeNull();
    });

    it('should auto-select first session', async () => {
      vi.mocked(api.getSessions).mockResolvedValue(mockSessions);

      await useSessionStore.getState().fetchSessions();

      const state = useSessionStore.getState();
      expect(state.selectedId).toBe('1');
    });

    it('should handle fetch error', async () => {
      vi.mocked(api.getSessions).mockRejectedValue(new Error('Network error'));

      await useSessionStore.getState().fetchSessions();

      const state = useSessionStore.getState();
      expect(state.error).toBe('Network error');
      expect(state.loading).toBe(false);
    });
  });

  describe('createSession', () => {
    it('should create and prepend a new session', async () => {
      const newSession = { ...mockSessions[0], id: '3', title: '新会话' };
      vi.mocked(api.createSession).mockResolvedValue(newSession);

      useSessionStore.setState({ sessions: mockSessions });
      const result = await useSessionStore.getState().createSession('新会话');

      const state = useSessionStore.getState();
      expect(state.sessions[0].id).toBe('3');
      expect(state.selectedId).toBe('3');
      expect(result.title).toBe('新会话');
    });
  });

  describe('deleteSession', () => {
    it('should delete a session and update selectedId', async () => {
      vi.mocked(api.deleteSession).mockResolvedValue(undefined);

      useSessionStore.setState({ sessions: mockSessions, selectedId: '1' });
      await useSessionStore.getState().deleteSession('1');

      const state = useSessionStore.getState();
      expect(state.sessions).toHaveLength(1);
      expect(state.selectedId).toBe('2');
    });

    it('should set selectedId to null if last session deleted', async () => {
      vi.mocked(api.deleteSession).mockResolvedValue(undefined);

      useSessionStore.setState({ sessions: [mockSessions[0]], selectedId: '1' });
      await useSessionStore.getState().deleteSession('1');

      const state = useSessionStore.getState();
      expect(state.sessions).toHaveLength(0);
      expect(state.selectedId).toBeNull();
    });
  });

  describe('selectSession', () => {
    it('should update selectedId', () => {
      useSessionStore.getState().selectSession('1');
      expect(useSessionStore.getState().selectedId).toBe('1');
    });
  });
});
