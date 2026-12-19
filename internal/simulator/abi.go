package simulator

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/tetratelabs/wazero/api"
)

// Configuration keys read by the runtime patch (laplace_config).
const (
	confPreempt  = 1
	confCallRate = 2
	confTrace    = 3
)

// callRate is the 1/n chance that a function call in call mode becomes an
// interleaving point.
const callRate = 8

// allocMean is the mean number of allocations between forced preemptions in
// call mode.
const allocMean = 50

// stopRun is the answer of sched_pick and yield that makes the runtime print
// its goroutines and end the run (laplaceStop).
const stopRun = ^uint32(0)

// instantiateABI defines the ABI between the test binary and the host: the
// "laplace" wasm module, whose functions answer from the execution in ctx.
// They are imported by the runtime, net and syscall changes under
// internal/toolchain/overlay and by the laplace API; names and signatures
// must match on both sides.
func (sim *Simulator) instantiateABI(ctx context.Context) error {
	b := sim.rt.NewHostModuleBuilder("laplace")
	fn := func(name string, f any) {
		b.NewFunctionBuilder().WithFunc(f).Export(name)
	}

	fn("config", func(ctx context.Context, key uint32) uint64 {
		switch key {
		case confPreempt:
			return uint64(sim.cfg.Preempt)
		case confCallRate:
			return callRate
		case confTrace:
			if sim.cfg.Trace {
				return 1
			}
		}
		return 0
	})

	// The functions called at every scheduling point are defined on the
	// stack directly: WithFunc calls through reflect, which took a tenth of
	// the time of runs with many goroutines.
	hot := func(name string, params, results []api.ValueType, f api.GoModuleFunc) {
		b.NewFunctionBuilder().WithGoModuleFunction(f, params, results).Export(name)
	}
	i32, i64 := api.ValueTypeI32, api.ValueTypeI64

	// sched_pick(goids *uint64, n uint32) uint32
	hot("sched_pick", []api.ValueType{i32, i32}, []api.ValueType{i32}, func(ctx context.Context, m api.Module, stack []uint64) {
		e := executionFrom(ctx)
		if e.stopping() {
			stack[0] = api.EncodeU32(stopRun)
			return
		}
		ptr, n := api.DecodeU32(stack[0]), api.DecodeU32(stack[1])
		buf, _ := m.Memory().Read(ptr, n*8)
		goids := make([]uint64, n)
		for i := range goids {
			goids[i] = binary.LittleEndian.Uint64(buf[i*8:])
		}
		k := e.sched.Pick(goids)
		e.decide("sched", "run g%d of %v", goids[k], goids)
		stack[0] = api.EncodeU32(uint32(k))
	})

	// yield(goid uint64) uint32
	hot("yield", []api.ValueType{i64}, []api.ValueType{i32}, func(ctx context.Context, m api.Module, stack []uint64) {
		e := executionFrom(ctx)
		goid := stack[0]
		switch {
		case e.stopping():
			stack[0] = api.EncodeU32(stopRun)
		case e.sched.Yield(goid):
			e.decide("yield", "g%d yields at a memory access", goid)
			stack[0] = 1
		default:
			stack[0] = 0
		}
	})

	// stopping() uint32
	hot("stopping", nil, []api.ValueType{i32}, func(ctx context.Context, m api.Module, stack []uint64) {
		stack[0] = 0
		if executionFrom(ctx).stopping() {
			stack[0] = 1
		}
	})

	// preempt_next(goid uint64) int32
	hot("preempt_next", []api.ValueType{i64}, []api.ValueType{i32}, func(ctx context.Context, m api.Module, stack []uint64) {
		e := executionFrom(ctx)
		if goid := stack[0]; goid != 0 {
			e.sched.Preempted(goid)
			e.decide("preempt", "g%d preempted", goid)
		}
		stack[0] = api.EncodeI32(int32(1 + e.yield.intn(2*allocMean)))
	})

	// where reports the source of the last yield, for the trace.
	fn("where", func(ctx context.Context, m api.Module, fp, fl, sp, sl, line uint32) {
		executionFrom(ctx).where(readString(m, fp, fl), readString(m, sp, sl), int(line))
	})

	fn("net_decide", func(ctx context.Context, m api.Module, ev int32, sp, sl, dp, dl uint32, n int32) int64 {
		e := executionFrom(ctx)
		act, delay := e.netDecide(int(ev), readString(m, sp, sl), readString(m, dp, dl), int(n))
		return int64(act)<<56 | delay
	})

	fn("fs_errno", func(ctx context.Context) uint32 { return executionFrom(ctx).fs.takeErrno() })

	// API (laplace.go)

	fn("seed", func(ctx context.Context) uint64 { return executionFrom(ctx).seed })

	fn("restarted", func(ctx context.Context) uint32 {
		if executionFrom(ctx).restarted {
			return 1
		}
		return 0
	})

	fn("setup_complete", func(ctx context.Context) {
		e := executionFrom(ctx)
		if !e.setupDone {
			e.setupDone = true
			e.event("setup", "setup complete; faults enabled")
		}
	})

	fn("assert", func(ctx context.Context, m api.Module, kind, cond, mp, ml, dp, dl uint32) {
		e := executionFrom(ctx)
		msg := readString(m, mp, ml)
		k := [...]string{"sometimes", "reachable"}[kind]
		a, ok := e.asserts[k+"\x00"+msg]
		if !ok {
			a = &Assert{Kind: k, Message: msg}
			e.asserts[k+"\x00"+msg] = a
		}
		a.Hits++
		if cond != 0 {
			a.Trues++
		}
		if details := readString(m, dp, dl); details != "" {
			e.event("assert", fmt.Sprintf("%s %q %s", k, msg, details))
		}
	})

	_, err := b.Instantiate(ctx)
	return err
}
