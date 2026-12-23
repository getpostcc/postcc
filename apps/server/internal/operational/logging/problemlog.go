package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// A problem log keeps warnings and errors in a file of their own, beside the
// full log on standard output. A container's output is gone once the container
// is replaced, and someone looking for what went wrong should not have to read
// past every request to find it.

// ProblemLogEnv names the file. Unset or empty, no problem log is kept.
const ProblemLogEnv = "OPENPOST_ERROR_LOG_FILE"

// problemLogMaxBytes is where the file is set aside as <name>.1, replacing the
// one set aside before, so the two together stay under twice this size.
const problemLogMaxBytes = 5 << 20

// NewWithProblemLog is New with every record at warning level and above also
// appended to the file at path, in the same form and with the same redaction.
func NewWithProblemLog(output io.Writer, path, service, revision string) (*Logger, error) {
	file, err := openRotatingFile(path, problemLogMaxBytes)
	if err != nil {
		return nil, err
	}
	options := &slog.HandlerOptions{ReplaceAttr: replaceAttribute}
	handler := problemHandler{
		all:      slog.NewJSONHandler(output, options),
		problems: slog.NewJSONHandler(file, options),
	}
	return &Logger{logger: slog.New(handler).With(
		"service", strings.TrimSpace(service),
		"revision", normalizedRevision(revision),
	)}, nil
}

type problemHandler struct {
	all      slog.Handler
	problems slog.Handler
}

func (h problemHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.all.Enabled(ctx, level)
}

func (h problemHandler) Handle(ctx context.Context, record slog.Record) error {
	err := h.all.Handle(ctx, record)
	if record.Level >= slog.LevelWarn {
		// The file is a second copy: failing to write it must not fail the log.
		_ = h.problems.Handle(ctx, record.Clone())
	}
	return err
}

func (h problemHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return problemHandler{all: h.all.WithAttrs(attrs), problems: h.problems.WithAttrs(attrs)}
}

func (h problemHandler) WithGroup(name string) slog.Handler {
	return problemHandler{all: h.all.WithGroup(name), problems: h.problems.WithGroup(name)}
}

// rotatingFile appends to one file and sets it aside when it is full. Several
// processes may share the file (the web and the worker role): each line is one
// append, and a process notices when another has already set the file aside.
type rotatingFile struct {
	mu   sync.Mutex
	path string
	max  int64
	file *os.File
}

func openRotatingFile(path string, limit int64) (*rotatingFile, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	file, err := openAppend(path)
	if err != nil {
		return nil, err
	}
	return &rotatingFile{path: path, max: limit, file: file}, nil
}

func openAppend(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640) // #nosec G304 -- the operator names this file.
}

func (f *rotatingFile) Write(contents []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.makeRoom(int64(len(contents))); err != nil {
		return 0, err
	}
	return f.file.Write(contents)
}

func (f *rotatingFile) makeRoom(incoming int64) error {
	open, err := f.file.Stat()
	if err != nil {
		return err
	}
	current, err := os.Stat(f.path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// The name no longer leads to the open file when it was removed, or when
	// another process set it aside: then only the new file needs opening.
	moved := err != nil || !os.SameFile(open, current)
	if !moved {
		if open.Size() == 0 || open.Size()+incoming <= f.max {
			return nil
		}
		if err := os.Rename(f.path, f.path+".1"); err != nil {
			return err
		}
	}
	fresh, err := openAppend(f.path)
	if err != nil {
		return err
	}
	_ = f.file.Close()
	f.file = fresh
	return nil
}
