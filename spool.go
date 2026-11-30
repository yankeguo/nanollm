package main

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
)

// spoolTempDir is package-owned so startup cleanup never scans the system temp
// directory. Tests replace it with an isolated directory before creating spool
// files. main cleans it before the async archive worker can own any files.
var spoolTempDir = filepath.Join(os.TempDir(), "nanollm-spool")

func createSpoolFile(pattern string) (*os.File, error) {
	if err := os.MkdirAll(spoolTempDir, 0o700); err != nil {
		return nil, err
	}
	return os.CreateTemp(spoolTempDir, pattern)
}

// cleanupSpoolDirectory removes stale files left by an unclean process exit.
// It is deliberately best-effort: a cleanup failure must not prevent startup,
// and one bad entry must not stop the remaining entries from being removed.
func cleanupSpoolDirectory() {
	entries, err := os.ReadDir(spoolTempDir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("WARN: spool cleanup read %q failed: %v", spoolTempDir, err)
		return
	}
	for _, entry := range entries {
		path := filepath.Join(spoolTempDir, entry.Name())
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("WARN: spool cleanup remove %q failed: %v", path, err)
		}
	}
}

func removeSpoolFile(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("WARN: spool remove %q failed: %v", path, err)
	}
}

// callLogSpool keeps small responses in memory and spills larger transcripts to
// a disposable file. Logging I/O failures are recorded but never fail the
// client copy; the slim index is marked s3_missing by the logger instead.
type callLogSpool struct {
	buf    bytes.Buffer
	max    int
	file   *os.File
	path   string
	size   int64
	err    error
	closed bool
}

func newCallLogSpool(max int) *callLogSpool {
	return &callLogSpool{max: max}
}

func (s *callLogSpool) Write(p []byte) (int, error) {
	n := len(p)
	s.size += int64(n)
	if n == 0 {
		return 0, nil
	}
	if s.err != nil {
		return n, nil
	}
	if s.file == nil && s.buf.Len()+n <= s.max {
		_, _ = s.buf.Write(p) // bytes.Buffer never returns an error.
		return n, nil
	}
	if s.file == nil {
		file, err := createSpoolFile("nanollm-call-log-*.json")
		if err != nil {
			s.err = err
			return n, nil
		}
		s.file = file
		s.path = file.Name()
		if _, err := s.file.Write(s.buf.Bytes()); err != nil {
			s.err = err
			return n, nil
		}
		s.buf.Reset()
	}
	if _, err := s.file.Write(p); err != nil {
		s.err = err
	}
	return n, nil
}

func (s *callLogSpool) Bytes() []byte {
	if s.file != nil {
		return nil
	}
	return s.buf.Bytes()
}

func (s *callLogSpool) finish() {
	if s.file != nil && !s.closed {
		if err := s.file.Close(); err != nil && s.err == nil {
			s.err = err
		}
		s.closed = true
	}
}

// release transfers ownership of the on-disk response to an asynchronous
// archive worker. The worker knows the path through CallRecord.ResponseFile;
// the request-side spool must no longer remove it.
func (s *callLogSpool) release() {
	s.finish()
	s.path = ""
}

func (s *callLogSpool) remove() {
	s.finish()
	removeSpoolFile(s.path)
}
