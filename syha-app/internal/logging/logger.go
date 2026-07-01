package logging

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

var (
	globalLogger *slog.Logger
)

// safeWriter wraps an io.Writer and silently drops any write errors.
// This is critical for Windows desktop (GUI/no-console) applications where
// os.Stdout may be a disconnected handle — a plain io.MultiWriter would
// abort the whole chain if the first writer fails, dropping log-file writes.
type safeWriter struct{ w io.Writer }

func (s *safeWriter) Write(p []byte) (int, error) {
	s.w.Write(p) //nolint:errcheck
	return len(p), nil
}

// logFileWriter returns an io.Writer that writes to the file at the given path.
// If the directory or file cannot be created it returns os.Stderr as a last resort.
func logFileWriter(logDir string) io.Writer {
	if err := os.MkdirAll(logDir, 0755); err != nil {
		return &safeWriter{os.Stderr}
	}
	f, err := os.OpenFile(filepath.Join(logDir, "syha.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return &safeWriter{os.Stderr}
	}
	return f
}

// InitLogger sets up the global slog logger that writes to a log file.
// On failure to open the primary log path, it falls back to ~/.syha/logs/,
// and always sets globalLogger so that L() never returns a bare default.
//
// IMPORTANT: os.Stdout is deliberately excluded because in a Wails desktop
// (Windows GUI) application stdout is disconnected, and io.MultiWriter
// would drop ALL writes when the first writer fails.
func InitLogger(logDir string) *slog.Logger {
	primaryWriter := logFileWriter(logDir)

	// If the primary path failed, try a fallback in the user's home directory.
	if _, isStdout := primaryWriter.(*safeWriter); isStdout && isStderrWriter(primaryWriter) {
		home, err := os.UserHomeDir()
		if err == nil {
			fallbackDir := filepath.Join(home, ".syha", "logs")
			f, fErr := os.OpenFile(filepath.Join(fallbackDir, "syha.log"),
				os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
			if fErr == nil {
				primaryWriter = f
			}
		}
	}

	globalLogger = slog.New(slog.NewJSONHandler(primaryWriter, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	return globalLogger
}

// isStderrWriter checks whether w wraps os.Stderr (used for fallback detection).
func isStderrWriter(w io.Writer) bool {
	sw, ok := w.(*safeWriter)
	return ok && sw.w == os.Stderr
}

// L returns the global structured logger.
func L() *slog.Logger {
	if globalLogger == nil {
		return slog.Default()
	}
	return globalLogger
}

// Close is a no-op kept for API compatibility.
func Close() {}
