package cancelpoint

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
)

// Cancellation ends the observation the first time a context check runs
// inside caller. With callee set, it fires only when callee is called
// directly by caller, so earlier reads under the same caller do not fire it.
// With after set, it stays inert until a context check runs inside after, so
// a later call of the same caller/callee pair is selected.
type Cancellation struct {
	context.Context
	caller, callee, after string
	armed, fired          atomic.Bool
}

func (c *Cancellation) Err() error {
	if c.fired.Load() {
		return context.Canceled
	}
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	var stack []string
	for {
		frame, more := frames.Next()
		stack = append(stack, frame.Function)
		if !more {
			break
		}
	}
	if c.after != "" && !c.armed.Load() {
		if slices.ContainsFunc(stack, func(function string) bool { return strings.HasSuffix(function, c.after) }) {
			c.armed.Store(true)
		}
		return c.Context.Err()
	}
	calleeSeen := c.callee == ""
	for _, function := range stack {
		if calleeSeen && strings.HasSuffix(function, c.caller) {
			c.fired.Store(true)
			return context.Canceled
		}
		if c.callee != "" {
			if calleeSeen {
				return c.Context.Err()
			}
			calleeSeen = strings.HasSuffix(function, c.callee)
		}
	}
	return c.Context.Err()
}

type Site struct {
	Caller string
	Callee string
	After  string
}

func At(parent context.Context, site Site) *Cancellation {
	return &Cancellation{Context: parent, caller: site.Caller, callee: site.Callee, after: site.After}
}

func (c *Cancellation) Fired() bool { return c.fired.Load() }
