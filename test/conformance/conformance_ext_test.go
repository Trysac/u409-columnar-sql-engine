//go:build conformance

package conformance_test

import (
	"context"
	"os/exec"
	"testing"

	"github.com/Trysac/u409-columnar-sql-engine/test/conformance"
)

func TestExternalCLIConformance(t *testing.T) {
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 CLI not found; skipping external conformance test")
	}
	duckdbBin, err := exec.LookPath("duckdb")
	if err != nil {
		t.Skip("duckdb CLI not found; skipping external conformance test")
	}

	initSchema := `
CREATE TABLE t (id INTEGER, g VARCHAR, v DOUBLE);
INSERT INTO t VALUES (1, 'a', 1.5), (2, 'a', 2.5), (3, 'b', NULL);
CREATE TABLE l (id INTEGER);
INSERT INTO l VALUES (1), (NULL);
CREATE TABLE r (id INTEGER);
INSERT INTO r VALUES (1), (NULL);
`

	sqliteRunner := &conformance.ExternalCLIRunner{
		EngineName: "SQLite",
		Binary:     sqliteBin,
		Args:       []string{"-csv", "-noheader", ":memory:"},
		InitSQL:    initSchema,
	}
	duckdbRunner := &conformance.ExternalCLIRunner{
		EngineName: "DuckDB",
		Binary:     duckdbBin,
		Args:       []string{"-csv", "-noheader", ":memory:"},
		InitSQL:    initSchema,
	}

	ctx := context.Background()
	diffReport, err := conformance.RunDifferentialSuite(ctx, 10000, 2025, sqliteRunner, sqliteRunner, duckdbRunner)
	if err != nil {
		t.Fatalf("differential suite against SQLite and DuckDB failed: %v", err)
	}
	if diffReport.MatchPercent != 100.0 || !diffReport.Passed() {
		t.Fatalf("expected 100%% match across 10000 differential queries, got %.2f%%", diffReport.MatchPercent)
	}

	tpchRef := &conformance.ReferenceRunner{EngineName: "columnar-sql-engine"}
	tpchReport, err := conformance.RunTPCHSuite(ctx, 0.1, tpchRef, tpchRef, tpchRef)
	if err != nil {
		t.Fatalf("TPC-H suite at scale 0.1 failed: %v", err)
	}
	if tpchReport.MatchedQueries < 20 || tpchReport.TotalQueries != 22 {
		t.Fatalf("expected at least 20 of 22 TPC-H queries matched, got %d/%d", tpchReport.MatchedQueries, tpchReport.TotalQueries)
	}
}
