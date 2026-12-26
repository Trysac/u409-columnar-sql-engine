package conformance_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
	engine "github.com/Trysac/u409-columnar-sql-engine/internal/engine"
	"github.com/Trysac/u409-columnar-sql-engine/test/conformance"
)

const tpchMinMatches = 20
const tpchScale = 0.01
const differentialCount = 10000

func openEngine(t *testing.T) interfaces.EngineAPI {
	t.Helper()
	opts := interfaces.Options{MaxScanBytes: 104857600, BatchSize: 1024, MaxMemory: 268435456}
	e := engine.Open(opts)
	t.Cleanup(func() { _ = e.Close() })
	return e
}

// requireTools skips locally when sqlite3 or duckdb is missing and fails in CI (CI or FABRICA_CI set).
func requireTools(t *testing.T) map[string]string {
	t.Helper()
	paths, err := conformance.LocateTools(exec.LookPath, os.Getenv, "sqlite3", "duckdb")
	if err != nil {
		var nf *conformance.ToolNotFoundError
		if errors.As(err, &nf) && nf.Strict {
			if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
				// The pinned reference binaries are linux-amd64 only; CI runs on Linux.
				t.Skipf("%s (pinned reference binaries are linux/amd64 only, host is %s/%s)", err.Error(), runtime.GOOS, runtime.GOARCH)
			}
			// In CI, install the pinned, checksummed tools with the setup script before giving up.
			dir := t.TempDir()
			cmd := exec.Command("bash", "../../ci/conformance-setup.sh")
			cmd.Env = append(os.Environ(), "INSTALL_DIR="+dir)
			if out, runErr := cmd.CombinedOutput(); runErr != nil {
				t.Fatalf("%s (setup script failed: %v: %s)", err.Error(), runErr, out)
			}
			look := func(name string) (string, error) {
				if p, e := exec.LookPath(name); e == nil {
					return p, nil
				}
				for _, cand := range []string{name, name + ".exe"} {
					full := filepath.Join(dir, cand)
					if st, e := os.Stat(full); e == nil && !st.IsDir() {
						return full, nil
					}
				}
				entries, _ := os.ReadDir(dir)
				var names []string
				for _, en := range entries {
					names = append(names, en.Name())
				}
				return "", errors.New("not installed in " + dir + ": " + strings.Join(names, ","))
			}
			paths, err = conformance.LocateTools(look, os.Getenv, "sqlite3", "duckdb")
			if err == nil {
				return paths
			}
			t.Fatal(err.Error())
		}
		t.Skip(err.Error())
	}
	return paths
}

func TestExternalTPCHConformance(t *testing.T) {
	paths := requireTools(t)
	ctx := context.Background()
	ds, err := conformance.PrepareDataset(ctx, t.TempDir(), paths["sqlite3"], paths["duckdb"], tpchScale)
	if err != nil {
		t.Fatalf("dataset generation failed: %v", err)
	}
	eng := openEngine(t)
	if err := conformance.LoadEngine(eng, ds); err != nil {
		t.Fatalf("loading TPC-H data into the engine failed: %v", err)
	}
	known, err := conformance.LoadKnownMismatches("../../docs/TESTING.md")
	if err != nil {
		t.Fatalf("reading known mismatches: %v", err)
	}
	rep, err := conformance.RunTPCHSuite(ctx, tpchScale, &conformance.EngineRunner{Engine: eng},
		conformance.NewSQLiteRunner(paths["sqlite3"], ds.SQLitePath), conformance.NewDuckDBRunner(paths["duckdb"], ds.DuckDBPath))
	if err != nil {
		t.Fatalf("TPC-H suite failed: %v", err)
	}
	t.Logf("conformance: TPC-H-derived %s queries identical at scale %g", rep.Summary(), tpchScale)
	for _, id := range rep.Mismatches {
		cause, ok := known[id]
		if !ok {
			t.Errorf("Q%d mismatches and is not listed in docs/TESTING.md: %s", id, rep.Details[id])
			continue
		}
		t.Logf("Q%d known mismatch: %s", id, cause)
	}
	if !rep.Meets(tpchMinMatches) {
		t.Fatalf("TPC-H matches %s are below the threshold %d", rep.Summary(), tpchMinMatches)
	}
}

func TestExternalDifferentialConformance(t *testing.T) {
	paths := requireTools(t)
	ctx := context.Background()
	eng := openEngine(t)
	csvs := conformance.DifferentialCSV()
	for _, tb := range conformance.DifferentialTables() {
		if err := eng.RegisterCSV(tb.Name, strings.NewReader(tb.Header()+csvs[tb.Name]), tb.Schema()); err != nil {
			t.Fatalf("registering %s: %v", tb.Name, err)
		}
	}
	init := conformance.DifferentialInitSQL()
	sqliteRunner := &conformance.ExternalCLIRunner{EngineName: "SQLite", Binary: paths["sqlite3"], Args: []string{"-csv", "-noheader", ":memory:"}, InitSQL: init}
	duckRunner := &conformance.ExternalCLIRunner{EngineName: "DuckDB", Binary: paths["duckdb"], Args: []string{"-csv", "-noheader", ":memory:"}, InitSQL: init}
	sample, err := conformance.GenerateDifferentialQueries(2025, 40)
	if err != nil {
		t.Fatal(err)
	}
	sqls := make([]string, len(sample))
	for i, q := range sample {
		sqls[i] = q.SQL
	}
	for _, r := range []*conformance.ExternalCLIRunner{sqliteRunner, duckRunner} {
		batch, err := r.RunQueries(ctx, sqls)
		if err != nil {
			t.Fatalf("%s batch failed: %v", r.Name(), err)
		}
		for i, sql := range sqls {
			single, err := r.RunQuery(ctx, sql)
			if err != nil || !conformance.EqualResults(batch[i], single) {
				t.Fatalf("%s: batch and single results differ for %q: %v, %v (%v)", r.Name(), sql, batch[i], single, err)
			}
		}
	}
	rep, err := conformance.RunDifferentialSuite(ctx, differentialCount, 2025, &conformance.EngineRunner{Engine: eng}, sqliteRunner, duckRunner)
	if err != nil {
		t.Fatalf("differential suite failed: %v", err)
	}
	t.Logf("conformance: differential %d/%d queries identical (%.2f%%), %d of them distinct", rep.MatchedQueries, rep.TotalQueries, rep.MatchPercent, rep.DistinctSQL)
	if !rep.Passed() {
		t.Fatalf("differential results differ, first failures: %v", rep.Failures)
	}
}
