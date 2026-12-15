package app

import (
	"testing"
	"time"
)

func TestO08ProcessRuntimeMetricsAreRealAndBounded(t *testing.T) {
	server := &Server{store: &runtimeCleanupStore{}}
	snapshot := server.collectRuntimeMetrics(time.Now())

	if snapshot.Process.Goroutines < 1 {
		t.Fatalf("goroutines=%d, want at least the current goroutine", snapshot.Process.Goroutines)
	}
	if snapshot.Process.HeapAllocBytes == 0 || snapshot.Process.HeapInuseBytes == 0 || snapshot.Process.SysBytes == 0 {
		t.Fatalf("process memory metrics are not real observations: %+v", snapshot.Process)
	}
	if snapshot.Process.HeapInuseBytes > snapshot.Process.SysBytes {
		t.Fatalf("heap in-use exceeds total runtime memory: %+v", snapshot.Process)
	}
}
