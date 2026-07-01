import { describe, it, expect, beforeEach, vi } from 'vitest';
import { useChatStore } from './useChatStore';
import { api } from '@/utils/api';

vi.mock('@/utils/api', () => ({
  api: {
    getMessages: vi.fn(),
    sendMessage: vi.fn(),
    stopTask: vi.fn(),
    getSessions: vi.fn().mockResolvedValue([]),
    subscribeAgentEvents: vi.fn(() => () => {}),
  },
}));

describe('useChatStore', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    useChatStore.setState({
      sessionData: {},
      liveSteps: {},
      traceSteps: {},
      inputValue: '',
    });
  });

  describe('fetchMessages', () => {
    it('should store fetched messages per session', async () => {
      const mockMessages = [
        { id: 'm1', session_id: 's1', role: 'user' as const, content: 'Hello', created_at: '2026-05-29T10:00:00Z' },
        { id: 'm2', session_id: 's1', role: 'syha' as const, content: 'Hi there!', created_at: '2026-05-29T10:00:01Z' },
      ];
      vi.mocked(api.getMessages).mockResolvedValue(mockMessages);

      await useChatStore.getState().fetchMessages('s1');

      const sd = useChatStore.getState().sessionData['s1'];
      expect(sd).toBeDefined();
      expect(sd.messages).toHaveLength(2);
      expect(sd.loading).toBe(false);
    });

    it('should handle fetch error per session', async () => {
      vi.mocked(api.getMessages).mockRejectedValue(new Error('Not found'));

      await useChatStore.getState().fetchMessages('s1');

      const sd = useChatStore.getState().sessionData['s1'];
      expect(sd.error).toBe('Not found');
    });

    it('should not re-fetch when sending (use in-memory cache)', async () => {
      // Simulate active streaming session
      useChatStore.setState({
        sessionData: {
          s1: {
            messages: [{ id: 'temp', session_id: 's1', role: 'user', content: 'Hi', created_at: '' }],
            streamContent: 'partial...',
            streamReasoning: '',
            sending: true,
            loading: false,
            error: null,
            currentStatus: '',
            currentStatusMessage: '',
            answerStreamingStarted: false,
          },
        },
      });

      await useChatStore.getState().fetchMessages('s1');

      // Should NOT have called getMessages since sending is true
      expect(api.getMessages).not.toHaveBeenCalled();
    });
  });

  describe('sendMessage', () => {
    it('should add user message and response per session', async () => {
      vi.mocked(api.sendMessage).mockResolvedValue('Response');

      await useChatStore.getState().sendMessage('s1', 'Hello');

      const state = useChatStore.getState();
      const sd = state.sessionData['s1'];
      expect(sd).toBeDefined();
      expect(sd.messages).toHaveLength(2);
      expect(sd.messages[0].role).toBe('user');
      expect(sd.messages[1].role).toBe('syha');
      expect(state.inputValue).toBe('');
      expect(sd.sending).toBe(false);
    });

    it('should handle send error per session', async () => {
      vi.mocked(api.sendMessage).mockRejectedValue(new Error('Timeout'));

      await useChatStore.getState().sendMessage('s1', 'Hello');

      const sd = useChatStore.getState().sessionData['s1'];
      expect(sd.error).toBe('Timeout');
      expect(sd.sending).toBe(false);
    });

    it('should not overwrite other sessions when sending', async () => {
      // Pre-populate session s2
      useChatStore.setState({
        sessionData: {
          s2: {
            messages: [
              { id: 'old', session_id: 's2', role: 'user', content: 'Old', created_at: '' },
            ],
            streamContent: '', streamReasoning: '',
            sending: false, loading: false, error: null,
            currentStatus: '', currentStatusMessage: '', answerStreamingStarted: false,
          },
        },
      });

      vi.mocked(api.sendMessage).mockResolvedValue('Response for s1');

      await useChatStore.getState().sendMessage('s1', 'Hello');

      // s2 should still have its original messages
      const sd2 = useChatStore.getState().sessionData['s2'];
      expect(sd2.messages).toHaveLength(1);
      expect(sd2.messages[0].content).toBe('Old');

      // s1 should have the new messages
      const sd1 = useChatStore.getState().sessionData['s1'];
      expect(sd1.messages).toHaveLength(2);
    });
  });

  describe('setInputValue', () => {
    it('should update input value', () => {
      useChatStore.getState().setInputValue('test');
      expect(useChatStore.getState().inputValue).toBe('test');
    });
  });

  describe('clearAll', () => {
    it('should clear all session data', () => {
      useChatStore.setState({
        sessionData: {
          s1: {
            messages: [{ id: 'm1', session_id: 's1', role: 'user', content: 'Hi', created_at: '' }],
            streamContent: '', streamReasoning: '', sending: false, loading: false, error: null,
            currentStatus: '', currentStatusMessage: '', answerStreamingStarted: false,
          },
        },
      });
      useChatStore.getState().clearAll();
      expect(Object.keys(useChatStore.getState().sessionData)).toHaveLength(0);
    });
  });

  describe('evictSession', () => {
    it('should remove cached session data', () => {
      useChatStore.setState({
        sessionData: {
          s1: { messages: [{ id: 'm1', session_id: 's1', role: 'user', content: 'Hi', created_at: '' }], streamContent: '', streamReasoning: '', sending: false, loading: false, error: null, currentStatus: '', currentStatusMessage: '', answerStreamingStarted: false },
          s2: { messages: [], streamContent: '', streamReasoning: '', sending: false, loading: false, error: null, currentStatus: '', currentStatusMessage: '', answerStreamingStarted: false },
        },
      });

      useChatStore.getState().evictSession('s1');

      const state = useChatStore.getState();
      expect(state.sessionData['s1']).toBeUndefined();
      expect(state.sessionData['s2']).toBeDefined();
    });
  });
});
