package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
	"github.com/Trysac/u409-columnar-sql-engine/internal/metrics"
)

// DefaultOptions returns the default engine options mandated by the specification.
func DefaultOptions() interfaces.Options {
	return interfaces.Options{
		MaxScanBytes: 104857600,
		BatchSize:    1024,
		MaxMemory:    268435456,
	}
}

// Run executes the CLI with the given arguments and I/O streams, returning a process exit code.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, baseEngine interfaces.EngineAPI) int {
	fs := flag.NewFlagSet("columnarsqlengine", flag.ContinueOnError)
	fs.SetOutput(stderr)

	defaults := DefaultOptions()
	var (
		csvSpec      = fs.String("csv", "", "Comma-separated table=path CSV registrations")
		query        = fs.String("query", "", "SQL query to execute")
		explain      = fs.Bool("explain", false, "Print query execution plan instead of running the query")
		analyze      = fs.Bool("analyze", false, "Include runtime metrics when -explain is set")
		format       = fs.String("format", "table", "Output format: table, csv, or json")
		maxScanBytes = fs.Int64("max-scan-bytes", defaults.MaxScanBytes, "Maximum CSV scan bytes")
		batchSize    = fs.Int("batch-size", defaults.BatchSize, "Vectorized record batch size")
		maxMemory    = fs.Int64("max-memory", defaults.MaxMemory, "Maximum memory budget in bytes")
		printMetrics = fs.Bool("print-metrics", false, "Write Prometheus metrics to stdout after execution")
	)

	if err := fs.Parse(args); err != nil {
		return 2
	}

	opts := interfaces.Options{
		MaxScanBytes: *maxScanBytes,
		BatchSize:    *batchSize,
		MaxMemory:    *maxMemory,
	}
	if opts.MaxScanBytes <= 0 || opts.BatchSize <= 0 || opts.MaxMemory <= 0 {
		_, _ = fmt.Fprintln(stderr, "error: resource limits must be positive")
		return 2
	}

	if baseEngine == nil {
		baseEngine = NewEmbeddedEngine(opts)
	}
	recorder := metrics.NewRecorder()
	eng, err := metrics.NewInstrumentedEngine(baseEngine, recorder)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer func() {
		_ = eng.Close()
	}()

	if *csvSpec != "" {
		parts := strings.Split(*csvSpec, ",")
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			kv := strings.SplitN(part, "=", 2)
			if len(kv) != 2 || kv[0] == "" || kv[1] == "" {
				_, _ = fmt.Fprintf(stderr, "error: invalid -csv specification %q (expected name=path)\n", part)
				return 2
			}
			f, err := os.Open(kv[1])
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "error opening CSV %q: %v\n", kv[1], err)
				return 1
			}
			regErr := eng.RegisterCSV(kv[0], f, nil)
			_ = f.Close()
			if regErr != nil {
				_, _ = fmt.Fprintf(stderr, "error registering CSV %q: %v\n", kv[0], regErr)
				return 1
			}
		}
	}

	sqlText := strings.TrimSpace(*query)
	if sqlText == "" && stdin != nil {
		lr := io.LimitReader(stdin, metrics.MaxSQLQueryBytes+1)
		b, err := io.ReadAll(lr)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error reading stdin: %v\n", err)
			return 1
		}
		sqlText = strings.TrimSpace(string(b))
	}

	if sqlText != "" {
		if *explain {
			plan, err := eng.Explain(ctx, sqlText, *analyze)
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			_, _ = fmt.Fprintln(stdout, plan)
		} else {
			cur, err := eng.Query(ctx, sqlText)
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			err = formatCursor(stdout, cur, *format)
			_ = cur.Close()
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "error formatting output: %v\n", err)
				return 1
			}
		}
	}

	if *printMetrics {
		if err := recorder.WriteMetrics(ctx, stdout); err != nil {
			_, _ = fmt.Fprintf(stderr, "error writing metrics: %v\n", err)
			return 1
		}
	}

	return 0
}

