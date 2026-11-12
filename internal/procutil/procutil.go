// Package procutil holds helpers for running external media tools.
package procutil

// BoundedOutput keeps at most the first 4096 bytes written to it, limiting memory used by
// diagnostics from untrusted media. Writes never fail.
type BoundedOutput struct{ Data []byte }

func (b *BoundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	b.Data = append(b.Data, p[:min(n, 4096-len(b.Data))]...)
	return n, nil
}
