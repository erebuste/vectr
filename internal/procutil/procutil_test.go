package procutil_test

import (
	"bytes"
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
