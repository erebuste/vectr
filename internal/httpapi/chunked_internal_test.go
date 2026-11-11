package httpapi

import (
	"runtime"
	"sync"
	"testing"
)

func TestKeyedMutexSerializesAndForgets(t *testing.T) {
	var k keyedMutex
	var wg sync.WaitGroup
	counts := map[string]int{} // guarded by k per key; -race catches overlap
	var mu sync.Mutex          // guards the map itself
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := []string{"a", "b"}[i%2]
			unlock := k.Lock(id)
			defer unlock()
			mu.Lock()
			n := counts[id]
			mu.Unlock()
			runtime.Gosched() // widen the window for an overlapping holder
			mu.Lock()
			counts[id] = n + 1 // lost update if two holders of id overlapped
			mu.Unlock()
		}()
	}
	wg.Wait()
	if counts["a"] != 25 || counts["b"] != 25 {
		t.Fatalf("counts %v", counts)
	}
	if len(k.m) != 0 {
		t.Fatalf("%d entries left in the map", len(k.m))
	}
}
