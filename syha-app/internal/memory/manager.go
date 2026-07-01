package memory

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/tmc/langchaingo/llms"

	"github.com/syha/syha-app/internal/db"
	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/models"
)

// Manager orchestrates short-term and long-term memory.
type Manager struct {
	db         *db.DB
	shortTerm  map[string][]llms.MessageContent // sessionID -> messages
	workingMem map[string]interface{}           // current task context
}

// NewManager creates a memory manager.
func NewManager(database *db.DB) *Manager {
	return &Manager{
		db:         database,
		shortTerm:  make(map[string][]llms.MessageContent),
		workingMem: make(map[string]interface{}),
	}
}

// ---- Short-term Memory (langchaingo compatible) ----

// AddMessage adds a chat message to the short-term buffer for a session.
func (m *Manager) AddMessage(ctx context.Context, sessionID string, msg llms.MessageContent) error {
	m.shortTerm[sessionID] = append(m.shortTerm[sessionID], msg)
	// Trim to keep most recent 50 messages (roughly 4000 tokens)
	if len(m.shortTerm[sessionID]) > 50 {
		m.shortTerm[sessionID] = m.shortTerm[sessionID][len(m.shortTerm[sessionID])-50:]
	}
	return nil
}

// Messages returns the short-term chat history for a session.
func (m *Manager) Messages(ctx context.Context, sessionID string) ([]llms.MessageContent, error) {
	msgs, ok := m.shortTerm[sessionID]
	if !ok {
		return nil, nil
	}
	return msgs, nil
}

// Clear clears the short-term memory for a session.
func (m *Manager) Clear(ctx context.Context, sessionID string) error {
	delete(m.shortTerm, sessionID)
	return nil
}

// LoadHistory loads messages from the database into short-term memory.
// It translates the application-level roles ("user", "assistant") into
// langchaingo ChatMessageType values ("human", "ai") so that the openai
// backend can correctly consume them.
func (m *Manager) LoadHistory(ctx context.Context, sessionID string) error {
	msgs, err := m.db.GetRecentMessages(sessionID, 50)
	if err != nil {
		return fmt.Errorf("load history: %w", err)
	}

	// Clear stale short-term memory and rebuild from DB to avoid duplication.
	chatMsgs := make([]llms.MessageContent, 0, len(msgs))
	roleCounts := map[string]int{}
	for _, msg := range msgs {
		roleStr := string(msg.Role)
		roleCounts[roleStr]++

		// Skip tool messages — they require ToolCallID/Name context
		// that is not stored in DB and cannot be reconstructed from text alone.
		// DeepSeek/OpenAI require ToolCallResponse parts for role=tool messages.
		if msg.Role == models.RoleTool {
			continue
		}

		chatRole := appRoleToChatType(msg.Role)
		chatMsgs = append(chatMsgs, llms.TextParts(chatRole, msg.Content))
	}
	m.shortTerm[sessionID] = chatMsgs

	logging.L().Info("history_loaded",
		"session_id", sessionID,
		"num_messages", len(msgs),
		"roles", roleCounts,
	)
	return nil
}

// appRoleToChatType maps the application's Role constants
// ("user","assistant","system","tool") to langchaingo's
// ChatMessageType ("human","ai","system","tool").
func appRoleToChatType(r models.Role) llms.ChatMessageType {
	switch r {
	case models.RoleUser:
		return llms.ChatMessageTypeHuman
	case models.RoleAssistant:
		return llms.ChatMessageTypeAI
	case models.RoleSystem:
		return llms.ChatMessageTypeSystem
	case models.RoleTool:
		return llms.ChatMessageTypeTool
	default:
		return llms.ChatMessageTypeHuman // safest fallback
	}
}

// ---- Long-term Memory ----

// StoreEpisodic stores an episodic memory (user interaction record).
func (m *Manager) StoreEpisodic(ctx context.Context, content string, importance float64) (*models.Memory, error) {
	return m.storeMemory(models.MemoryEpisodic, content, importance)
}

// StoreSemantic stores a semantic memory (fact/preference).
func (m *Manager) StoreSemantic(ctx context.Context, content string, importance float64) (*models.Memory, error) {
	return m.storeMemory(models.MemorySemantic, content, importance)
}

// StoreProcedural stores a procedural memory (successful code template).
func (m *Manager) StoreProcedural(ctx context.Context, content string) (*models.Memory, error) {
	return m.storeMemory(models.MemoryProcedural, content, 0.8)
}

// StorePreference stores a user preference.
func (m *Manager) StorePreference(ctx context.Context, content string) (*models.Memory, error) {
	return m.storeMemory(models.MemoryPreference, content, 1.0)
}

func (m *Manager) storeMemory(memType models.MemoryType, content string, importance float64) (*models.Memory, error) {
	mem := &models.Memory{
		MemoryID:        uuid.New().String(),
		MemoryType:      memType,
		Content:         content,
		ImportanceScore: importance,
		IsActive:        true,
		CreatedAt:       time.Now(),
	}
	if err := m.db.InsertMemory(mem); err != nil {
		return nil, fmt.Errorf("insert memory: %w", err)
	}
	return mem, nil
}

// Retrieve retrieves top-K memories matching a query using keyword search.
func (m *Manager) Retrieve(ctx context.Context, query string, topK int) ([]models.MemorySearchResult, error) {
	memories, err := m.db.SearchMemoriesByKeyword(query, topK+10) // oversample
	if err != nil {
		return nil, fmt.Errorf("search memories: %w", err)
	}
	var results []models.MemorySearchResult
	for _, mem := range memories {
		if len(results) >= topK {
			break
		}
		results = append(results, models.MemorySearchResult{
			Memory: mem,
			Score:  mem.ImportanceScore,
		})
	}
	return results, nil
}

// ListMemories returns all active long-term memories, optionally filtered by type.
func (m *Manager) ListMemories(memType models.MemoryType) ([]models.Memory, error) {
	return m.db.ListMemories(memType)
}

// StoreMem is a generic version of StoreEpisodic/StoreSemantic/etc. that
// accepts any MemoryType. Used by automated memory extraction pipelines.
func (m *Manager) StoreMem(memType models.MemoryType, content string, importance float64) (*models.Memory, error) {
	return m.storeMemory(memType, content, importance)
}

// Forget deactivates a memory.
func (m *Manager) Forget(memoryID string) error {
	return m.db.DeactivateMemory(memoryID)
}

// ForgetAll deactivates all long-term memories at once.
func (m *Manager) ForgetAll() error {
	_, err := m.db.Conn().Exec(`UPDATE memories SET is_active = 0`)
	if err != nil {
		return fmt.Errorf("forget all memories: %w", err)
	}
	logging.L().Info("all_memories_deactivated")
	return nil
}

// Compress compresses multiple related memories into a summary.
func (m *Manager) Compress(memories []models.Memory) (string, error) {
	if len(memories) <= 1 {
		return "", fmt.Errorf("nothing to compress")
	}
	return fmt.Sprintf("Compressed %d memories", len(memories)), nil
}

// ---- Working Memory ----

// SetWorking stores a key-value pair in the current task working memory.
func (m *Manager) SetWorking(key string, value interface{}) {
	m.workingMem[key] = value
}

// GetWorking retrieves a value from working memory.
func (m *Manager) GetWorking(key string) (interface{}, bool) {
	v, ok := m.workingMem[key]
	return v, ok
}

// ClearWorking clears all working memory.
func (m *Manager) ClearWorking() {
	m.workingMem = make(map[string]interface{})
}
