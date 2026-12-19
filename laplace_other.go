//go:build !(wasip1 && laplace)

package laplace

func enabled() bool                                      { return false }
func seed() uint64                                       { return 0 }
func restarted() bool                                    { return false }
func setupComplete()                                     {}
func assert(kind int, cond bool, msg string, args []any) {}
