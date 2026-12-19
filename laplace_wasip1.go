//go:build wasip1 && laplace

package laplace

import "unsafe"

//go:wasmimport laplace seed
func hostSeed() uint64

//go:wasmimport laplace restarted
func hostRestarted() uint32

//go:wasmimport laplace setup_complete
func hostSetupComplete()

//go:wasmimport laplace assert
func hostAssert(kind, cond uint32, msg unsafe.Pointer, msgLen uint32, details unsafe.Pointer, detailsLen uint32)

func enabled() bool   { return true }
func seed() uint64    { return hostSeed() }
func restarted() bool { return hostRestarted() != 0 }
func setupComplete()  { hostSetupComplete() }

func assert(kind int, cond bool, msg string, args []any) {
	c := uint32(0)
	if cond {
		c = 1
	}
	d := details(args)
	hostAssert(uint32(kind), c, unsafe.Pointer(unsafe.StringData(msg)), uint32(len(msg)), unsafe.Pointer(unsafe.StringData(d)), uint32(len(d)))
}
