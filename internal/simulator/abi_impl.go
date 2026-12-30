package simulator

import (
	"encoding/binary"
	"fmt"

	"github.com/tetratelabs/wazero/api"
)

const (
	i32 = api.ValueTypeI32
	i64 = api.ValueTypeI64
)

// abiFuncs lists the functions provided to the guest. To add to the ABI, add one
// here and write its translation function in this file.
var abiFuncs = []abiFunc{
	// sched_next_goroutine(runnableGoids *uint64, runnableLen uint32) uint64
	{
		name:    "sched_next_goroutine",
		params:  []api.ValueType{i32, i32},
		results: []api.ValueType{i64},
		call:    schedNextGoroutine,
	},
	// sched_next_preempt_call() uint32
	{
		name:    "sched_next_preempt_call",
		results: []api.ValueType{i32},
		call:    schedNextPreemptCall,
	},
}

// schedNextGoroutine translates sched_next_goroutine(runnableGoids *uint64, runnableLen uint32) uint64.
// It reads the goroutine IDs from the guest's memory and lets w.sched choose the
// next goroutine.
func schedNextGoroutine(w *simulatedWorld, m api.Module, stack []uint64) {
	runnableGoidsPtr, runnableLen := api.DecodeU32(stack[0]), api.DecodeU32(stack[1])
	runnableGoidsBytes, ok := m.Memory().Read(runnableGoidsPtr, runnableLen*8)
	if !ok {
		panic(fmt.Sprintf("sched_next_goroutine: %d goroutine IDs at %#x are out of memory", runnableLen, runnableGoidsPtr))
	}
	runnableGoids := make([]uint64, runnableLen)
	for i := range runnableGoids {
		runnableGoids[i] = binary.LittleEndian.Uint64(runnableGoidsBytes[i*8:])
	}
	stack[0] = w.sched.nextGoroutine(runnableGoids)
}

// schedNextPreemptCall translates sched_next_preempt_call() uint32. It lets
// w.sched decide at which entry to a function outside the standard library the
// next preemption happens.
func schedNextPreemptCall(w *simulatedWorld, m api.Module, stack []uint64) {
	stack[0] = api.EncodeU32(w.sched.nextPreemptCall())
}