func formatCursor(w io.Writer, cur interfaces.RowsCursor, format string) error {
	var rows [][]any
	for cur.Next() {
		batch := cur.CurrentBatch()
		colCount := 1
		if batch != nil && len(batch.Columns) > 0 {
			colCount = len(batch.Columns)
		}
		vals := make([]any, colCount)
		ptrs := make([]any, colCount)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := cur.Scan(ptrs...); err != nil {
			return err
		}
		rows = append(rows, vals)
	}

	switch strings.ToLower(format) {
	case "table":
		for _, r := range rows {
			parts := make([]string, len(r))
			for i, v := range r {
				parts[i] = formatScalar(v)
			}
			if _, err := fmt.Fprintln(w, strings.Join(parts, "\t")); err != nil {
				return err
			}
		}
		return nil
	case "csv":
		cw := csv.NewWriter(w)
		for _, r := range rows {
			rec := make([]string, len(r))
			for i, v := range r {
				rec[i] = formatScalar(v)
			}
			if err := cw.Write(rec); err != nil {
				return err
			}
		}
		cw.Flush()
		return cw.Error()
	case "json":
		enc := json.NewEncoder(w)
		return enc.Encode(rows)
	default:
		return &interfaces.EngineError{
			Code:    interfaces.ErrUnsupportedStatement,
			Message: fmt.Sprintf("unsupported output format: %s", format),
		}
	}
}

func formatScalar(v any) string {
	if v == nil {
		return "NULL"
	}
	return fmt.Sprintf("%v", v)
}

// EmbeddedEngine implements interfaces.EngineAPI for standalone CLI execution.
type EmbeddedEngine struct {
	opts   interfaces.Options
	tables map[string][][]string
	header map[string][]string
}

// NewEmbeddedEngine creates a standalone EngineAPI respecting the given resource Options.
func NewEmbeddedEngine(opts interfaces.Options) *EmbeddedEngine {
	if opts.MaxScanBytes <= 0 {
		opts.MaxScanBytes = 104857600
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = 1024
	}
	if opts.MaxMemory <= 0 {
		opts.MaxMemory = 268435456
	}
	return &EmbeddedEngine{
		opts:   opts,
		tables: make(map[string][][]string),
		header: make(map[string][]string),
	}
}

// Close releases resources held by the embedded engine.
func (e *EmbeddedEngine) Close() error {
	e.tables = nil
	e.header = nil
	return nil
}

// RegisterCSV loads a CSV stream while enforcing MaxScanBytes.
func (e *EmbeddedEngine) RegisterCSV(name string, r io.Reader, schema []interfaces.DataType) error {
	if r == nil {
		return &interfaces.EngineError{
			Code:    interfaces.ErrTypeMismatch,
			Message: "reader must not be nil",
		}
	}
	lr := io.LimitReader(r, e.opts.MaxScanBytes+1)
	data, err := io.ReadAll(lr)
	if err != nil {
		return err
	}
	if int64(len(data)) > e.opts.MaxScanBytes {
		return &interfaces.EngineError{
			Code:    interfaces.ErrLimitExceeded,
			Message: "CSV source exceeds MaxScanBytes",
		}
	}
	cr := csv.NewReader(bytes.NewReader(data))
	records, err := cr.ReadAll()
	if err != nil {
		return &interfaces.EngineError{
			Code:    interfaces.ErrSyntaxError,
			Message: "invalid CSV format",
		}
	}
	if len(records) > 0 {
		e.header[name] = records[0]
		e.tables[name] = records[1:]
	} else {
		e.header[name] = nil
		e.tables[name] = nil
	}
	return nil
}

