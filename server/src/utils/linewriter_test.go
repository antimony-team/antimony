package utils

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLineWriter_SendsEveryCompleteLine(t *testing.T) {
	var lines []string
	writer := &LineWriter{OnLine: func(line string) { lines = append(lines, line) }}

	_, _ = writer.Write([]byte("first\nsec"))
	_, _ = writer.Write([]byte("ond\r\n\nthird"))

	assert.Equal(t, []string{"first", "second"}, lines, "an unfinished line waits for its end")
}
