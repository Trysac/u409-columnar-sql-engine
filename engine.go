package columnarsqlengine

import (
	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
	"github.com/Trysac/u409-columnar-sql-engine/internal/engine"
)

// Engine is an embeddable SQL engine over registered CSV tables. It is safe for concurrent
// queries; Close releases its tables.
type Engine = engine.Engine

// Options configure the engine limits; zero or negative fields take their defaults.
type Options = interfaces.Options

// DataType identifies the type of a CSV column passed to [Engine.RegisterCSV].
type DataType = interfaces.DataType

// Rows iterates over the result of [Engine.Query].
type Rows = interfaces.RowsCursor

// Column types accepted by [Engine.RegisterCSV].
const (
	TypeInt64   = interfaces.TypeInt64
	TypeFloat64 = interfaces.TypeFloat64
	TypeDecimal = interfaces.TypeDecimal
	TypeVarChar = interfaces.TypeVarChar
	TypeDate    = interfaces.TypeDate
	TypeBool    = interfaces.TypeBool
)

// Open returns an engine configured with opts.
func Open(opts Options) *Engine { return engine.Open(opts) }

// New returns an engine with default options.
func New() *Engine { return engine.New() }
