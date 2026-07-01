package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/syha/syha-app/internal/models"
)

// DB wraps a SQLite database connection and provides data access methods.
type DB struct {
	conn *sql.DB
	path string
}

// New opens (or creates) the SQLite database at the given data directory.
func New(dataDir string) (*DB, error) {
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dbPath := filepath.Join(dataDir, "syha.db")
	conn, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_foreign_keys=on")
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	conn.SetMaxOpenConns(1)
	d := &DB{conn: conn, path: dbPath}
	if err := d.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return d, nil
}

// Close closes the database connection.
func (d *DB) Close() error {
	return d.conn.Close()
}

// Conn returns the underlying *sql.DB for use with langchaingo or other consumers.
func (d *DB) Conn() *sql.DB {
	return d.conn
}

// migrate creates the core tables and applies schema upgrades.
func (d *DB) migrate() error {
	// Step 1 – create core tables if they don't exist.
	schema := `
	CREATE TABLE IF NOT EXISTS sessions (
		session_id  TEXT PRIMARY KEY,
		title       TEXT NOT NULL DEFAULT '',
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
		is_archived INTEGER DEFAULT 0
	);

	CREATE TABLE IF NOT EXISTS messages (
		message_id  TEXT PRIMARY KEY,
		session_id  TEXT NOT NULL,
		role        TEXT NOT NULL,
		content     TEXT NOT NULL DEFAULT '',
		tool_calls  TEXT,
		token_count INTEGER DEFAULT 0,
		trace_steps   TEXT,
		reasoning     TEXT,
		system_prompt TEXT,
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (session_id) REFERENCES sessions(session_id)
	);

	CREATE TABLE IF NOT EXISTS memories (
		memory_id         TEXT PRIMARY KEY,
		memory_type       TEXT NOT NULL,
		content           TEXT NOT NULL DEFAULT '',
		content_embedding BLOB,
		importance_score  REAL DEFAULT 0.5,
		is_active         INTEGER DEFAULT 1,
		created_at        DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	`
	if _, err := d.conn.Exec(schema); err != nil {
		return err
	}

	// Step 2 – create installed_packages table (for dependency tracking)
	installedPkgsSchema := `
	CREATE TABLE IF NOT EXISTS installed_packages (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		pkg_type    TEXT NOT NULL,
		pkg_name    TEXT NOT NULL,
		version     TEXT DEFAULT '',
		installed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(pkg_type, pkg_name)
	);
	`
	if _, err := d.conn.Exec(installedPkgsSchema); err != nil {
		return fmt.Errorf("create installed_packages: %w", err)
	}

	// Step 3 – migrate existing tables (add columns that may be missing from older schemas).
	migrations := []struct {
		table  string
		column string
		def    string
	}{
		{"memories", "memory_type", "TEXT NOT NULL DEFAULT 'episodic'"},
		{"messages", "trace_steps", "TEXT DEFAULT ''"},
		{"messages", "reasoning", "TEXT DEFAULT ''"},
		{"messages", "system_prompt", "TEXT DEFAULT ''"},
	}
	for _, m := range migrations {
		if d.columnExists(m.table, m.column) {
			continue
		}
		stmt := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", m.table, m.column, m.def)
		if _, err := d.conn.Exec(stmt); err != nil {
			return fmt.Errorf("alter %s add %s: %w", m.table, m.column, err)
		}
	}

	// Step 3 – ensure indexes exist (after all columns are guaranteed).
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id)`,
		`CREATE INDEX IF NOT EXISTS idx_memories_type    ON memories(memory_type)`,
		`CREATE INDEX IF NOT EXISTS idx_memories_active  ON memories(is_active)`,
	}
	for _, idx := range indexes {
		if _, err := d.conn.Exec(idx); err != nil {
			return err
		}
	}
	return nil
}

// columnExists checks whether a column exists in a given table.
func (d *DB) columnExists(table, column string) bool {
	var count int
	_ = d.conn.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?",
		table, column,
	).Scan(&count)
	return count > 0
}

// ---- Sessions ----

// CreateSession inserts a new session.
func (d *DB) CreateSession(s *models.Session) error {
	_, err := d.conn.Exec(
		`INSERT INTO sessions (session_id, title, created_at, updated_at, is_archived)
		 VALUES (?, ?, ?, ?, ?)`,
		s.SessionID, s.Title, s.CreatedAt, s.UpdatedAt, s.IsArchived,
	)
	return err
}

// GetSession retrieves a session by ID.
func (d *DB) GetSession(sessionID string) (*models.Session, error) {
	s := &models.Session{}
	err := d.conn.QueryRow(
		`SELECT session_id, title, created_at, updated_at, is_archived
		 FROM sessions WHERE session_id = ?`, sessionID,
	).Scan(&s.SessionID, &s.Title, &s.CreatedAt, &s.UpdatedAt, &s.IsArchived)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// ListSessions returns all non-archived sessions ordered by update time descending.
func (d *DB) ListSessions() ([]models.SessionSummary, error) {
	rows, err := d.conn.Query(
		`SELECT s.session_id, s.title, s.updated_at,
		        COALESCE(COUNT(m.message_id), 0) AS message_count,
		        COALESCE(SUM(m.token_count), 0) AS token_count
		 FROM sessions s
		 LEFT JOIN messages m ON s.session_id = m.session_id
		 WHERE s.is_archived = 0
		 GROUP BY s.session_id
		 ORDER BY s.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.SessionSummary
	for rows.Next() {
		var s models.SessionSummary
		if err := rows.Scan(&s.SessionID, &s.Title, &s.UpdatedAt, &s.MessageCount, &s.TokenCount); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpdateSessionTitle sets the title and bumps updated_at.
func (d *DB) UpdateSessionTitle(sessionID, title string) error {
	_, err := d.conn.Exec(
		`UPDATE sessions SET title = ?, updated_at = CURRENT_TIMESTAMP WHERE session_id = ?`,
		title, sessionID,
	)
	return err
}

// ArchiveSession marks a session as archived.
func (d *DB) ArchiveSession(sessionID string) error {
	_, err := d.conn.Exec(
		`UPDATE sessions SET is_archived = 1, updated_at = CURRENT_TIMESTAMP WHERE session_id = ?`,
		sessionID,
	)
	return err
}

// DeleteSession removes a session and its messages.
func (d *DB) DeleteSession(sessionID string) error {
	_, _ = d.conn.Exec(`DELETE FROM messages WHERE session_id = ?`, sessionID)
	_, err := d.conn.Exec(`DELETE FROM sessions WHERE session_id = ?`, sessionID)
	return err
}

// DeleteAllSessions removes all sessions and their messages. Returns the count of deleted sessions.
func (d *DB) DeleteAllSessions() (int, error) {
	result, err := d.conn.Exec(`DELETE FROM messages`)
	if err != nil {
		return 0, err
	}
	result, err = d.conn.Exec(`DELETE FROM sessions`)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return int(n), nil
}

// ---- Messages ----

// InsertMessage stores a new message.
func (d *DB) InsertMessage(m *models.Message) error {
	_, err := d.conn.Exec(
		`INSERT INTO messages (message_id, session_id, role, content, tool_calls, token_count, trace_steps, reasoning, system_prompt, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.MessageID, m.SessionID, m.Role, m.Content, m.ToolCalls, m.TokenCount,
		m.TraceSteps, m.Reasoning, m.SystemPrompt, m.CreatedAt,
	)
	return err
}

// GetMessages retrieves all messages for a session ordered by creation time.
func (d *DB) GetMessages(sessionID string) ([]models.Message, error) {
	rows, err := d.conn.Query(
		`SELECT message_id, session_id, role, content, COALESCE(tool_calls,''), token_count,
		        COALESCE(trace_steps,''), COALESCE(reasoning,''), COALESCE(system_prompt,''), created_at
		 FROM messages WHERE session_id = ? ORDER BY created_at ASC`, sessionID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Message
	for rows.Next() {
		var m models.Message
		if err := rows.Scan(&m.MessageID, &m.SessionID, &m.Role, &m.Content, &m.ToolCalls,
			&m.TokenCount, &m.TraceSteps, &m.Reasoning, &m.SystemPrompt, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetRecentMessages returns the last N messages for a session.
func (d *DB) GetRecentMessages(sessionID string, limit int) ([]models.Message, error) {
	rows, err := d.conn.Query(
		`SELECT message_id, session_id, role, content, COALESCE(tool_calls,''), token_count,
		        COALESCE(trace_steps,''), COALESCE(reasoning,''), COALESCE(system_prompt,''), created_at
		 FROM messages WHERE session_id = ? ORDER BY created_at DESC LIMIT ?`, sessionID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Message
	for rows.Next() {
		var m models.Message
		if err := rows.Scan(&m.MessageID, &m.SessionID, &m.Role, &m.Content, &m.ToolCalls,
			&m.TokenCount, &m.TraceSteps, &m.Reasoning, &m.SystemPrompt, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	// Reverse to chronological order
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// DeleteMessage removes a single message by ID within a session.
func (d *DB) DeleteMessage(sessionID, messageID string) error {
	_, err := d.conn.Exec(
		`DELETE FROM messages WHERE session_id = ? AND message_id = ?`,
		sessionID, messageID,
	)
	return err
}

// ClearMessages removes all messages for a session (preserves the session itself).
func (d *DB) ClearMessages(sessionID string) error {
	_, err := d.conn.Exec(`DELETE FROM messages WHERE session_id = ?`, sessionID)
	return err
}

// ---- Memories ----

// InsertMemory stores a new long-term memory.
func (d *DB) InsertMemory(m *models.Memory) error {
	_, err := d.conn.Exec(
		`INSERT INTO memories (memory_id, memory_type, content, content_embedding, importance_score, is_active, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		m.MemoryID, m.MemoryType, m.Content, m.ContentEmbedding, m.ImportanceScore, m.IsActive, m.CreatedAt,
	)
	return err
}

// ListMemories returns active memories, optionally filtered by type.
func (d *DB) ListMemories(memType models.MemoryType) ([]models.Memory, error) {
	query := `SELECT memory_id, memory_type, content, content_embedding, importance_score, is_active, created_at
	           FROM memories WHERE is_active = 1`
	args := []interface{}{}
	if memType != "" {
		query += ` AND memory_type = ?`
		args = append(args, string(memType))
	}
	query += ` ORDER BY created_at DESC`
	rows, err := d.conn.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Memory
	for rows.Next() {
		var m models.Memory
		if err := rows.Scan(&m.MemoryID, &m.MemoryType, &m.Content, &m.ContentEmbedding, &m.ImportanceScore, &m.IsActive, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SearchMemoriesByKeyword performs a simple LIKE search on memory content.
func (d *DB) SearchMemoriesByKeyword(keyword string, limit int) ([]models.Memory, error) {
	rows, err := d.conn.Query(
		`SELECT memory_id, memory_type, content, content_embedding, importance_score, is_active, created_at
		 FROM memories WHERE is_active = 1 AND content LIKE ? ORDER BY importance_score DESC LIMIT ?`,
		"%"+keyword+"%", limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Memory
	for rows.Next() {
		var m models.Memory
		if err := rows.Scan(&m.MemoryID, &m.MemoryType, &m.Content, &m.ContentEmbedding, &m.ImportanceScore, &m.IsActive, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeactivateMemory marks a memory as inactive.
func (d *DB) DeactivateMemory(memoryID string) error {
	_, err := d.conn.Exec(`UPDATE memories SET is_active = 0 WHERE memory_id = ?`, memoryID)
	return err
}

// DeleteMemory removes a memory entry.
func (d *DB) DeleteMemory(memoryID string) error {
	_, err := d.conn.Exec(`DELETE FROM memories WHERE memory_id = ?`, memoryID)
	return err
}

// UpdateMemoryEmbedding updates the embedding vector for a memory.
func (d *DB) UpdateMemoryEmbedding(memoryID string, embedding []byte) error {
	_, err := d.conn.Exec(`UPDATE memories SET content_embedding = ? WHERE memory_id = ?`, embedding, memoryID)
	return err
}

// ---- Installed Packages (dependency tracking) ----

// InsertInstalledPackage records a successfully installed package.
func (d *DB) InsertInstalledPackage(pkgType, pkgName string) error {
	_, err := d.conn.Exec(
		`INSERT OR IGNORE INTO installed_packages (pkg_type, pkg_name) VALUES (?, ?)`,
		pkgType, strings.ToLower(strings.TrimSpace(pkgName)),
	)
	return err
}

// IsPackageInstalled checks if a package has been recorded as installed.
func (d *DB) IsPackageInstalled(pkgType, pkgName string) (bool, error) {
	var count int
	err := d.conn.QueryRow(
		`SELECT COUNT(*) FROM installed_packages WHERE pkg_type = ? AND pkg_name = ?`,
		pkgType, strings.ToLower(strings.TrimSpace(pkgName)),
	).Scan(&count)
	return count > 0, err
}

// ListInstalledPackages returns all installed package names with their type prefix.
func (d *DB) ListInstalledPackages() ([]string, error) {
	rows, err := d.conn.Query(`SELECT pkg_type, pkg_name FROM installed_packages ORDER BY installed_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var pkgType, pkgName string
		if err := rows.Scan(&pkgType, &pkgName); err != nil {
			return nil, err
		}
		out = append(out, pkgType+":"+pkgName)
	}
	return out, rows.Err()
}

// DeleteInstalledPackage removes a package record (for uninstall tracking).
func (d *DB) DeleteInstalledPackage(pkgType, pkgName string) error {
	_, err := d.conn.Exec(
		`DELETE FROM installed_packages WHERE pkg_type = ? AND pkg_name = ?`,
		pkgType, strings.ToLower(strings.TrimSpace(pkgName)),
	)
	return err
}
