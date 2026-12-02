// Package logx provides structured logging with file output and rotation.
//
// Logs go to a file (for post-hoc troubleshooting) and optionally to stderr
// (picked up by journald when running under systemd).
package logx

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Config struct {
	// Dir is the log directory; empty disables file output.
	Dir string
	// Level is one of debug/info/warn/error (default info).
	Level string
	// Console also writes to stderr; keep on under systemd so journald sees it.
	Console bool
	// MaxSizeMB rotates the active file once it exceeds this size (default 10).
	MaxSizeMB int
	// MaxFiles caps how many archived files to keep (0 keeps everything).
	MaxFiles int
	// JSON emits machine-readable lines instead of text.
	JSON bool
}

const (
	logName       = "dishbot.log"
	archivePrefix = "dishbot-"
	archiveSuffix = ".log"
)

var (
	defaultLogger *slog.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	currentWriter *rotatingWriter
)

// Init configures the global logger. Safe to call once at startup.
func Init(cfg Config) error {
	level := parseLevel(cfg.Level)

	var writers []io.Writer
	if cfg.Console {
		writers = append(writers, os.Stderr)
	}
	if cfg.Dir != "" {
		if err := os.MkdirAll(cfg.Dir, 0o750); err != nil {
			return fmt.Errorf("创建日志目录失败: %w", err)
		}
		maxBytes := int64(cfg.MaxSizeMB) * 1024 * 1024
		if maxBytes <= 0 {
			maxBytes = 10 * 1024 * 1024
		}
		w := &rotatingWriter{dir: cfg.Dir, maxBytes: maxBytes, maxFiles: cfg.MaxFiles}
		if err := w.open(); err != nil {
			return fmt.Errorf("打开日志文件失败: %w", err)
		}
		currentWriter = w
		writers = append(writers, w)
	}
	if len(writers) == 0 {
		writers = append(writers, os.Stderr)
	}

	out := io.MultiWriter(writers...)
	opts := &slog.HandlerOptions{Level: level}

	var h slog.Handler
	if cfg.JSON {
		h = slog.NewJSONHandler(out, opts)
	} else {
		h = slog.NewTextHandler(out, opts)
	}
	defaultLogger = slog.New(h)
	slog.SetDefault(defaultLogger)
	return nil
}

// Close flushes and closes the log file.
func Close() error {
	if currentWriter != nil {
		return currentWriter.Close()
	}
	return nil
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func L() *slog.Logger              { return defaultLogger }
func With(args ...any) *slog.Logger { return defaultLogger.With(args...) }

func Debug(msg string, args ...any) { defaultLogger.Debug(msg, args...) }
func Info(msg string, args ...any)  { defaultLogger.Info(msg, args...) }
func Warn(msg string, args ...any)  { defaultLogger.Warn(msg, args...) }
func Error(msg string, args ...any) { defaultLogger.Error(msg, args...) }

// rotatingWriter appends to dishbot.log and, once the file exceeds maxBytes,
// renames it to dishbot-YYYYMMDD-HHMMSS.log and starts a fresh one.
type rotatingWriter struct {
	mu       sync.Mutex
	dir      string
	maxBytes int64
	maxFiles int
	file     *os.File
	size     int64
}

// open attaches to the active log file, picking up its current size so a
// restart doesn't reset the rotation threshold.
func (w *rotatingWriter) open() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.openLocked()
}

func (w *rotatingWriter) openLocked() error {
	path := filepath.Join(w.dir, logName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	size := int64(0)
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	if w.file != nil {
		_ = w.file.Close()
	}
	w.file = f
	w.size = size
	return nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		return len(p), nil
	}
	// rotate before writing so a single record is never split across files
	if w.size+int64(len(p)) > w.maxBytes && w.size > 0 {
		if err := w.rotateLocked(); err != nil {
			// keep writing to the current file rather than dropping the line
			_, _ = fmt.Fprintf(os.Stderr, "日志切分失败: %v\n", err)
		}
	}

	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// rotateLocked archives the active file under a timestamped name.
func (w *rotatingWriter) rotateLocked() error {
	if w.file != nil {
		if err := w.file.Close(); err != nil {
			return err
		}
		w.file = nil
	}

	active := filepath.Join(w.dir, logName)
	archived := filepath.Join(w.dir,
		archivePrefix+time.Now().Format("20060102-150405")+archiveSuffix)

	// avoid clobbering an archive created within the same second
	for i := 1; fileExists(archived); i++ {
		archived = filepath.Join(w.dir,
			fmt.Sprintf("%s%s-%d%s", archivePrefix,
				time.Now().Format("20060102-150405"), i, archiveSuffix))
	}
	if err := os.Rename(active, archived); err != nil {
		// reopen so logging survives a failed rename
		_ = w.openLocked()
		return err
	}
	if err := w.openLocked(); err != nil {
		return err
	}

	go w.prune() // don't block the write path
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// prune keeps only the newest maxFiles archives.
func (w *rotatingWriter) prune() {
	if w.maxFiles <= 0 {
		return
	}
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	var archives []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == logName {
			continue
		}
		if strings.HasPrefix(name, archivePrefix) && strings.HasSuffix(name, archiveSuffix) {
			archives = append(archives, name)
		}
	}
	// names embed a sortable timestamp, so lexical order is chronological
	sort.Strings(archives)

	for i := 0; i < len(archives)-w.maxFiles; i++ {
		_ = os.Remove(filepath.Join(w.dir, archives[i]))
	}
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		err := w.file.Close()
		w.file = nil
		return err
	}
	return nil
}
