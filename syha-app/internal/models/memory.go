package models

import "time"

// MemoryType classifies long-term memories.
type MemoryType string

const (
	MemoryEpisodic    MemoryType = "episodic"
	MemorySemantic    MemoryType = "semantic"
	MemoryProcedural  MemoryType = "procedural"
	MemoryPreference  MemoryType = "preference"
)

// Memory represents a single long-term memory entry.
type Memory struct {
	MemoryID         string    `json:"memory_id"`
	MemoryType       MemoryType `json:"memory_type"`
	Content          string    `json:"content"`
	ContentEmbedding []byte    `json:"content_embedding,omitempty"`
	ImportanceScore  float64   `json:"importance_score"`
	IsActive         bool      `json:"is_active"`
	CreatedAt        time.Time `json:"created_at"`
}

// MemorySearchResult wraps a memory with its search relevance score.
type MemorySearchResult struct {
	Memory Memory  `json:"memory"`
	Score  float64 `json:"score"`
}
