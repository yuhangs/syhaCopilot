package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/models"
)

// Manager handles skill CRUD, storage, and matching.
type Manager struct {
	mu       sync.RWMutex
	skills   map[string]*models.Skill
	skillsDir string
}

// NewManager creates a skill manager with storage at skillsDir.
func NewManager(skillsDir string) *Manager {
	if err := os.MkdirAll(skillsDir, 0755); err != nil {
		fmt.Printf("[SKILL] failed to create skills dir: %v\n", err)
	}
	m := &Manager{
		skills:    make(map[string]*models.Skill),
		skillsDir: skillsDir,
	}
	m.loadAll()
	return m
}

// loadAll reads all skill YAML files from the skills directory.
func (m *Manager) loadAll() {
	entries, err := os.ReadDir(m.skillsDir)
	if err != nil {
		logging.L().Warn("failed to read skills dir", "path", m.skillsDir, "error", err)
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		// Try YAML first (LangChain Hub format), then JSON (legacy)
		skill := m.loadSkillFile(entry.Name())
		if skill != nil {
			skill.Normalize()
			m.skills[skill.ID] = skill
			logging.L().Info("skill loaded", "id", skill.ID, "name", skill.Name, "version", skill.Version)
		}
	}
}

// loadSkillFile attempts to load a skill from its directory, trying YAML then JSON.
func (m *Manager) loadSkillFile(skillID string) *models.Skill {
	skillDir := filepath.Join(m.skillsDir, skillID)

	// Try skill.yaml first (LangChain Hub format)
	yamlPath := filepath.Join(skillDir, "skill.yaml")
	if data, err := os.ReadFile(yamlPath); err == nil {
		var skill models.Skill
		if err := yaml.Unmarshal(data, &skill); err == nil && skill.ID != "" {
			return &skill
		}
	}

	// Fallback to skill.json (legacy format)
	jsonPath := filepath.Join(skillDir, "skill.json")
	if data, err := os.ReadFile(jsonPath); err == nil {
		var skill models.Skill
		if err := yaml.Unmarshal(data, &skill); err == nil && skill.ID != "" {
			// Legacy JSON loaded; it will be saved as YAML on next write
			return &skill
		}
	}

	return nil
}

// Create creates a new skill and persists it to disk as skill.yaml (LangChain Hub format).
// Performs duplicate detection: rejects skills with the same name (case-insensitive)
// or identical prompt_template content.
func (m *Manager) Create(skill *models.Skill) error {
	if skill.ID == "" {
		skill.ID = uuid.New().String()
	}
	if skill.Version == "" {
		skill.Version = "1.0.0"
	}
	if skill.ChainType == "" {
		skill.ChainType = "llm_chain"
	}
	if skill.Source == "" {
		skill.Source = "manual"
	}
	skill.Normalize()

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.skills[skill.ID]; exists {
		return fmt.Errorf("skill '%s' already exists", skill.ID)
	}

	// Duplicate detection: check for existing skills with the same name (case-insensitive)
	// or identical prompt_template content — prevents LLM from creating redundant skills.
	dupErr := m.checkDuplicateLocked(skill)
	if dupErr != nil {
		return dupErr
	}

	if err := m.saveToDisk(skill); err != nil {
		return fmt.Errorf("save skill: %w", err)
	}

	m.skills[skill.ID] = skill
	logging.L().Info("skill created", "id", skill.ID, "name", skill.Name, "chain_type", skill.ChainType)
	return nil
}

// checkDuplicateLocked checks for duplicate skills by name and content.
// Must be called with m.mu held (write lock).
func (m *Manager) checkDuplicateLocked(skill *models.Skill) error {
	nameLower := strings.ToLower(strings.TrimSpace(skill.Name))
	trimmedPrompt := strings.TrimSpace(skill.PromptTemplate)

	for _, existing := range m.skills {
		// Same name (case-insensitive) → duplicate
		if nameLower != "" && strings.ToLower(strings.TrimSpace(existing.Name)) == nameLower {
			return fmt.Errorf("技能「%s」已存在 (id: %s)，无法重复创建同名技能", skill.Name, existing.ID)
		}

		// Same prompt_template (exact match after trimming) → functionally identical
		if trimmedPrompt != "" && strings.TrimSpace(existing.PromptTemplate) == trimmedPrompt {
			return fmt.Errorf("技能功能已存在于「%s」(id: %s)，无法重复创建功能相同的技能", existing.Name, existing.ID)
		}

		// Same system_prompt (for legacy compatibility)
		trimmedSys := strings.TrimSpace(skill.SystemPrompt)
		if trimmedSys != "" && strings.TrimSpace(existing.SystemPrompt) == trimmedSys {
			return fmt.Errorf("技能功能已存在于「%s」(id: %s)，无法重复创建功能相同的技能", existing.Name, existing.ID)
		}
	}
	return nil
}

// Get retrieves a skill by ID.
func (m *Manager) Get(id string) (*models.Skill, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	skill, ok := m.skills[id]
	if !ok {
		return nil, fmt.Errorf("skill '%s' not found", id)
	}
	return skill, nil
}

