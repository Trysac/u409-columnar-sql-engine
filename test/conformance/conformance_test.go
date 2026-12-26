package conformance_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
	"github.com/Trysac/u409-columnar-sql-engine/test/conformance"
)

type funcRunner struct {
	name string
	fn   func(sql string) ([][]string, error)
}

func (r funcRunner) Name() string { return r.name }

func (r funcRunner) RunQuery(_ context.Context, sql string) ([][]string, error) {
	return r.fn(sql)
}

func constRunner(name string, v string) funcRunner {
	return funcRunner{name: name, fn: func(string) ([][]string, error) { return [][]string{{v}}, nil }}
}

type fakeCursor struct {
	rows     [][]any
	pos      int
	scanErr  error
	nilBatch bool
}

func (c *fakeCursor) Next() bool {
	c.pos++
	return c.pos <= len(c.rows)
}

func (c *fakeCursor) CurrentBatch() *interfaces.RecordBatch {
	if c.nilBatch {
		return nil
	}
	return &interfaces.RecordBatch{Columns: make([]interfaces.ColumnVector, len(c.rows[0])), Length: len(c.rows)}
}

func (c *fakeCursor) Scan(dest ...any) error {
	if c.scanErr != nil {
		return c.scanErr
	}
	for i, d := range dest {
		*(d.(*any)) = c.rows[c.pos-1][i]
	}
	return nil
}

func (c *fakeCursor) Close() error { return nil }

type fakeEngine struct {
	cursor     *fakeCursor
	queryErr   error
	regErr     error
	registered []string
}

func (e *fakeEngine) Close() error { return nil }

func (e *fakeEngine) RegisterCSV(name string, _ io.Reader, _ []interfaces.DataType) error {
	e.registered = append(e.registered, name)
	return e.regErr
}

func (e *fakeEngine) Query(_ context.Context, _ string) (interfaces.RowsCursor, error) {
	if e.queryErr != nil {
		return nil, e.queryErr
	}
	return e.cursor, nil
}

func (e *fakeEngine) Explain(context.Context, string, bool) (string, error) { return "", nil }

