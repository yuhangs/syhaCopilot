package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/models"
)

// AgentManager handles agent CRUD, storage, and retrieval.
// Agents are persisted as JSON files in ./syha-data/agents/{id}/agent.json
type AgentManager struct {
	mu        sync.RWMutex
	agents    map[string]*models.AgentDefinition
	agentsDir string
}

// NewAgentManager creates an agent manager with storage at agentsDir.
func NewAgentManager(agentsDir string) *AgentManager {
	if err := os.MkdirAll(agentsDir, 0755); err != nil {
		fmt.Printf("[AGENT] failed to create agents dir: %v\n", err)
	}
	m := &AgentManager{
		agents:    make(map[string]*models.AgentDefinition),
		agentsDir: agentsDir,
	}
	m.loadAll()
	return m
}

// loadAll reads all agent YAML files from the agents directory.
func (m *AgentManager) loadAll() {
	entries, err := os.ReadDir(m.agentsDir)
	if err != nil {
		logging.L().Warn("failed to read agents dir", "path", m.agentsDir, "error", err)
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		// Try YAML first (LangChain Hub format), then JSON (legacy)
		agent := m.loadAgentFile(entry.Name())
		if agent != nil {
			agent.Normalize()
			m.agents[agent.ID] = agent
			logging.L().Info("agent loaded", "id", agent.ID, "name", agent.Name, "type", agent.AgentType)
		}
	}
}

// loadAgentFile attempts to load an agent from its directory, trying YAML then JSON.
func (m *AgentManager) loadAgentFile(agentID string) *models.AgentDefinition {
	agentDir := filepath.Join(m.agentsDir, agentID)

	// Try agent.yaml first (LangChain Hub format)
	yamlPath := filepath.Join(agentDir, "agent.yaml")
	if data, err := os.ReadFile(yamlPath); err == nil {
		var agent models.AgentDefinition
		if err := yaml.Unmarshal(data, &agent); err == nil && agent.ID != "" {
			return &agent
		}
	}

	// Fallback to agent.json (legacy format)
	jsonPath := filepath.Join(agentDir, "agent.json")
	if data, err := os.ReadFile(jsonPath); err == nil {
		var agent models.AgentDefinition
		if err := yaml.Unmarshal(data, &agent); err == nil && agent.ID != "" {
			// Legacy JSON loaded; will be saved as YAML on next write
			return &agent
		}
	}

	return nil
}

// Create creates a new agent and persists it to disk as agent.yaml (LangChain Hub format).
func (m *AgentManager) Create(agent *models.AgentDefinition) error {
	if agent.ID == "" {
		agent.ID = uuid.New().String()
	}
	if agent.Version == "" {
		agent.Version = "1.0.0"
	}
	if agent.AgentType == "" {
		agent.AgentType = "openai_functions"
	}
	if agent.Status == "" {
		agent.Status = "idle"
	}
	now := time.Now().Format(time.RFC3339)
	agent.CreatedAt = now
	agent.UpdatedAt = now
	agent.Normalize()

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.agents[agent.ID]; exists {
		return fmt.Errorf("agent '%s' already exists", agent.ID)
	}

	if err := m.saveToDisk(agent); err != nil {
		return fmt.Errorf("save agent: %w", err)
	}

	m.agents[agent.ID] = agent
	logging.L().Info("agent created", "id", agent.ID, "name", agent.Name, "type", agent.AgentType)
	return nil
}

// Get retrieves an agent by ID.
func (m *AgentManager) Get(id string) (*models.AgentDefinition, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	agent, ok := m.agents[id]
	if !ok {
		return nil, fmt.Errorf("agent '%s' not found", id)
	}
	return agent, nil
}

// Update updates an existing agent.
func (m *AgentManager) Update(id string, agent *models.AgentDefinition) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.agents[id]; !exists {
		return fmt.Errorf("agent '%s' not found", id)
	}
	agent.ID = id
	agent.UpdatedAt = time.Now().Format(time.RFC3339)
	agent.Normalize()
	if err := m.saveToDisk(agent); err != nil {
		return fmt.Errorf("save agent: %w", err)
	}
	m.agents[id] = agent
	return nil
}

