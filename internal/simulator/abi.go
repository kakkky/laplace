// Adapter: registers the laplace ABI (the host module "laplace") with wazero, and translates
// calls to the ABI from the wasm into calls to the parts of the simulated world.

package simulator

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	i32 = api.ValueTypeI32
	i64 = api.ValueTypeI64
)

// abiModuleName is the name of the host module laplace provides to the guest. The
// runtime in internal/toolchain/overlay imports it with //go:wasmimport, so the
// names, parameter types and result types of the functions must match on both
// sides.
const abiModuleName = "laplace"

// stopGoid is what sched_next_goroutine returns instead of a goroutine ID to tell the guest to
// stop. Goroutine IDs start at 1, so it is never the ID of a goroutine.
const stopGoid = 0

// abiFunc is one function of the host module "laplace" (the laplace ABI).
type abiFunc struct {
	name    string
	params  []api.ValueType
	results []api.ValueType
	// call translates between the guest and the world. It reads the arguments
	// from stack and the guest's memory (m) into Go values, lets a part of the
	// run's world answer, and writes the results to stack. The part makes the
	// decision; call only translates.
	call func(w *simulatedWorld, m api.Module, stack []uint64)
}

// abi registers the laplace ABI with wazero.
type abi struct {
	funcs []abiFunc
}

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
	// watchdog_should_stop() uint32
	{
		name:    "watchdog_should_stop",
		results: []api.ValueType{i32},
		call:    watchdogShouldStop,
	},
}

func newABI() *abi {
	return &abi{funcs: abiFuncs}
}

// register registers with r the host module "laplace" that implements the ABI.
// It is registered once per runtime and is not bound to any world: on every
// call, a function takes the run's world that Run put in ctx and lets it answer.
func (a *abi) register(ctx context.Context, r wazero.Runtime) error {
	b := r.NewHostModuleBuilder(abiModuleName)
	for _, f := range a.funcs {
		// Some functions are called on every goroutine switch, so they read and
		// write the stack directly instead of going through reflection with
		// WithFunc.
		b.NewFunctionBuilder().
			WithGoModuleFunction(
				api.GoModuleFunc(
					func(ctx context.Context, m api.Module, stack []uint64) {
						f.call(worldFromContext(ctx), m, stack)
					},
				),
				f.params, f.results).
			Export(f.name)
	}
	_, err := b.Instantiate(ctx)
	return err
}

// schedNextGoroutine translates sched_next_goroutine(runnableGoids *uint64, runnableLen uint32) uint64.
// It reads the goroutine IDs from the guest's memory and lets w.sched choose the
// next goroutine. To stop the run, it returns stopGoid instead of choosing one.
func schedNextGoroutine(w *simulatedWorld, m api.Module, stack []uint64) {
	if w.shouldStop() {
		stack[0] = stopGoid
		return
	}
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

// watchdogShouldStop translates watchdog_should_stop() uint32. It returns 1 to stop the run and 0
// to go on. The guest asks it where it does not call sched_next_goroutine (when at most one
// goroutine is runnable).
func watchdogShouldStop(w *simulatedWorld, m api.Module, stack []uint64) {
	stack[0] = 0
	if w.shouldStop() {
		stack[0] = 1
	}
}
