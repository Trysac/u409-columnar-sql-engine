// Package metrics provides Prometheus metric instrumentation for the columnar SQL engine using exporter-kit.
package metrics

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	exporterkit "github.com/Trysac/u135-exporter-kit"
	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
)

// MaxSQLQueryBytes is the maximum SQL string length accepted by the instrumented engine.
const MaxSQLQueryBytes = 65536

// Snapshot holds a point-in-time view of engine operational metrics.
type Snapshot struct {
	QueriesTotal            uint64
	QueryErrorsTotal        uint64
	ExplainTotal            uint64
	TablesRegisteredTotal   uint64
	RowsReturnedTotal       uint64
	BatchesReturnedTotal    uint64
	LastQueryDurationMicros uint64
}

// Recorder tracks operational counters for an EngineAPI instance and exposes them via exporter-kit.
type Recorder struct {
	registry                *exporterkit.Registry
	queriesTotal            atomic.Uint64
	queryErrorsTotal        atomic.Uint64
	explainTotal            atomic.Uint64
	tablesRegisteredTotal   atomic.Uint64
	rowsReturnedTotal       atomic.Uint64
	batchesReturnedTotal    atomic.Uint64
	lastQueryDurationMicros atomic.Uint64
}

// NewRecorder creates a new Recorder backed by an exporter-kit Registry.
func NewRecorder() *Recorder {
	return &Recorder{
		registry: exporterkit.NewRegistry(exporterkit.Options{}),
	}
}

// Registry returns the underlying exporter-kit Registry.
func (r *Recorder) Registry() *exporterkit.Registry {
	return r.registry
}

// RecordQuery records the completion of a SQL query.
func (r *Recorder) RecordQuery(d time.Duration, err error) {
	r.queriesTotal.Add(1)
	r.lastQueryDurationMicros.Store(uint64(d.Microseconds()))
	if err != nil {
		r.queryErrorsTotal.Add(1)
	}
}

// RecordExplain records an EXPLAIN invocation.
func (r *Recorder) RecordExplain(err error) {
	r.explainTotal.Add(1)
	if err != nil {
		r.queryErrorsTotal.Add(1)
	}
}

// RecordTableRegistration records a RegisterCSV invocation.
func (r *Recorder) RecordTableRegistration(err error) {
	if err != nil {
		r.queryErrorsTotal.Add(1)
		return
	}
	r.tablesRegisteredTotal.Add(1)
}

// RecordRow increments the returned row count.
func (r *Recorder) RecordRow() {
	r.rowsReturnedTotal.Add(1)
}

// RecordBatch increments the returned batch count.
func (r *Recorder) RecordBatch() {
	r.batchesReturnedTotal.Add(1)
}

// Snapshot returns the current metric counters.
func (r *Recorder) Snapshot() Snapshot {
	return Snapshot{
		QueriesTotal:            r.queriesTotal.Load(),
		QueryErrorsTotal:        r.queryErrorsTotal.Load(),
		ExplainTotal:            r.explainTotal.Load(),
		TablesRegisteredTotal:   r.tablesRegisteredTotal.Load(),
		RowsReturnedTotal:       r.rowsReturnedTotal.Load(),
		BatchesReturnedTotal:    r.batchesReturnedTotal.Load(),
		LastQueryDurationMicros: r.lastQueryDurationMicros.Load(),
	}
}

// WriteMetrics writes both the exporter-kit registry families and engine metrics in Prometheus 0.0.4 text format.
func (r *Recorder) WriteMetrics(ctx context.Context, w io.Writer) error {
	if w == nil {
		return &interfaces.EngineError{
			Code:    interfaces.ErrTypeMismatch,
			Message: "metrics writer must not be nil",
		}
	}
	families, err := r.registry.Gather(ctx)
	if err != nil {
		return err
	}
	if err := exporterkit.WriteText(w, families); err != nil {
		return err
	}
	snap := r.Snapshot()
	_, err = fmt.Fprintf(
		w,
		"# HELP columnarsql_queries_total Total number of SQL queries executed.\n"+
			"# TYPE columnarsql_queries_total counter\n"+
			"columnarsql_queries_total %d\n"+
			"# HELP columnarsql_query_errors_total Total number of failed SQL operations.\n"+
			"# TYPE columnarsql_query_errors_total counter\n"+
			"columnarsql_query_errors_total %d\n"+
			"# HELP columnarsql_explain_total Total number of EXPLAIN queries executed.\n"+
			"# TYPE columnarsql_explain_total counter\n"+
			"columnarsql_explain_total %d\n"+
			"# HELP columnarsql_tables_registered_total Total number of CSV tables registered.\n"+
			"# TYPE columnarsql_tables_registered_total gauge\n"+
			"columnarsql_tables_registered_total %d\n"+
			"# HELP columnarsql_rows_returned_total Total number of rows iterated across queries.\n"+
			"# TYPE columnarsql_rows_returned_total counter\n"+
			"columnarsql_rows_returned_total %d\n"+
			"# HELP columnarsql_batches_returned_total Total number of record batches inspected.\n"+
			"# TYPE columnarsql_batches_returned_total counter\n"+
			"columnarsql_batches_returned_total %d\n"+
			"# HELP columnarsql_last_query_duration_microseconds Duration of the last query in microseconds.\n"+
			"# TYPE columnarsql_last_query_duration_microseconds gauge\n"+
			"columnarsql_last_query_duration_microseconds %d\n",
		snap.QueriesTotal,
		snap.QueryErrorsTotal,
		snap.ExplainTotal,
		snap.TablesRegisteredTotal,
		snap.RowsReturnedTotal,
		snap.BatchesReturnedTotal,
		snap.LastQueryDurationMicros,
	)
	return err
}

