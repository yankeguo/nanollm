package main

import (
	"bytes"
	"os"
)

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
		file, err := os.CreateTemp("", "nanollm-call-log-*.json")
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
	if s.path != "" {
		_ = os.Remove(s.path)
	}
}