func TestNormalizeCell(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "NULL"},
		{"<nil>", "NULL"},
		{" 7 ", "7"},
		{"01", "1"},
		{"4.0", "4"},
		{"4.00004", "4"},
		{"4.12346", "4.1235"},
		{"-0.00001", "0"},
		{"true", "1"},
		{"FALSE", "0"},
		{"NaN", "NaN"},
		{"abc", "abc"},
		{"12abc", "12abc"},
	}
	for _, c := range cases {
		if got := conformance.NormalizeCell(c.in); got != c.want {
			t.Errorf("NormalizeCell(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestEqualResults(t *testing.T) {
	a := [][]string{{"1", "4.0", "", "hello"}}
	b := [][]string{{"01", "4.0000", "NULL", "hello"}}
	if !conformance.EqualResults(a, b) {
		t.Fatal("expected equal")
	}
	if conformance.EqualResults(a, [][]string{{"1"}}) || conformance.EqualResults(a, nil) || conformance.EqualResults([][]string{{"a"}}, [][]string{{"b"}}) {
		t.Fatal("expected unequal")
	}
}

func TestQueriesAndTables(t *testing.T) {
	qs := conformance.TPCHQueries()
	if len(qs) != 22 {
		t.Fatalf("expected 22 queries, got %d", len(qs))
	}
	for i, q := range qs {
		if q.ID != i+1 || strings.Contains(q.SQL, "shipping_volume") {
			t.Fatalf("bad query %d", i)
		}
	}
	tables := conformance.TPCHTables()
	if len(tables) != 8 {
		t.Fatalf("expected 8 tables, got %d", len(tables))
	}
	want := "CREATE TABLE region (r_regionkey BIGINT, r_name VARCHAR, r_comment VARCHAR);"
	if tables[0].DDL() != want {
		t.Fatalf("unexpected DDL %q", tables[0].DDL())
	}
	diff := conformance.DifferentialTables()
	if !strings.Contains(diff[0].DDL(), "v DOUBLE") || len(diff[0].Schema()) != 3 || diff[0].Schema()[2] != interfaces.TypeFloat64 {
		t.Fatal("unexpected differential schema")
	}
}

func TestDifferentialFixtures(t *testing.T) {
	csvs := conformance.DifferentialCSV()
	if !strings.HasPrefix(csvs["t"], "1,b,0.5\n") || !strings.Contains(csvs["l"], "\n,40\n") {
		t.Fatalf("unexpected CSV %q", csvs["t"][:20])
	}
	init := conformance.DifferentialInitSQL()
	for _, want := range []string{"CREATE TABLE l (id BIGINT, x BIGINT);", "INSERT INTO l VALUES (NULL, 40);", "INSERT INTO t VALUES (7, 'd', NULL);"} {
		if !strings.Contains(init, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestGenerateDifferentialQueries(t *testing.T) {
	a, err := conformance.GenerateDifferentialQueries(7, 100)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := conformance.GenerateDifferentialQueries(7, 100)
	if !reflect.DeepEqual(a, b) || a[0].Index != 1 {
		t.Fatal("generation must be deterministic")
	}
	if _, err := conformance.GenerateDifferentialQueries(0, 5); err != nil {
		t.Fatal("seed 0 must be accepted")
	}
	var engErr *interfaces.EngineError
	_, err = conformance.GenerateDifferentialQueries(1, -5)
	if !errors.As(err, &engErr) || engErr.Code != interfaces.ErrLimitExceeded {
		t.Fatalf("expected limit_exceeded, got %v", err)
	}
	if _, err := conformance.GenerateDifferentialQueries(1, 0); err == nil {
		t.Fatal("expected error for 0 queries")
	}
}

func TestTPCHSuiteCountsFromTheRun(t *testing.T) {
	qs := conformance.TPCHQueries()
	eng := funcRunner{name: "engine", fn: func(sql string) ([][]string, error) {
		switch sql {
		case qs[20].SQL:
			return nil, errors.New("unsupported")
		case qs[21].SQL:
			return [][]string{{"2"}}, nil
		}
		return [][]string{{"1"}}, nil
	}}
	ref := constRunner("ref", "1")
	rep, err := conformance.RunTPCHSuite(context.Background(), 0.1, eng, ref, ref)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Summary() != "20/22" || !rep.Passed() || !rep.Meets(20) || rep.Meets(21) {
		t.Fatalf("unexpected summary %s", rep.Summary())
	}
	if !reflect.DeepEqual(rep.Mismatches, []int{21, 22}) || rep.Details[21] == "" || rep.Details[22] == "" {
		t.Fatalf("unexpected mismatches %v", rep.Mismatches)
	}
	all, _ := conformance.RunTPCHSuite(context.Background(), 0.1, ref, ref, ref)
	if all.Summary() != "22/22" {
		t.Fatalf("got %s", all.Summary())
	}
}

func TestTPCHSuiteErrors(t *testing.T) {
	ctx := context.Background()
	r := constRunner("ref", "1")
	bad := funcRunner{name: "bad", fn: func(string) ([][]string, error) { return nil, errors.New("boom") }}
	if _, err := conformance.RunTPCHSuite(ctx, 0, r, r, r); err == nil {
		t.Fatal("expected error for non-positive scale")
	}
	if _, err := conformance.RunTPCHSuite(ctx, 0.1, nil, r, r); err == nil {
		t.Fatal("expected error for nil runner")
	}
	if _, err := conformance.RunTPCHSuite(ctx, 0.1, r, bad, r); err == nil {
		t.Fatal("expected sqlite error")
	}
	if _, err := conformance.RunTPCHSuite(ctx, 0.1, r, r, bad); err == nil {
		t.Fatal("expected duckdb error")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := conformance.RunTPCHSuite(cctx, 0.1, r, r, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if _, err := conformance.RunDifferentialSuite(cctx, 10, 1, r, r, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestDifferentialSuite(t *testing.T) {
	ctx := context.Background()
	r := constRunner("ref", "1")
	rep, err := conformance.RunDifferentialSuite(ctx, 10000, 42, r, r, r)
	if err != nil || rep.TotalQueries != 10000 || rep.MatchPercent != 100 || !rep.Passed() {
		t.Fatalf("expected full match, got %+v err=%v", rep, err)
	}
	diffEng := funcRunner{name: "engine", fn: func(sql string) ([][]string, error) {
		if strings.Contains(sql, "LIMIT") {
			return nil, errors.New("unsupported")
		}
		if strings.Contains(sql, "LEFT JOIN") {
			return [][]string{{"2"}}, nil
		}
		return [][]string{{"1"}}, nil
	}}
	rep, err = conformance.RunDifferentialSuite(ctx, 300, 1, diffEng, r, r)
	if err != nil || rep.Passed() || len(rep.Failures) == 0 || len(rep.Failures) > 10 {
		t.Fatalf("expected failures, got %+v err=%v", rep, err)
	}
	bad := funcRunner{name: "bad", fn: func(string) ([][]string, error) { return nil, errors.New("boom") }}
	if _, err := conformance.RunDifferentialSuite(ctx, 5, 1, r, bad, r); err == nil {
		t.Fatal("expected sqlite error")
	}
	if _, err := conformance.RunDifferentialSuite(ctx, 5, 1, r, r, bad); err == nil {
		t.Fatal("expected duckdb error")
	}
	if _, err := conformance.RunDifferentialSuite(ctx, 5, 1, nil, r, r); err == nil {
		t.Fatal("expected nil runner error")
	}
	if _, err := conformance.RunDifferentialSuite(ctx, 0, 1, r, r, r); err == nil {
		t.Fatal("expected count error")
	}
	empty := (&conformance.DifferentialReport{})
	if empty.Passed() {
		t.Fatal("empty report must not pass")
	}
}

func TestEngineRunner(t *testing.T) {
	ctx := context.Background()
	cur := &fakeCursor{rows: [][]any{{int64(1), nil, "x", 2.5, true, float64(4)}, {int64(2), nil, "y", 0.5, false, float64(5)}}}
	r := &conformance.EngineRunner{Engine: &fakeEngine{cursor: cur}}
	if r.Name() != "columnar-sql-engine" {
		t.Fatalf("unexpected name %s", r.Name())
	}
	rows, err := r.RunQuery(ctx, "SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"1", "NULL", "x", "2.5", "1", "4"}, {"2", "NULL", "y", "0.5", "0", "5"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %v", rows)
	}
	if _, err := (&conformance.EngineRunner{}).RunQuery(ctx, "SELECT 1"); err == nil {
		t.Fatal("expected nil engine error")
	}
	var nilRunner *conformance.EngineRunner
	if _, err := nilRunner.RunQuery(ctx, "SELECT 1"); err == nil {
		t.Fatal("expected nil runner error")
	}
	if _, err := r.RunQuery(ctx, strings.Repeat("S", conformance.MaxQueryBytes+1)); err == nil {
		t.Fatal("expected query_too_large")
	}
	failing := &conformance.EngineRunner{Engine: &fakeEngine{queryErr: errors.New("syntax")}}
	if _, err := failing.RunQuery(ctx, "SELECT"); err == nil {
		t.Fatal("expected query error")
	}
	noBatch := &conformance.EngineRunner{Engine: &fakeEngine{cursor: &fakeCursor{rows: [][]any{{int64(1)}}, nilBatch: true}}}
	if _, err := noBatch.RunQuery(ctx, "SELECT 1"); err == nil {
		t.Fatal("expected missing batch error")
	}
	scanFail := &conformance.EngineRunner{Engine: &fakeEngine{cursor: &fakeCursor{rows: [][]any{{int64(1)}}, scanErr: errors.New("scan")}}}
	if _, err := scanFail.RunQuery(ctx, "SELECT 1"); err == nil {
		t.Fatal("expected scan error")
	}
	none := &conformance.EngineRunner{Engine: &fakeEngine{cursor: &fakeCursor{}}}
	if rows, err := none.RunQuery(ctx, "SELECT 1"); err != nil || len(rows) != 0 {
		t.Fatalf("expected no rows, got %v %v", rows, err)
	}
}

func TestExternalCLIRunner(t *testing.T) {
	ctx := context.Background()
	big := strings.Repeat("S", conformance.MaxQueryBytes+1)
	cli := &conformance.ExternalCLIRunner{EngineName: "SQLite", Binary: "go", Args: []string{"env", "GOVERSION"}}
	if cli.Name() != "SQLite" {
		t.Fatalf("unexpected name %s", cli.Name())
	}
	if _, err := cli.RunQuery(ctx, big); err == nil {
		t.Fatal("expected query_too_large")
	}
	if rows, err := cli.RunQuery(ctx, ""); err != nil || len(rows) == 0 {
		t.Fatalf("expected output, got rows=%v err=%v", rows, err)
	}
	init := &conformance.ExternalCLIRunner{EngineName: "X", Binary: "go", Args: []string{"env"}, InitSQL: "GOVERSION;"}
	if _, err := init.RunQuery(ctx, "GOOS;"); err != nil {
		t.Fatalf("unexpected error %v", err)
	}
	quiet := &conformance.ExternalCLIRunner{EngineName: "Q", Binary: "go", Args: []string{"help", "-h-none"}}
	_, _ = quiet.RunQuery(ctx, "")
	bad := &conformance.ExternalCLIRunner{EngineName: "DuckDB", Binary: "nonexistent-binary-xyz", InitSQL: "CREATE TABLE t(id INT);"}
	if _, err := bad.RunQuery(ctx, "SELECT 1"); err == nil {
		t.Fatal("expected error from missing binary")
	}
	if err := conformance.RunCLI(ctx, "go", "env", "GOOS"); err != nil {
		t.Fatalf("RunCLI failed: %v", err)
	}
	if err := conformance.RunCLI(ctx, "go", "tool", "nonexistent-xyz"); err == nil {
		t.Fatal("expected RunCLI failure")
	}
	if conformance.NewSQLiteRunner("s", "db").Name() != "SQLite" || conformance.NewDuckDBRunner("d", "db").Name() != "DuckDB" {
		t.Fatal("unexpected runner names")
	}
}

func TestParseKnownMismatches(t *testing.T) {
	md := "# Testing\n\n## Known conformance mismatches\n\nIntro text.\n\n- Q21: LIMIT tie order differs\n* Q3: float rounding\n\n## Next\n\n- Q4: ignored\n"
	got, err := conformance.ParseKnownMismatches(md)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{21: "LIMIT tie order differs", 3: "float rounding"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	empty, err := conformance.ParseKnownMismatches("## Known conformance mismatches\nNone.\n")
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty list, got %v %v", empty, err)
	}
	for name, doc := range map[string]string{
		"missing":   "# Testing\n",
		"range":     "## Known conformance mismatches\n- Q23: nope\n",
		"zero":      "## Known conformance mismatches\n- Q0: nope\n",
		"duplicate": "## Known conformance mismatches\n- Q1: a\n- Q1: b\n",
		"overflow":  "## Known conformance mismatches\n- Q99999999999999999999: a\n",
	} {
		if _, err := conformance.ParseKnownMismatches(doc); !errors.Is(err, conformance.ErrKnownMismatchList) {
			t.Errorf("%s: expected ErrKnownMismatchList, got %v", name, err)
		}
	}
}

func TestLoadKnownMismatches(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "T.md")
	if err := os.WriteFile(p, []byte("## Known conformance mismatches\n- Q5: cause\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := conformance.LoadKnownMismatches(p)
	if err != nil || got[5] != "cause" {
		t.Fatalf("got %v %v", got, err)
	}
	if _, err := conformance.LoadKnownMismatches(filepath.Join(dir, "missing.md")); err == nil {
		t.Fatal("expected error for missing file")
	}
	big := filepath.Join(dir, "big.md")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", conformance.MaxKnownMismatchFileBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := conformance.LoadKnownMismatches(big); err == nil {
		t.Fatal("expected error for oversized file")
	}
}

func TestLocateTools(t *testing.T) {
	found := func(n string) (string, error) { return "/bin/" + n, nil }
	missing := func(string) (string, error) { return "", errors.New("nope") }
	noEnv := func(string) string { return "" }
	paths, err := conformance.LocateTools(found, noEnv, "sqlite3", "duckdb")
	if err != nil || paths["duckdb"] != "/bin/duckdb" {
		t.Fatalf("got %v %v", paths, err)
	}
	_, err = conformance.LocateTools(missing, noEnv, "sqlite3")
	var nf *conformance.ToolNotFoundError
	if !errors.As(err, &nf) || nf.Strict || !strings.HasPrefix(err.Error(), "conformance: reference tool not found") {
		t.Fatalf("unexpected error %v", err)
	}
	for _, key := range []string{"CI", "FABRICA_CI"} {
		env := func(k string) string {
			if k == key {
				return "1"
			}
			return ""
		}
		_, err = conformance.LocateTools(missing, env, "duckdb")
		if !errors.As(err, &nf) || !nf.Strict {
			t.Fatalf("%s must make a missing tool strict, got %v", key, err)
		}
	}
}

func TestPrepareDatasetValidationAndLoad(t *testing.T) {
	ctx := context.Background()
	if _, err := conformance.PrepareDataset(ctx, t.TempDir(), "s", "d", 0.5); err == nil {
		t.Fatal("expected scale error")
	}
	if _, err := conformance.PrepareDataset(ctx, t.TempDir(), "s", "d", 0.001); err == nil {
		t.Fatal("expected scale error")
	}
	if _, err := conformance.PrepareDataset(ctx, "/tmp/a b", "s", "d", 0.01); err == nil {
		t.Fatal("expected directory error")
	}
	if _, err := conformance.PrepareDataset(ctx, t.TempDir(), "nonexistent-sqlite", "nonexistent-duckdb", 0.01); err == nil {
		t.Fatal("expected missing tool error")
	}

	dir := t.TempDir()
	ds := &conformance.Dataset{Dir: dir, Tables: conformance.TPCHTables()}
	if ds.CSVPath("part") != filepath.Join(dir, "part.csv") {
		t.Fatal("unexpected CSV path")
	}
	eng := &fakeEngine{}
	if err := conformance.LoadEngine(eng, ds); err == nil {
		t.Fatal("expected error for missing CSV files")
	}
	for _, tb := range ds.Tables {
		if err := os.WriteFile(ds.CSVPath(tb.Name), []byte("1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	eng = &fakeEngine{}
	if err := conformance.LoadEngine(eng, ds); err != nil || len(eng.registered) != 8 {
		t.Fatalf("got %v %v", eng.registered, err)
	}
	if err := conformance.LoadEngine(&fakeEngine{regErr: errors.New("reg")}, ds); err == nil {
		t.Fatal("expected register error")
	}
}

func TestSplitBatch(t *testing.T) {
	mark := func(i string) []string { return []string{"u409-end-of-query-" + i} }
	got, err := conformance.SplitBatch([][]string{{"1", "a"}, {"2", "b"}, mark("0"), mark("1"), {"3"}, mark("2")}, 3)
	if err != nil || len(got) != 3 || len(got[0]) != 2 || len(got[1]) != 0 || len(got[2]) != 1 || got[2][0][0] != "3" {
		t.Fatalf("SplitBatch = %v, %v", got, err)
	}
	for name, rows := range map[string][][]string{
		"missing marker":     {{"1"}, mark("0")},
		"rows after the end": {mark("0"), mark("1"), {"9"}},
		"out of order":       {mark("1"), mark("0")},
	} {
		if _, err := conformance.SplitBatch(rows, 2); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
