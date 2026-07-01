import { create } from 'zustand';
import type { Session, SessionGroup } from '@/types';
import { api } from '@/utils/api';

function groupSessionsByDate(sessions: Session[]): SessionGroup[] {
  if (!sessions || !Array.isArray(sessions)) return [];

  const now = new Date();
  const today: Session[] = [];
  const yesterday: Session[] = [];
  const thisWeek: Session[] = [];
  const older: Session[] = [];

  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const yesterdayStart = new Date(todayStart.getTime() - 86400000);
  const weekStart = new Date(todayStart.getTime() - 7 * 86400000);

  sessions.forEach((s) => {
    const d = new Date(s.updated_at);
    if (d >= todayStart) {
      today.push(s);
    } else if (d >= yesterdayStart) {
      yesterday.push(s);
    } else if (d >= weekStart) {
      thisWeek.push(s);
    } else {
      older.push(s);
    }
  });

  const groups: SessionGroup[] = [];
  if (today.length) groups.push({ label: '今天', sessions: today });
  if (yesterday.length) groups.push({ label: '昨天', sessions: yesterday });
  if (thisWeek.length) groups.push({ label: '本周', sessions: thisWeek });
  if (older.length) groups.push({ label: '更早', sessions: older });

  return groups;
}

interface SessionState {
  sessions: Session[];
  groups: SessionGroup[];
  selectedId: string | null;
  loading: boolean;
  error: string | null;
  /** Incremented after each fetchSessions(), triggers dependent UIs to refresh */
  refreshVersion: number;
  fetchSessions: () => Promise<void>;
  createSession: (title: string) => Promise<Session>;
  deleteSession: (id: string) => Promise<void>;
  deleteAllSessions: () => Promise<string>;
  selectSession: (id: string) => void;
  /** Zero out the current session's stats and bump refreshVersion to sync workspace tab */
  clearCurrentSessionStats: () => void;
}

const LAST_SESSION_KEY = 'syha_last_session_id';

export const useSessionStore = create<SessionState>((set, get) => ({
  sessions: [],
  groups: [],
  selectedId: null,
  loading: false,
  error: null,
  refreshVersion: 0,

  fetchSessions: async () => {
    set({ loading: true, error: null });
    try {
      const sessions = await api.getSessions();
      const groups = groupSessionsByDate(sessions);
      set((s) => ({ sessions, groups, loading: false, refreshVersion: s.refreshVersion + 1 }));

      if (!get().selectedId && sessions.length > 0) {
        // Restore last selected session if it still exists
        const lastId = localStorage.getItem(LAST_SESSION_KEY);
        const restored = lastId && sessions.find((s) => s.id === lastId);
        set({ selectedId: restored ? restored.id : sessions[0].id });
      }
    } catch (err) {
      set({ error: (err as Error).message, loading: false });
    }
  },

  createSession: async (title: string) => {
    const session = await api.createSession(title);
    const { sessions } = get();
    const newSessions = [session, ...sessions];
    const groups = groupSessionsByDate(newSessions);
    set({ sessions: newSessions, groups, selectedId: session.id });
    localStorage.setItem(LAST_SESSION_KEY, session.id);
    return session;
  },

  deleteSession: async (id: string) => {
    await api.deleteSession(id);
    const { sessions, selectedId } = get();
    const newSessions = sessions.filter((s) => s.id !== id);
    const groups = groupSessionsByDate(newSessions);
    const newSelectedId = selectedId === id ? (newSessions[0]?.id || null) : selectedId;
    set({ sessions: newSessions, groups, selectedId: newSelectedId });
    if (newSelectedId) {
      localStorage.setItem(LAST_SESSION_KEY, newSelectedId);
    } else {
      localStorage.removeItem(LAST_SESSION_KEY);
    }
  },

  deleteAllSessions: async () => {
    // Clear frontend state immediately (optimistic) so the UI updates
    // instantly, even if the backend API is slow or fails.
    set({ sessions: [], groups: [], selectedId: null });
    localStorage.removeItem(LAST_SESSION_KEY);

    let result = '已清除全部会话';
    let deleteSucceeded = false;
    try {
      result = await api.deleteAllSessions();
      deleteSucceeded = true;
    } catch (err) {
      console.warn('[sessionStore] Backend DeleteAllSessions failed, frontend already cleared:', err);
      // Frontend is already cleared. We intentionally do NOT re-fetch below,
      // because re-fetching would bring back old sessions that the backend
      // still has (since the delete failed), causing a confusing "flash-back".
      // The user sees a clean UI; if sessions weren't actually deleted they
      // will reappear on next app launch when fetchSessions() runs.
    }

    // Re-fetch to confirm backend is fully cleared (only if delete succeeded)
    if (deleteSucceeded) {
      try {
        const fresh = await api.getSessions();
        if (fresh.length > 0) {
          // Edge case: backend still has sessions after "delete all"
          // (e.g., concurrent creation). Re-sync without auto-selecting.
          const freshGroups = groupSessionsByDate(fresh);
          set({ sessions: fresh, groups: freshGroups, selectedId: null });
        }
      } catch { /* ignore — best-effort re-sync */ }
    }
    return result;
  },

  selectSession: (id: string) => {
    set({ selectedId: id });
    localStorage.setItem(LAST_SESSION_KEY, id);
  },

  clearCurrentSessionStats: () => {
    const { sessions, selectedId } = get();
    if (!selectedId) return;
    const updated = sessions.map((s) =>
      s.id === selectedId ? { ...s, message_count: 0, token_count: 0 } : s,
    );
    set((s) => ({
      sessions: updated,
      groups: groupSessionsByDate(updated),
      refreshVersion: s.refreshVersion + 1,
    }));
  },
}));
