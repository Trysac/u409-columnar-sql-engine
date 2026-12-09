package metrics_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
	"github.com/Trysac/u409-columnar-sql-engine/internal/metrics"
)

type stubCursor struct {
	rows [][]any
	idx  int
}

func (s *stubCursor) Next() bool {
	if s.idx >= len(s.rows) {
		return false
	}
	s.idx++
	return true
}

func (s *stubCursor) Scan(dest ...any) error {
	row := s.rows[s.idx-1]
	for i := range dest {
		if ptr, ok := dest[i].(*any); ok {
			*ptr = row[i]
		}
	}
	return nil
}

func (s *stubCursor) Close() error {
	return nil
}

func (s *stubCursor) CurrentBatch() *interfaces.RecordBatch {
	return &interfaces.RecordBatch{Length: len(s.rows)}
}

type stubEngine struct {
	failRegister bool
	failQuery    bool
	failExplain  bool
}

func (s *stubEngine) Close() error {
	return nil
}

func (s *stubEngine) RegisterCSV(name string, r io.Reader, schema []interfaces.DataType) error {
	if s.failRegister {
		return &interfaces.EngineError{Code: interfaces.ErrLimitExceeded, Message: "limit_exceeded"}
	}
	return nil
}

func (s *stubEngine) Query(ctx context.Context, sql string) (interfaces.RowsCursor, error) {
	if s.failQuery {
		return nil, &interfaces.EngineError{Code: interfaces.ErrSyntaxError, Message: "syntax_error"}
	}
	return &stubCursor{rows: [][]any{{int64(1)}, {int64(2)}}}, nil
}

func (s *stubEngine) Explain(ctx context.Context, sql string, analyze bool) (string, error) {
	if s.failExplain {
		return "", &interfaces.EngineError{Code: interfaces.ErrSyntaxError, Message: "syntax_error"}
	}
	return "Scan rows=2 -> HashAggregate rows=1", nil
}

func TestInstrumentedEngineAndRecorder(t *testing.T) {
	if _, err := metrics.NewInstrumentedEngine(nil, nil); err == nil {
		t.Fatal("expected error when wrapping nil engine")
	}

	base := &stubEngine{}
	eng, err := metrics.NewInstrumentedEngine(base, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer func() {
		_ = eng.Close()
	}()

	if eng.Recorder().Registry() == nil {
		t.Fatal("expected non-nil exporter-kit registry")
	}

	// Register valid table
	if err := eng.RegisterCSV("t", strings.NewReader("id\n1\n2\n"), []interfaces.DataType{interfaces.TypeInt64}); err != nil {
		t.Fatalf("RegisterCSV failed: %v", err)
	}

	// Register invalid table name
	if err := eng.RegisterCSV("", strings.NewReader(""), nil); err == nil {
		t.Fatal("expected error for empty table name")
	}

	// Query and iterate rows
	cur, err := eng.Query(context.Background(), "SELECT id FROM t")
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	for cur.Next() {
		var v any
		if err := cur.Scan(&v); err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
	}
	if batch := cur.CurrentBatch(); batch == nil || batch.Length != 2 {
		t.Fatalf("unexpected batch: %+v", batch)
	}
	if err := cur.Close(); err != nil {
		t.Fatalf("Close cursor failed: %v", err)
	}

	// Explain
	plan, err := eng.Explain(context.Background(), "SELECT COUNT(*) FROM t", true)
	if err != nil || !strings.Contains(plan, "Scan") {
		t.Fatalf("Explain failed: plan=%q err=%v", plan, err)
	}

	// Oversized query checks
	bigSQL := strings.Repeat("A", metrics.MaxSQLQueryBytes+1)
	if _, err := eng.Query(context.Background(), bigSQL); err == nil {
		t.Fatal("expected query_too_large error on Query")
	}
	if _, err := eng.Explain(context.Background(), bigSQL, false); err == nil {
		t.Fatal("expected query_too_large error on Explain")
	}

	// Failing operations on underlying engine
	base.failRegister = true
	_ = eng.RegisterCSV("t2", strings.NewReader(""), nil)
	base.failQuery = true
	_, _ = eng.Query(context.Background(), "SELECT FROM WHERE")
	base.failExplain = true
	_, _ = eng.Explain(context.Background(), "SELECT FROM WHERE", false)

	snap := eng.Recorder().Snapshot()
	if snap.TablesRegisteredTotal != 1 {
		t.Fatalf("expected 1 registered table, got %d", snap.TablesRegisteredTotal)
	}
	if snap.RowsReturnedTotal != 2 {
		t.Fatalf("expected 2 rows returned, got %d", snap.RowsReturnedTotal)
	}
	if snap.BatchesReturnedTotal != 1 {
		t.Fatalf("expected 1 batch returned, got %d", snap.BatchesReturnedTotal)
	}
	if snap.QueriesTotal != 3 {
		t.Fatalf("expected 3 queries total, got %d", snap.QueriesTotal)
	}
	if snap.ExplainTotal != 3 {
		t.Fatalf("expected 3 explain calls, got %d", snap.ExplainTotal)
	}
	if snap.QueryErrorsTotal != 6 {
		t.Fatalf("expected 6 errors total, got %d", snap.QueryErrorsTotal)
	}

	// WriteMetrics validation
	if err := eng.Recorder().WriteMetrics(context.Background(), nil); err == nil {
		t.Fatal("expected error when writing to nil writer")
	}
	var buf bytes.Buffer
	if err := eng.Recorder().WriteMetrics(context.Background(), &buf); err != nil {
		t.Fatalf("WriteMetrics failed: %v", err)
	}
	output := buf.String()
	if !strings.Contains(output, "columnarsql_queries_total 3") {
		t.Fatalf("expected columnarsql_queries_total 3 in output:\n%s", output)
	}

	// HTTP Handler GET, HEAD, POST
	srv := httptest.NewServer(eng.Recorder().Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "columnarsql_rows_returned_total 2") {
		t.Fatalf("unexpected GET response: status=%d body=%s", resp.StatusCode, string(body))
	}

	headReq, _ := http.NewRequest(http.MethodHead, srv.URL, nil)
	headResp, err := http.DefaultClient.Do(headReq)
	if err != nil {
		t.Fatalf("HEAD failed: %v", err)
	}
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected HEAD status: %d", headResp.StatusCode)
	}

	postResp, err := http.Post(srv.URL, "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode == http.StatusOK {
		t.Fatalf("expected non-200 status for POST, got %d", postResp.StatusCode)
	}

	var engErr *interfaces.EngineError
	err = eng.Recorder().WriteMetrics(context.Background(), nil)
	if !errors.As(err, &engErr) {
		t.Fatalf("expected *interfaces.EngineError, got %T", err)
	}
}