// Update updates an existing skill.
func (m *Manager) Update(id string, skill *models.Skill) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.skills[id]; !exists {
		return fmt.Errorf("skill '%s' not found", id)
	}
	skill.ID = id
	skill.Normalize()
	if err := m.saveToDisk(skill); err != nil {
		return fmt.Errorf("save skill: %w", err)
	}
	m.skills[id] = skill
	return nil
}

// Delete removes a skill by ID.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.skills[id]; !exists {
		return fmt.Errorf("skill '%s' not found", id)
	}
	skillDir := filepath.Join(m.skillsDir, id)
	if err := os.RemoveAll(skillDir); err != nil {
		return fmt.Errorf("remove skill dir: %w", err)
	}
	delete(m.skills, id)
	return nil
}

// List returns summaries of all skills.
func (m *Manager) List() []models.SkillSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var summaries []models.SkillSummary
	for _, s := range m.skills {
		summaries = append(summaries, models.SkillSummary{
			ID:          s.ID,
			Name:        s.Name,
			Version:     s.Version,
			Description: s.Description,
			Category:    s.Category,
			ChainType:   s.ChainType,
			Tags:        s.Tags,
			Source:      s.Source,
		})
	}
	return summaries
}

// Search searches skills by name, description, or tags.
func (m *Manager) Search(query string) []models.SkillSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()
	queryLower := strings.ToLower(query)
	var results []models.SkillSummary
	for _, s := range m.skills {
		if strings.Contains(strings.ToLower(s.Name), queryLower) ||
			strings.Contains(strings.ToLower(s.Description), queryLower) {
			results = append(results, models.SkillSummary{
				ID:          s.ID,
				Name:        s.Name,
				Version:     s.Version,
				Description: s.Description,
				Category:    s.Category,
				ChainType:   s.ChainType,
				Tags:        s.Tags,
				Source:      s.Source,
			})
		}
	}
	return results
}

// Match finds skills that match the user's input based on trigger keywords.
func (m *Manager) Match(userInput string, minScore float64) []*models.Skill {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inputLower := strings.ToLower(userInput)
	var matches []*models.Skill
	for _, s := range m.skills {
		score := m.calculateMatchScore(s, inputLower)
		if score >= minScore {
			matches = append(matches, s)
		}
	}
	return matches
}

func (m *Manager) calculateMatchScore(skill *models.Skill, input string) float64 {
	// Keyword matching
	totalWords := 0
	matchedWords := 0
	for _, kw := range skill.TriggerKeywords {
		if strings.Contains(input, strings.ToLower(kw)) {
			matchedWords++
		}
		totalWords++
	}
	if totalWords > 0 {
		return float64(matchedWords) / float64(totalWords)
	}

	// Fallback: check name/description
	if strings.Contains(input, strings.ToLower(skill.Name)) {
		return 0.7
	}
	if strings.Contains(input, strings.ToLower(skill.Description)) {
		return 0.5
	}
	return 0.0
}

// Export exports a skill as YAML (LangChain Hub format).
func (m *Manager) Export(id string) ([]byte, error) {
	skill, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	skill.Normalize()
	data, err := yaml.Marshal(skill)
	if err != nil {
		return nil, fmt.Errorf("marshal skill: %w", err)
	}
	return data, nil
}

// Import imports a skill from YAML data.
func (m *Manager) Import(data []byte) (*models.Skill, error) {
	var skill models.Skill
	if err := yaml.Unmarshal(data, &skill); err != nil {
		return nil, fmt.Errorf("unmarshal skill: %w", err)
	}
	if skill.ID == "" {
		skill.ID = uuid.New().String()
	}
	skill.Normalize()
	if err := m.Create(&skill); err != nil {
		return nil, err
	}
	return &skill, nil
}

func (m *Manager) saveToDisk(skill *models.Skill) error {
	skillDir := filepath.Join(m.skillsDir, skill.ID)
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		return err
	}
	data, err := yaml.Marshal(skill)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(skillDir, "skill.yaml"), data, 0644)
}

// SkillListItem is used by the skill_list tool for the agent to discover skills.
type SkillListItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
}

// FindByName finds a skill by name (case-insensitive).
func (m *Manager) FindByName(name string) (*models.Skill, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	nameLower := strings.ToLower(name)
	for _, s := range m.skills {
		if strings.ToLower(s.Name) == nameLower {
			return s, nil
		}
	}
	return nil, fmt.Errorf("skill '%s' not found", name)
}

// GetAvailableSkills returns a human-readable summary of all skills for
// injection into the system prompt so the agent knows what skills exist.
func (m *Manager) GetAvailableSkills() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.skills) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n## 技能库可用技能\n")
	sb.WriteString("以下可复用技能已可用。使用 skill_list 查看详情，使用 skill_run 执行某个技能。\n")
	for _, s := range m.skills {
		sb.WriteString(fmt.Sprintf("- **%s** (id: %s): %s [触发词: %s]\n",
			s.Name, s.ID, s.Description, strings.Join(s.TriggerKeywords, ", ")))
	}
	return sb.String()
}
