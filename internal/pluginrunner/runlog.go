package pluginrunner

import (
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

const (
	runLogName = "plugin.log"
	// runLogMaxBytes caps one log file. With the one rotated file kept
	// beside it, a plugin uses at most twice this much disk for its output.
	runLogMaxBytes int64 = 10 << 20
)

// runLog receives a sidecar's stdout and stderr and appends them to
// plugin.log in its work directory. When the file would grow past maxBytes
// it becomes plugin.log.1, replacing the previous one, and a new file
// starts. A plugin that writes without end therefore cannot fill the disk the
// core needs.
//
// Write never fails. When the file cannot be written, output is dropped
// until rotation succeeds, so a log problem never stops the plugin through a
// broken pipe and never reaches the core.
type runLog struct {
	mu       sync.Mutex
	pluginID string
	path     string
	maxBytes int64
	file     *os.File
	size     int64
	failed   bool
	closed   bool
	// tail keeps the newest output in memory for the run report, so a
	// failure can be diagnosed from the admin UI.
	tail []byte
}

// runLogTailBytes is how much output a finished run reports to the CMS.
const runLogTailBytes = 16 << 10

func openRunLog(pluginID string, dir string, maxBytes int64) (*runLog, error) {
	path := filepath.Join(dir, runLogName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &runLog{pluginID: pluginID, path: path, maxBytes: maxBytes, file: file, size: info.Size()}, nil
}

func (l *runLog) Write(p []byte) (int, error) {
	written := len(p)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return written, nil
	}
	l.tail = append(l.tail, p...)
	if len(l.tail) > runLogTailBytes {
		l.tail = append(l.tail[:0], l.tail[len(l.tail)-runLogTailBytes:]...)
	}

	// A single write larger than a whole file keeps only its newest bytes.
	if int64(len(p)) > l.maxBytes {
		p = p[int64(len(p))-l.maxBytes:]
	}
	if l.file == nil || l.size+int64(len(p)) > l.maxBytes {
		l.rotate()
	}
	if l.file == nil {
		return written, nil
	}
	n, err := l.file.Write(p)
	l.size += int64(n)
	if err != nil {
		l.reportFailure("write", err)
	}
	return written, nil
}

// rotate moves the current file to plugin.log.1 and opens an empty one. The
// file is closed before the rename because Windows cannot rename an open file.
func (l *runLog) rotate() {
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	if err := os.Rename(l.path, l.path+".1"); err != nil && !os.IsNotExist(err) {
		l.reportFailure("rotate", err)
		return
	}
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		l.reportFailure("reopen", err)
		return
	}
	l.file = file
	l.size = 0
	l.failed = false
}

// reportFailure logs the first failure since the last good rotation, so a
// persistent disk problem does not flood the core log.
func (l *runLog) reportFailure(operation string, err error) {
	if l.failed {
		return
	}
	l.failed = true
	slog.Warn("Plugin plugin log unavailable; dropping its output", "plugin_id", l.pluginID, "operation", operation, "error", err)
}

func (l *runLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func (l *runLog) Tail() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.tail)
}