// Delete removes an agent by ID.
func (m *AgentManager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.agents[id]; !exists {
		return fmt.Errorf("agent '%s' not found", id)
	}
	agentDir := filepath.Join(m.agentsDir, id)
	if err := os.RemoveAll(agentDir); err != nil {
		return fmt.Errorf("remove agent dir: %w", err)
	}
	delete(m.agents, id)
	return nil
}

// List returns summaries of all agents.
func (m *AgentManager) List() []models.AgentSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var summaries []models.AgentSummary
	for _, a := range m.agents {
		summaries = append(summaries, models.AgentSummary{
			ID:          a.ID,
			Name:        a.Name,
			Version:     a.Version,
			Description: a.Description,
			AgentType:   a.AgentType,
			Model:       a.Model,
			Status:      a.Status,
			Active:      a.Active,
		})
	}
	return summaries
}

// Search searches agents by name, description, or agent type.
func (m *AgentManager) Search(query string) []models.AgentSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()
	queryLower := strings.ToLower(query)
	var results []models.AgentSummary
	for _, a := range m.agents {
		if strings.Contains(strings.ToLower(a.Name), queryLower) ||
			strings.Contains(strings.ToLower(a.Description), queryLower) ||
			strings.Contains(strings.ToLower(a.AgentType), queryLower) {
			results = append(results, models.AgentSummary{
				ID:          a.ID,
				Name:        a.Name,
				Version:     a.Version,
				Description: a.Description,
				AgentType:   a.AgentType,
				Model:       a.Model,
				Status:      a.Status,
				Active:      a.Active,
			})
		}
	}
	return results
}

// GetAutoInjectAgents returns all active agents with auto_inject=true.
// These agents' prompts are injected into every conversation.
func (m *AgentManager) GetAutoInjectAgents() []*models.AgentDefinition {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var result []*models.AgentDefinition
	for _, a := range m.agents {
		if a.AutoInject && a.Active {
			result = append(result, a)
		}
	}
	return result
}

// MatchTriggerAgents returns agents whose trigger keywords match the user input.
// This enables passive agent activation mode.
func (m *AgentManager) MatchTriggerAgents(userInput string) []*models.AgentDefinition {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var result []*models.AgentDefinition
	for _, a := range m.agents {
		if a.MatchTrigger(userInput) {
			result = append(result, a)
		}
	}
	return result
}

// Export exports an agent to YAML.
func (m *AgentManager) Export(id string) ([]byte, error) {
	agent, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	agent.Normalize()
	data, err := yaml.Marshal(agent)
	if err != nil {
		return nil, fmt.Errorf("marshal agent: %w", err)
	}
	return data, nil
}

// Import imports an agent from YAML data.
func (m *AgentManager) Import(data []byte) (*models.AgentDefinition, error) {
	var agent models.AgentDefinition
	if err := yaml.Unmarshal(data, &agent); err != nil {
		return nil, fmt.Errorf("unmarshal agent: %w", err)
	}
	if agent.ID == "" {
		agent.ID = uuid.New().String()
	}
	agent.Normalize()
	if err := m.Create(&agent); err != nil {
		return nil, err
	}
	return &agent, nil
}

// SetStatus updates an agent's runtime status.
func (m *AgentManager) SetStatus(id, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	agent, ok := m.agents[id]
	if !ok {
		return fmt.Errorf("agent '%s' not found", id)
	}
	agent.Status = status
	agent.UpdatedAt = time.Now().Format(time.RFC3339)
	return m.saveToDisk(agent)
}

func (m *AgentManager) saveToDisk(agent *models.AgentDefinition) error {
	agentDir := filepath.Join(m.agentsDir, agent.ID)
	if err := os.MkdirAll(agentDir, 0755); err != nil {
		return err
	}
	data, err := yaml.Marshal(agent)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(agentDir, "agent.yaml"), data, 0644)
}
