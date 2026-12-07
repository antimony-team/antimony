package utils

import (
	"bytes"
	"strings"
	"sync"
)

// LineWriter calls OnLine with every complete line written to it, without the line break. Empty lines are skipped.
// Writes from several goroutines at once are safe, e.g. containerlab logging from its deploy workers.
type LineWriter struct {
	OnLine func(string)

	mutex   sync.Mutex
	pending []byte
}

func (w *LineWriter) Write(data []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	w.pending = append(w.pending, data...)
	for {
		end := bytes.IndexByte(w.pending, '\n')
		if end < 0 {
			break
		}

		if line := strings.TrimRight(string(w.pending[:end]), "\r"); line != "" {
			w.OnLine(line)
		}
		w.pending = w.pending[end+1:]
	}

	return len(data), nil
}
