package simulator

import (
	"context"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// abiModuleName is the name of the host module laplace provides to the guest. The
// runtime in internal/toolchain/overlay imports it with //go:wasmimport, so the
// names, parameter types and result types of the functions must match on both
// sides.
const abiModuleName = "laplace"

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

// registerABI registers with r the host module "laplace" that implements the
// ABI. It is registered once per Simulator and is not bound to any world: on
// every call, a function takes the run's world that Run put in ctx and lets it
// answer.
func registerABI(ctx context.Context, r wazero.Runtime) error {
	b := r.NewHostModuleBuilder(abiModuleName)
	for _, f := range abiFuncs {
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
