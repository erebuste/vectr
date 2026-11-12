//go:build !unix

package httpapi

import "math"

// freeBytes is unknown off unix; Vectr ships in a Linux container.
// ponytail: no free-space check here; add GetDiskFreeSpaceEx if Windows hosting ever matters.
func freeBytes(string) (int64, error) { return math.MaxInt64, nil }
