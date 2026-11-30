package main

import (
	"bufio"
	"fmt"
	"io"
	"sync"
	"unicode/utf8"
)

// writeJSONString streams a raw SSE/NDJSON transcript as the same JSON string
// shape produced by json.Marshal(string(raw)), without holding the transcript
// in memory. Invalid UTF-8 bytes become U+FFFD, matching encoding/json.
func writeJSONString(dst io.Writer, src io.Reader) (int64, error) {
	counter := &jsonCountingWriter{writer: dst}
	out := bufio.NewWriter(counter)
	if err := out.WriteByte('"'); err != nil {
		return 0, err
	}
	in := bufio.NewReader(src)
	for {
		r, size, err := in.ReadRune()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		if err := writeJSONRune(out, r, size); err != nil {
			return 0, err
		}
	}
	if err := out.WriteByte('"'); err != nil {
		return 0, err
	}
	if err := out.Flush(); err != nil {
		return 0, err
	}
	return counter.n, nil
}

func writeJSONRune(out *bufio.Writer, r rune, _ int) error {
	// Invalid bytes arrive as RuneError; encoding/json emits the replacement
	// rune itself rather than a \ufffd escape.
	switch r {
	case '"', '\\':
		if err := out.WriteByte(byte('\\')); err != nil {
			return err
		}
		return out.WriteByte(byte(r))
	case '\b':
		_, err := out.WriteString(`\b`)
		return err
	case '\f':
		_, err := out.WriteString(`\f`)
		return err
	case '\n':
		_, err := out.WriteString(`\n`)
		return err
	case '\r':
		_, err := out.WriteString(`\r`)
		return err
	case '\t':
		_, err := out.WriteString(`\t`)
		return err
	case '<':
		_, err := out.WriteString(`\u003c`)
		return err
	case '>':
		_, err := out.WriteString(`\u003e`)
		return err
	case '&':
		_, err := out.WriteString(`\u0026`)
		return err
	case '\u2028':
		_, err := out.WriteString(`\u2028`)
		return err
	case '\u2029':
		_, err := out.WriteString(`\u2029`)
		return err
	}
	if r < 0x20 {
		_, err := fmt.Fprintf(out, `\u%04x`, r)
		return err
	}
	var encoded [utf8.UTFMax]byte
	n := utf8.EncodeRune(encoded[:], r)
	_, err := out.Write(encoded[:n])
	return err
}

func measureJSONString(src io.Reader) (int64, error) {
	return writeJSONString(io.Discard, src)
}

type jsonStringReadCloser struct {
	reader *io.PipeReader
	raw    io.ReadCloser
	done   chan struct{}
	once   sync.Once
	err    error
}

func newJSONStringReader(raw io.ReadCloser) io.ReadCloser {
	reader, writer := io.Pipe()
	r := &jsonStringReadCloser{reader: reader, raw: raw, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		_, err := writeJSONString(writer, raw)
		writer.CloseWithError(err)
	}()
	return r
}

func (r *jsonStringReadCloser) Read(p []byte) (int, error) {
	return r.reader.Read(p)
}

func (r *jsonStringReadCloser) Close() error {
	r.once.Do(func() {
		r.err = r.reader.CloseWithError(io.ErrClosedPipe)
		rawErr := r.raw.Close()
		<-r.done
		r.err = joinErrors(r.err, rawErr)
	})
	return r.err
}

func joinErrors(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

type jsonCountingWriter struct {
	writer io.Writer
	n      int64
}

func (w *jsonCountingWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	w.n += int64(n)
	return n, err
}
