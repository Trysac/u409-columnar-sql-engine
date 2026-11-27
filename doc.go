// Package columnarsqlengine is an embeddable, dependency-free columnar SQL query engine in Go with
// vectorized batch execution, a rule-based optimizer, CSV tables and three-valued NULL logic.
//
// The public API is every exported identifier of this root package. Create an [Engine] with
// [New] or [Open], register CSV tables with [Engine.RegisterCSV] and run SELECT statements with
// [Engine.Query]. The engine reads only the readers it is given, keeps no global mutable state
// and reports invalid input through returned errors.
package columnarsqlengine
