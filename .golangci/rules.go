//go:build ruleguard

// Rules for the ruleguard check of gocritic (`.golangci.yml`). The build tag keeps this file out of every build,
// and `tool` in `go.mod` keeps the `dsl` package it imports there (`go mod tidy` would drop it otherwise).
package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

// noInterfaceAssertion reports `var _ Interface = (*T)(nil)`, and the same with `&T{}`, `T{}`, `new(T)` or `T(nil)` on
// the right. The code that uses a type as an interface already fails to compile when the type stops satisfying it, so
// the assertion is a line to read and a second place to change. Where nothing uses the type as the interface (a method
// that a library finds by a type assertion at run time), a test asserts it at run time instead.
func noInterfaceAssertion(m dsl.Matcher) {
	const msg = "no compile-time interface assertion: the code that uses the type as the interface already fails to " +
		"compile, and a method found by a type assertion at run time is asserted in a test"

	m.Match(`var _ $_ = $x`).
		Where(m["x"].Node.Is(`CompositeLit`) ||
			m["x"].Text.Matches(`^(&|new\()`)).
		Report(msg)
	m.Match(`var _ $_ = $t(nil)`).
		Where(m["t"].Object.Is(`TypeName`)).
		Report(msg)
	m.Match(`var _ $_ = ($t)(nil)`).
		Report(msg)
}