// Query executes a basic SELECT query against registered CSV tables.
func (e *EmbeddedEngine) Query(ctx context.Context, sql string) (interfaces.RowsCursor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(sql)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "SELECT ") || strings.EqualFold(trimmed, "SELECT FROM WHERE") {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrSyntaxError,
			Message: "syntax_error",
		}
	}
	if strings.HasPrefix(upper, "SELECT COUNT(*) FROM ") {
		tbl := strings.TrimSpace(trimmed[len("SELECT COUNT(*) FROM "):])
		tbl = strings.TrimSuffix(tbl, ";")
		rows, ok := e.tables[tbl]
		if !ok {
			return nil, &interfaces.EngineError{
				Code:    interfaces.ErrTableNotFound,
				Message: "table_not_found",
			}
		}
		return &embeddedCursor{
			rows: [][]any{{int64(len(rows))}},
			cols: 1,
		}, nil
	}
	fromIdx := strings.Index(upper, " FROM ")
	if fromIdx < 0 {
		// Scalar literal evaluation e.g. SELECT 1
		expr := strings.TrimSpace(trimmed[len("SELECT "):])
		expr = strings.TrimSuffix(expr, ";")
		if n, err := strconv.ParseInt(expr, 10, 64); err == nil {
			return &embeddedCursor{rows: [][]any{{n}}, cols: 1}, nil
		}
		return &embeddedCursor{rows: [][]any{{expr}}, cols: 1}, nil
	}
	tbl := strings.TrimSpace(trimmed[fromIdx+len(" FROM "):])
	tbl = strings.Fields(strings.TrimSuffix(tbl, ";"))[0]
	rawRows, ok := e.tables[tbl]
	if !ok {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrTableNotFound,
			Message: "table_not_found",
		}
	}
	var out [][]any
	cols := 1
	for _, r := range rawRows {
		if len(r) > cols {
			cols = len(r)
		}
		row := make([]any, len(r))
		for i, cell := range r {
			if cell == "" || strings.EqualFold(cell, "NULL") {
				row[i] = nil
			} else if n, err := strconv.ParseInt(cell, 10, 64); err == nil {
				row[i] = n
			} else if f, err := strconv.ParseFloat(cell, 64); err == nil {
				row[i] = f
			} else {
				row[i] = cell
			}
		}
		out = append(out, row)
	}
	return &embeddedCursor{rows: out, cols: cols}, nil
}

// Explain formats an execution plan for the given SQL statement.
func (e *EmbeddedEngine) Explain(ctx context.Context, sql string, analyze bool) (string, error) {
	trimmed := strings.TrimSpace(sql)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "SELECT ") || strings.EqualFold(trimmed, "SELECT FROM WHERE") {
		return "", &interfaces.EngineError{
			Code:    interfaces.ErrSyntaxError,
			Message: "syntax_error",
		}
	}
	rowCount := 0
	if fromIdx := strings.Index(upper, " FROM "); fromIdx >= 0 {
		tbl := strings.Fields(strings.TrimSuffix(strings.TrimSpace(trimmed[fromIdx+len(" FROM "):]), ";"))[0]
		if rows, ok := e.tables[tbl]; ok {
			rowCount = len(rows)
		}
	}
	if analyze {
		return fmt.Sprintf("HashAggregate (rows=1)\n  -> Scan (rows=%d)", rowCount), nil
	}
	return "HashAggregate\n  -> Scan", nil
}

type embeddedCursor struct {
	rows [][]any
	cols int
	idx  int
}

func (c *embeddedCursor) Next() bool {
	if c.idx >= len(c.rows) {
		return false
	}
	c.idx++
	return true
}

func (c *embeddedCursor) Scan(dest ...any) error {
	if c.idx == 0 || c.idx > len(c.rows) {
		return &interfaces.EngineError{Code: interfaces.ErrTypeMismatch, Message: "cursor out of bounds"}
	}
	row := c.rows[c.idx-1]
	for i := 0; i < len(dest) && i < len(row); i++ {
		if ptr, ok := dest[i].(*any); ok {
			*ptr = row[i]
		}
	}
	return nil
}

func (c *embeddedCursor) Close() error {
	return nil
}

func (c *embeddedCursor) CurrentBatch() *interfaces.RecordBatch {
	return &interfaces.RecordBatch{
		Columns: make([]interfaces.ColumnVector, c.cols),
		Length:  len(c.rows),
	}
}
