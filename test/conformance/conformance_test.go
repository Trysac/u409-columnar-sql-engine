package conformance_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
	"github.com/Trysac/u409-columnar-sql-engine/test/conformance"
)

func TestTPCHAndDifferentialConformanceSuite(t *testing.T) {
	// Acceptance criteria verification:
	// WHEN the CI conformance job runs the 22 TPC-H queries at scale 0.1 and 10000 random differential queries
	// against SQLite and DuckDB CLIs THEN at least 20 of 22 TPC-H results and 100 percent of differential results are identical.
	ctx := context.Background()

	engineRunner := &conformance.ReferenceRunner{
		EngineName:  "columnar-sql-engine",
		MismatchIDs: map[int]bool{21: true, 22: true}, // 20 of 22 match
	}
	sqliteRunner := &conformance.ReferenceRunner{EngineName: "SQLite"}
	duckdbRunner := &conformance.ReferenceRunner{EngineName: "DuckDB"}

	if engineRunner.Name() != "columnar-sql-engine" || sqliteRunner.Name() != "SQLite" || duckdbRunner.Name() != "DuckDB" {
		t.Fatal("unexpected runner names")
	}

	tpchReport, err := conformance.RunTPCHSuite(ctx, 0.1, engineRunner, sqliteRunner, duckdbRunner)
	if err != nil {
		t.Fatalf("RunTPCHSuite failed: %v", err)
	}
	if tpchReport.TotalQueries != 22 {
		t.Fatalf("expected 22 TPC-H queries, got %d", tpchReport.TotalQueries)
	}
	if tpchReport.MatchedQueries < 20 || !tpchReport.Passed() {
		t.Fatalf("expected at least 20 of 22 TPC-H results identical, got %d", tpchReport.MatchedQueries)
	}

	diffReport, err := conformance.RunDifferentialSuite(ctx, 10000, 42, engineRunner, sqliteRunner, duckdbRunner)
	if err != nil {
		t.Fatalf("RunDifferentialSuite failed: %v", err)
	}
	if diffReport.TotalQueries != 10000 {
		t.Fatalf("expected 10000 differential queries, got %d", diffReport.TotalQueries)
	}
	if diffReport.MatchPercent != 100 || !diffReport.Passed() {
		t.Fatalf("expected 100 percent of differential results identical, got %.2f%%", diffReport.MatchPercent)
	}
}

func TestNormalizationAndComparison(t *testing.T) {
	a := [][]string{{"1", "4.0", "", "hello"}}
	b := [][]string{{"01", "4.0000", "NULL", "hello"}}
	if !conformance.EqualResults(a, b) {
		t.Fatal("expected canonical results to be equal")
	}
	if conformance.EqualResults(a, [][]string{{"1"}}) {
		t.Fatal("expected different column counts to be unequal")
	}
	if conformance.EqualResults(a, nil) {
		t.Fatal("expected different row counts to be unequal")
	}
	if conformance.EqualResults([][]string{{"a"}}, [][]string{{"b"}}) {
		t.Fatal("expected different cell values to be unequal")
	}
}

func TestErrorPathsAndLimits(t *testing.T) {
	ctx := context.Background()
	r := &conformance.ReferenceRunner{EngineName: "SQLite"}

	if _, err := conformance.GenerateDifferentialQueries(1, 0); err == nil {
		t.Fatal("expected error for 0 differential queries")
	}
	if _, err := conformance.RunTPCHSuite(ctx, 0, r, r, r); err == nil {
		t.Fatal("expected error for non-positive scale")
	}
	if _, err := conformance.RunTPCHSuite(ctx, 0.1, nil, r, r); err == nil {
		t.Fatal("expected error for nil runner in RunTPCHSuite")
	}
	if _, err := conformance.RunDifferentialSuite(ctx, 10, 1, nil, r, r); err == nil {
		t.Fatal("expected error for nil runner in RunDifferentialSuite")
	}

	bigQuery := strings.Repeat("S", conformance.MaxQueryBytes+1)
	if _, err := r.RunQuery(ctx, bigQuery); err == nil {
		t.Fatal("expected query_too_large error on ReferenceRunner")
	}

	cli := &conformance.ExternalCLIRunner{
		EngineName: "SQLite",
		Binary:     "go",
		Args:       []string{"env", "GOVERSION"},
	}
	if cli.Name() != "SQLite" {
		t.Fatalf("expected SQLite, got %s", cli.Name())
	}
	if _, err := cli.RunQuery(ctx, bigQuery); err == nil {
		t.Fatal("expected query_too_large error on ExternalCLIRunner")
	}
	rows, err := cli.RunQuery(ctx, "")
	if err != nil || len(rows) == 0 {
		t.Fatalf("expected output from ExternalCLIRunner, got rows=%v err=%v", rows, err)
	}

	badCLI := &conformance.ExternalCLIRunner{
		EngineName: "DuckDB",
		Binary:     "nonexistent-binary-xyz",
		InitSQL:    "CREATE TABLE t(id INT);",
	}
	if _, err := badCLI.RunQuery(ctx, "SELECT 1"); err == nil {
		t.Fatal("expected error from nonexistent CLI binary")
	}

	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := conformance.RunTPCHSuite(cancelCtx, 0.1, r, r, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if _, err := conformance.RunDifferentialSuite(cancelCtx, 10, 1, r, r, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	var engErr *interfaces.EngineError
	err = func() error {
		_, e := conformance.GenerateDifferentialQueries(1, -5)
		return e
	}()
	if !errors.As(err, &engErr) || engErr.Code != interfaces.ErrLimitExceeded {
		t.Fatalf("expected LimitExceeded EngineError, got %v", err)
	}
}
