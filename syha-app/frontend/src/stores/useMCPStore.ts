import { create } from 'zustand';
import type { MCPServer } from '@/types';
import { api } from '@/utils/api';

interface MCPState {
  servers: MCPServer[];
  loading: boolean;
  error: string | null;
  fetchServers: () => Promise<void>;
  addServer: (server: MCPServer) => Promise<void>;
  deleteServer: (id: string) => Promise<void>;
}

export const useMCPStore = create<MCPState>((set) => ({
  servers: [],
  loading: false,
  error: null,

  fetchServers: async () => {
    set({ loading: true, error: null });
    try {
      const servers = await api.getMCPServers();
      set({ servers: Array.isArray(servers) ? servers : [], loading: false });
    } catch (err) {
      set({ error: (err as Error).message, loading: false });
    }
  },

  addServer: async (server: MCPServer) => {
    await api.addMCPServer(server);
    // addMCPServer now returns void — refetch to get updated list
    set((state) => ({ servers: [...state.servers, { ...server, status: 'disconnected' as const, tools: [] }] }));
  },

  deleteServer: async (id: string) => {
    await api.removeMCPServer(id);
    set((state) => ({ servers: state.servers.filter((s) => s.id !== id) }));
  },
}));
