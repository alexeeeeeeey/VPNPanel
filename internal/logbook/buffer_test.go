package logbook

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestRecentLines(t *testing.T) {
	var b Buffer
	w := b.Writer("Xray")
	for i := range 300 {
		fmt.Fprintln(w, i)
	}
	io.WriteString(w, strings.Repeat("x", 100000)+"\npart")
	io.WriteString(w, "ial\r\n")
	lines := b.Entries()
	if len(lines) != 250 || lines[0].Message != "partial" || lines[0].Source != "Xray" || lines[2].Message != "299" || len(lines[1].Message) > 1030 {
		t.Fatal("unexpected recent lines")
	}
}
