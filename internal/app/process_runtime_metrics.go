package app

import "runtime"

type processRuntimeMetrics struct {
	HeapAllocBytes uint64 `json:"heap_alloc_bytes"`
	HeapInuseBytes uint64 `json:"heap_inuse_bytes"`
	SysBytes       uint64 `json:"sys_bytes"`
	Goroutines     int    `json:"goroutines"`
	CompletedGC    uint32 `json:"completed_gc"`
	LastGCUnixNano uint64 `json:"last_gc_unix_nano"`
}

func collectProcessRuntimeMetrics() processRuntimeMetrics {
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	return processRuntimeMetrics{
		HeapAllocBytes: memory.HeapAlloc,
		HeapInuseBytes: memory.HeapInuse,
		SysBytes:       memory.Sys,
		Goroutines:     runtime.NumGoroutine(),
		CompletedGC:    memory.NumGC,
		LastGCUnixNano: memory.LastGC,
	}
}
