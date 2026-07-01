import React from 'react';
import { useUIStore } from '@/stores';
import type { RightPanelTab } from '@/types';
import { WorkspaceTab } from '../panels/WorkspaceTab';
import { TaskTab } from '../panels/TaskTab';
import { SkillTab } from '../panels/SkillTab';
import { MCPTab } from '../panels/MCPTab';
import { AgentTab } from '../panels/AgentTab';
import { SecurityTab } from '../panels/SecurityTab';
import { SettingsTab } from '../panels/SettingsTab';
import './RightPanel.css';

const TABS: { key: RightPanelTab; label: string }[] = [
  { key: 'workspace', label: '工作区' },
  { key: 'task', label: '任务' },
  { key: 'skill', label: '技能' },
  { key: 'mcp', label: 'MCP' },
  { key: 'agent', label: 'Agent' },
  { key: 'security', label: '安全' },
  { key: 'settings', label: '设置' },
];

const TAB_COMPONENTS: Record<RightPanelTab, React.FC> = {
  workspace: WorkspaceTab,
  task: TaskTab,
  skill: SkillTab,
  mcp: MCPTab,
  agent: AgentTab,
  security: SecurityTab,
  settings: SettingsTab,
};

export const RightPanel: React.FC = () => {
  const { rightPanelOpen, rightPanelTab, setRightPanelTab } = useUIStore();

  return (
    <aside className={`right-panel ${rightPanelOpen ? '' : 'collapsed'}`}>
      <div className="right-tabs">
        {TABS.map((tab) => (
          <button
            key={tab.key}
            className={`right-tab ${rightPanelTab === tab.key ? 'right-tab-active' : ''}`}
            onClick={() => setRightPanelTab(tab.key)}
          >
            {tab.label}
          </button>
        ))}
      </div>

      <div className="right-content">
        {Object.entries(TAB_COMPONENTS).map(([key, Component]) => (
          <div
            key={key}
            style={{
              display: rightPanelTab === key ? 'flex' : 'none',
              flex: 1,
              flexDirection: 'column',
              overflowY: 'auto',
              minHeight: 0,
            }}
          >
            <Component />
          </div>
        ))}
      </div>
    </aside>
  );
};
