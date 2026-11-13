package procutil_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/tagged/vectr/internal/procutil"
)

func TestBoundedOutputKeepsFirst4096Bytes(t *testing.T) {
	var b procutil.BoundedOutput
	for _, c := range []byte("ab") {
		if n, err := b.Write(bytes.Repeat([]byte{c}, 3000)); n != 3000 || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	want := append(bytes.Repeat([]byte("a"), 3000), bytes.Repeat([]byte("b"), 1096)...)
	if !bytes.Equal(b.Data, want) {
		t.Fatalf("kept %d bytes", len(b.Data))
	}
}

// Structured output (ffprobe JSON of a tiled image) can pass 4 KiB; Run must return all of it,
// and refuse rather than silently cut output that passes its stdout budget.
func TestRunKeepsLongStdoutAndRefusesOverflow(t *testing.T) {
	out, err := procutil.Run(context.Background(), "seq", "1", "2000") // 8893 bytes
	if err != nil || len(out) != 8893 {
		t.Fatalf("Run = %d bytes, %v", len(out), err)
	}
	old := procutil.StdoutLimit
	procutil.StdoutLimit = 1000
	defer func() { procutil.StdoutLimit = old }()
	if out, err := procutil.Run(context.Background(), "seq", "1", "2000"); err == nil {
		t.Fatalf("overflow not refused: %d bytes", len(out))
	}
}
