//go:build js

// The program of the web library, which a worker loads. It registers one function,
// bluepods(method, args), which returns a promise. It recovers no panic: the program ends,
// and the worker rejects what was waiting.

package main

import (
	"fmt"
	"syscall/js"
)

// method runs one call, on the arguments the page gave.
type method func(args js.Value) (any, error)

// methods holds what the program can do, by name.
var methods = map[string]method{}

func main() {
	js.Global().Set("bluepods", js.FuncOf(call))

	// The program stays to answer calls.
	select {}
}

// call is bluepods(method, args): it returns a promise of the answer.
func call(_ js.Value, args []js.Value) any {
	name, input := args[0].String(), args[1]

	var executor js.Func

	executor = js.FuncOf(func(_ js.Value, settle []js.Value) any {
		defer executor.Release()

		go run(name, input, settle[0], settle[1])

		return nil
	})

	return js.Global().Get("Promise").New(executor)
}

// run runs one call and settles its promise.
func run(name string, input, resolve, reject js.Value) {
	handle, known := methods[name]
	if !known {
		reject.Invoke(failure(fmt.Errorf("unknown method %q", name)))
		return
	}

	value, err := handle(input)
	if err != nil {
		reject.Invoke(failure(err))
		return
	}

	resolve.Invoke(value)
}

// failure is what a rejected call carries to the page.
func failure(err error) map[string]any {
	return map[string]any{"code": "internal", "message": err.Error(), "detail": nil}
}
