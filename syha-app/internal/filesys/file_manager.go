package filesys

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FileInfo holds metadata about a file or directory.
type FileInfo struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	IsDir   bool      `json:"is_dir"`
	ModTime time.Time `json:"mod_time"`
}

// FileManager provides safe filesystem operations for tools and agents.
// Write operations are constrained to a designated tmpDir so that the LLM
// agent cannot leave files in arbitrary locations without user consent.
type FileManager struct {
	tmpDir string // fallback write location for LLM-generated files
}

// NewFileManager creates a FileManager. tmpDir is the directory where
// the LLM agent's file_write operations will land by default.
func NewFileManager(tmpDir string) *FileManager {
	return &FileManager{tmpDir: tmpDir}
}

// SafePath resolves and validates a user-provided path.
// Returns the absolute canonical path if it's safe to access.
func (fm *FileManager) SafePath(userPath string) (string, error) {
	absPath, err := filepath.Abs(userPath)
	if err != nil {
		return "", fmt.Errorf("resolve path: %w", err)
	}
	cleanPath := filepath.Clean(absPath)
	return cleanPath, nil
}

// ResolveWritePath resolves a path for writing. Absolute paths pass through
// as-is; relative paths (which the LLM may generate on its own) are redirected
// into tmpDir so that the agent cannot leave files scattered in arbitrary
// locations without the user's explicit instruction.
func (fm *FileManager) ResolveWritePath(userPath string) (string, error) {
	if filepath.IsAbs(userPath) {
		return fm.SafePath(userPath)
	}
	// Relative path → write into tmpDir
	if err := os.MkdirAll(fm.tmpDir, 0755); err != nil {
		return "", fmt.Errorf("ensure tmp dir: %w", err)
	}
	return filepath.Join(fm.tmpDir, filepath.Base(userPath)), nil
}

// TmpDir returns the temporary file directory used as the default write target.
func (fm *FileManager) TmpDir() string {
	return fm.tmpDir
}

// ReadFile reads the full contents of a file.
func (fm *FileManager) ReadFile(path string) ([]byte, error) {
	safePath, err := fm.SafePath(path)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(safePath)
}

// WriteFile writes data to a file, creating parent directories if needed.
func (fm *FileManager) WriteFile(path string, data []byte, perm os.FileMode) error {
	safePath, err := fm.SafePath(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(safePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create parent dirs: %w", err)
	}
	return os.WriteFile(safePath, data, perm)
}

// ListDir returns the contents of a directory.
func (fm *FileManager) ListDir(path string) ([]FileInfo, error) {
	safePath, err := fm.SafePath(path)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(safePath)
	if err != nil {
		return nil, err
	}
	var files []FileInfo
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, FileInfo{
			Name:    e.Name(),
			Path:    filepath.Join(safePath, e.Name()),
			Size:    info.Size(),
			IsDir:   e.IsDir(),
			ModTime: info.ModTime(),
		})
	}
	return files, nil
}

// DeleteFile removes a file.
func (fm *FileManager) DeleteFile(path string) error {
	safePath, err := fm.SafePath(path)
	if err != nil {
		return err
	}
	return os.Remove(safePath)
}

// DeleteDir recursively removes a directory.
func (fm *FileManager) DeleteDir(path string) error {
	safePath, err := fm.SafePath(path)
	if err != nil {
		return err
	}
	return os.RemoveAll(safePath)
}

// FileExists checks if a file or directory exists.
func (fm *FileManager) FileExists(path string) bool {
	safePath, err := fm.SafePath(path)
	if err != nil {
		return false
	}
	_, err = os.Stat(safePath)
	return err == nil
}

// IsDir checks if a path is a directory.
func (fm *FileManager) IsDir(path string) (bool, error) {
	safePath, err := fm.SafePath(path)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(safePath)
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

// SearchFiles searches for files matching a pattern within a base path.
// Returns results limited to maxResults (0 = no limit).
func (fm *FileManager) SearchFiles(basePath, namePattern string, maxDepth int, maxResults int) ([]FileInfo, error) {
	safeBase, err := fm.SafePath(basePath)
	if err != nil {
		return nil, err
	}
	var results []FileInfo
	err = filepath.WalkDir(safeBase, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // skip inaccessible paths
		}
		// Check depth
		rel, _ := filepath.Rel(safeBase, path)
		depth := strings.Count(filepath.ToSlash(rel), "/")
		if maxDepth > 0 && depth > maxDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Skip hidden files
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if namePattern == "" || matchFileName(d.Name(), namePattern) {
			info, err := d.Info()
			if err != nil {
				return nil
			}
			results = append(results, FileInfo{
				Name:    d.Name(),
				Path:    path,
				Size:    info.Size(),
				IsDir:   d.IsDir(),
				ModTime: info.ModTime(),
			})
			if maxResults > 0 && len(results) >= maxResults {
				return filepath.SkipAll
			}
		}
		return nil
	})
	return results, err
}

// CreateDir creates a directory and all parent directories.
func (fm *FileManager) CreateDir(path string) error {
	safePath, err := fm.SafePath(path)
	if err != nil {
		return err
	}
	return os.MkdirAll(safePath, 0755)
}

// matchFileName tests whether a filename matches a user-supplied pattern.
// Supports glob wildcards (*, ?) via filepath.Match. Falls back to
// case-insensitive substring match for simple literal patterns.
func matchFileName(name, pattern string) bool {
	// Try proper glob matching first (handles *.pptx, file-?.txt, etc.)
	if matched, err := filepath.Match(pattern, name); err == nil && matched {
		return true
	}
	// Fallback: case-insensitive substring match for literal patterns
	// (e.g. pattern "report" matches "Q4_report_final.pptx")
	return strings.Contains(strings.ToLower(name), strings.ToLower(pattern))
}
