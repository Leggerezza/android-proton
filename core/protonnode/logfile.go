// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Rotating on-disk log, modelled on Minecraft's server log: the active file
// grows to maxLogBytes, is then gzipped into a timestamped archive and a fresh
// file starts. Archives are pruned to keepLogs of them.
const (
	maxLogBytes = 1 << 20 // 1 MiB
	keepLogs    = 12
)

type fileSink struct {
	mu   sync.Mutex
	dir  string
	file *os.File
	size int64
}

func newFileSink(dir string) *fileSink {
	_ = os.MkdirAll(dir, 0o750)
	return &fileSink{dir: dir}
}

func (s *fileSink) path() string { return filepath.Join(s.dir, "node.log") }

func (s *fileSink) write(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		f, err := os.OpenFile(s.path(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
		if err != nil {
			return
		}
		s.file = f
		if st, err := f.Stat(); err == nil {
			s.size = st.Size()
		}
	}
	n, err := s.file.WriteString(line + "\n")
	if err != nil {
		return
	}
	s.size += int64(n)
	if s.size >= maxLogBytes {
		s.rotateLocked()
	}
}

func (s *fileSink) rotateLocked() {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	src, err := os.Open(s.path())
	if err != nil {
		s.size = 0
		return
	}
	defer src.Close()
	name := fmt.Sprintf("node-%s.log.gz", time.Now().Format("20060102-150405"))
	dst, err := os.Create(filepath.Join(s.dir, name))
	if err != nil {
		s.size = 0
		return
	}
	zw := gzip.NewWriter(dst)
	_, _ = io.Copy(zw, src)
	_ = zw.Close()
	_ = dst.Close()
	_ = os.Remove(s.path())
	s.size = 0
	s.pruneLocked()
}

func (s *fileSink) pruneLocked() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	var archives []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "node-") && strings.HasSuffix(e.Name(), ".log.gz") {
			archives = append(archives, e.Name())
		}
	}
	sort.Strings(archives)
	for len(archives) > keepLogs {
		_ = os.Remove(filepath.Join(s.dir, archives[0]))
		archives = archives[1:]
	}
}

// clear truncates the active log. Archives are kept: they are the history the
// user asked us not to lose.
func (s *fileSink) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != nil {
		_ = s.file.Truncate(0)
		_, _ = s.file.Seek(0, 0)
	}
	s.size = 0
}

// files lists the log directory for the UI (active first, then archives).
func (s *fileSink) files() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "node") {
			out = append(out, filepath.Join(s.dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// SetLogDir starts writing the protocol log to dir (called once from the app).
func SetLogDir(dir string) error {
	if eng == nil {
		return errNotInitialized
	}
	if strings.TrimSpace(dir) == "" {
		return errNotInitialized
	}
	s := newFileSink(dir)
	eng.log.mu.Lock()
	eng.log.sink = s
	eng.log.mu.Unlock()
	eng.logfOrNil("logs: writing to %s", dir)
	return nil
}

// LogFiles lists the on-disk log files (active first).
func LogFiles() string {
	if eng == nil || eng.log == nil || eng.log.sink == nil {
		return ""
	}
	return strings.Join(eng.log.sink.files(), "\n")
}

// ClearLogs empties the in-memory ring and the active file.
func ClearLogs() error {
	if eng == nil {
		return errNotInitialized
	}
	if eng.log != nil {
		eng.log.mu.Lock()
		eng.log.buf = eng.log.buf[:0]
		eng.log.next = 0
		eng.log.full = false
		sink := eng.log.sink
		eng.log.mu.Unlock()
		if sink != nil {
			sink.clear()
		}
	}
	eng.logfOrNil("logs: recent entries cleared")
	return nil
}
