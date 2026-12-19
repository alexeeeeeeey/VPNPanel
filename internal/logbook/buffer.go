package logbook

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"time"
)

const maxLine = 1024

type Entry struct {
	At      int64  `json:"at"`
	Source  string `json:"source"`
	Message string `json:"message"`
}

// Only the most recent messages of this panel process are retained.
type Buffer struct {
	mu          sync.Mutex
	ring        [250]Entry
	next, count int
}

func (b *Buffer) Add(source, message string) {
	message = strings.TrimSpace(message)
	if message == "" {
		return
	}
	if len(message) > maxLine {
		message = message[:maxLine] + "…"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ring[b.next] = Entry{time.Now().UnixMilli(), source, strings.Clone(message)}
	b.next = (b.next + 1) % len(b.ring)
	b.count = min(b.count+1, len(b.ring))
}

func (b *Buffer) Entries() []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Entry, b.count)
	for i := range out {
		out[i] = b.ring[(b.next+len(b.ring)-1-i)%len(b.ring)]
	}
	return out
}

type lineWriter struct {
	buffer  *Buffer
	source  string
	pending []byte
}

func (b *Buffer) Writer(source string) io.Writer {
	return &lineWriter{buffer: b, source: source}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		line, rest, complete := bytes.Cut(p, []byte{'\n'})
		w.pending = append(w.pending, line[:min(len(line), maxLine+1-len(w.pending))]...)
		if complete {
			w.buffer.Add(w.source, string(w.pending))
			w.pending = w.pending[:0]
		}
		p = rest
	}
	return n, nil
}