// Handler returns an http.Handler that serves the combined exporter-kit and engine metrics.
func (r *Recorder) Handler() http.Handler {
	baseHandler := r.registry.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			baseHandler.ServeHTTP(w, req)
			return
		}
		var buf bytes.Buffer
		if err := r.WriteMetrics(req.Context(), &buf); err != nil {
			http.Error(w, "failed to collect metrics", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if req.Method != http.MethodHead {
			_, _ = w.Write(buf.Bytes())
		}
	})
}

// InstrumentedEngine wraps an interfaces.EngineAPI and records operational metrics.
type InstrumentedEngine struct {
	inner    interfaces.EngineAPI
	recorder *Recorder
}

// NewInstrumentedEngine wraps the provided EngineAPI with metric recording.
func NewInstrumentedEngine(inner interfaces.EngineAPI, recorder *Recorder) (*InstrumentedEngine, error) {
	if inner == nil {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrTypeMismatch,
			Message: "underlying engine must not be nil",
		}
	}
	if recorder == nil {
		recorder = NewRecorder()
	}
	return &InstrumentedEngine{
		inner:    inner,
		recorder: recorder,
	}, nil
}

// Recorder returns the associated metric Recorder.
func (e *InstrumentedEngine) Recorder() *Recorder {
	return e.recorder
}

// Close closes the underlying engine.
func (e *InstrumentedEngine) Close() error {
	return e.inner.Close()
}

// RegisterCSV registers a CSV table and updates registration counters.
func (e *InstrumentedEngine) RegisterCSV(name string, r io.Reader, schema []interfaces.DataType) error {
	if name == "" || len(name) > 256 {
		err := &interfaces.EngineError{
			Code:    interfaces.ErrSyntaxError,
			Message: "invalid table name length",
		}
		e.recorder.RecordTableRegistration(err)
		return err
	}
	err := e.inner.RegisterCSV(name, r, schema)
	e.recorder.RecordTableRegistration(err)
	return err
}

// Query executes a SQL query and wraps the returned RowsCursor to count rows.
func (e *InstrumentedEngine) Query(ctx context.Context, sql string) (interfaces.RowsCursor, error) {
	if len(sql) > MaxSQLQueryBytes {
		err := &interfaces.EngineError{
			Code:    interfaces.ErrQueryTooLarge,
			Message: "SQL query exceeds maximum allowed size",
		}
		e.recorder.RecordQuery(0, err)
		return nil, err
	}
	start := time.Now()
	cur, err := e.inner.Query(ctx, sql)
	e.recorder.RecordQuery(time.Since(start), err)
	if err != nil {
		return nil, err
	}
	return &instrumentedCursor{
		inner:    cur,
		recorder: e.recorder,
	}, nil
}

// Explain executes an EXPLAIN or EXPLAIN ANALYZE operation and records metrics.
func (e *InstrumentedEngine) Explain(ctx context.Context, sql string, analyze bool) (string, error) {
	if len(sql) > MaxSQLQueryBytes {
		err := &interfaces.EngineError{
			Code:    interfaces.ErrQueryTooLarge,
			Message: "SQL query exceeds maximum allowed size",
		}
		e.recorder.RecordExplain(err)
		return "", err
	}
	plan, err := e.inner.Explain(ctx, sql, analyze)
	e.recorder.RecordExplain(err)
	return plan, err
}

type instrumentedCursor struct {
	inner    interfaces.RowsCursor
	recorder *Recorder
}

func (c *instrumentedCursor) Next() bool {
	hasNext := c.inner.Next()
	if hasNext {
		c.recorder.RecordRow()
	}
	return hasNext
}

func (c *instrumentedCursor) Scan(dest ...any) error {
	return c.inner.Scan(dest...)
}

func (c *instrumentedCursor) Close() error {
	return c.inner.Close()
}

func (c *instrumentedCursor) CurrentBatch() *interfaces.RecordBatch {
	batch := c.inner.CurrentBatch()
	if batch != nil {
		c.recorder.RecordBatch()
	}
	return batch
}
