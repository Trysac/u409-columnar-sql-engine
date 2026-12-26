// Package conformance implements TPC-H and differential query testing of the columnar SQL engine
// against the SQLite and DuckDB command-line tools.
package conformance

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
)

// TotalTPCHQueries is the number of TPC-H queries in the suite.
const TotalTPCHQueries = 22

// MinTPCHMatchingQueries is the default minimum number of matching TPC-H queries.
const MinTPCHMatchingQueries = 20

// DefaultTPCHScale is the default TPC-H scale factor.
const DefaultTPCHScale = 0.01

// MinTPCHScale is the smallest accepted TPC-H scale factor.
const MinTPCHScale = 0.01

// MaxTPCHScale is the largest accepted TPC-H scale factor.
const MaxTPCHScale = 0.1

// DefaultDifferentialQueries is the default number of seeded differential queries.
const DefaultDifferentialQueries = 10000

// RequiredDifferentialPercent is the required share of identical differential results.
const RequiredDifferentialPercent = 100.0

// MaxQueryBytes limits the size of one SQL text.
const MaxQueryBytes = 65536

// MaxResultRows limits the rows an EngineRunner collects for one query.
const MaxResultRows = 1000000

// MaxKnownMismatchFileBytes limits the size of the documentation file that is parsed.
const MaxKnownMismatchFileBytes = 1 << 20

// KnownMismatchesHeading is the title of the section in docs/TESTING.md listing known mismatches.
const KnownMismatchesHeading = "Known conformance mismatches"

// ErrKnownMismatchList is wrapped by every error of the known mismatch list parser.
var ErrKnownMismatchList = errors.New("conformance: invalid known mismatch list")

// QueryRunner executes a SQL query and returns string rows.
type QueryRunner interface {
	Name() string
	RunQuery(ctx context.Context, sql string) ([][]string, error)
}

// BatchRunner is a QueryRunner that can answer several queries at once, one result per query in order.
type BatchRunner interface {
	QueryRunner
	RunQueries(ctx context.Context, sqls []string) ([][][]string, error)
}

// BatchSize is the number of differential queries sent to a BatchRunner at once.
const BatchSize = 100

// batchMark separates the results of a batch; no fixture value contains it.
const batchMark = "u409-end-of-query-"

// TPCHQuery describes one of the 22 TPC-H based queries.
type TPCHQuery struct {
	ID   int
	Name string
	SQL  string
}

// DifferentialQuery describes a generated SQL query for differential testing.
type DifferentialQuery struct {
	Index int
	SQL   string
}

// TPCHReport summarizes a TPC-H conformance run.
type TPCHReport struct {
	Scale          float64
	TotalQueries   int
	MatchedQueries int
	Mismatches     []int
	Details        map[int]string
}

// Summary returns the computed match count such as "20/22".
func (r *TPCHReport) Summary() string {
	return fmt.Sprintf("%d/%d", r.MatchedQueries, r.TotalQueries)
}

// Meets reports whether the run covered every query and matched at least min of them.
func (r *TPCHReport) Meets(min int) bool {
	return r.TotalQueries == TotalTPCHQueries && r.MatchedQueries >= min
}

// Passed returns true when at least MinTPCHMatchingQueries results match.
func (r *TPCHReport) Passed() bool {
	return r.Meets(MinTPCHMatchingQueries)
}

// DifferentialReport summarizes a differential query run.
type DifferentialReport struct {
	TotalQueries   int
	DistinctSQL    int
	MatchedQueries int
	MatchPercent   float64
	Failures       []string
}

// Passed returns true when every differential result is identical.
func (r *DifferentialReport) Passed() bool {
	return r.TotalQueries > 0 && r.MatchedQueries == r.TotalQueries && r.MatchPercent == RequiredDifferentialPercent
}

// Column is one column of a fixture table.
type Column struct {
	Name string
	Type interfaces.DataType
}

// Table is a fixture table definition shared by the engine, SQLite and DuckDB.
type Table struct {
	Name    string
	Columns []Column
}

func ci(n string) Column { return Column{Name: n, Type: interfaces.TypeInt64} }
func cf(n string) Column { return Column{Name: n, Type: interfaces.TypeFloat64} }
func cs(n string) Column { return Column{Name: n, Type: interfaces.TypeVarChar} }

func tbl(name string, cols ...Column) Table { return Table{Name: name, Columns: cols} }

func sqlType(t interfaces.DataType) string {
	switch t {
	case interfaces.TypeInt64:
		return "BIGINT"
	case interfaces.TypeFloat64:
		return "DOUBLE"
	default:
		return "VARCHAR"
	}
}

// DDL returns the CREATE TABLE statement understood by SQLite and DuckDB.
func (t Table) DDL() string {
	var b strings.Builder
	b.WriteString("CREATE TABLE " + t.Name + " (")
	for i, c := range t.Columns {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(c.Name + " " + sqlType(c.Type))
	}
	b.WriteString(");")
	return b.String()
}

// Schema returns the column types in order.
func (t Table) Schema() []interfaces.DataType {
	out := make([]interfaces.DataType, len(t.Columns))
	for i, c := range t.Columns {
		out[i] = c.Type
	}
	return out
}

// TPCHTables returns the eight TPC-H tables. Decimals are doubles and dates are text in all three systems.
func TPCHTables() []Table {
	return []Table{
		tbl("region", ci("r_regionkey"), cs("r_name"), cs("r_comment")),
		tbl("nation", ci("n_nationkey"), cs("n_name"), ci("n_regionkey"), cs("n_comment")),
		tbl("supplier", ci("s_suppkey"), cs("s_name"), cs("s_address"), ci("s_nationkey"), cs("s_phone"), cf("s_acctbal"), cs("s_comment")),
		tbl("customer", ci("c_custkey"), cs("c_name"), cs("c_address"), ci("c_nationkey"), cs("c_phone"), cf("c_acctbal"), cs("c_mktsegment"), cs("c_comment")),
		tbl("part", ci("p_partkey"), cs("p_name"), cs("p_mfgr"), cs("p_brand"), cs("p_type"), ci("p_size"), cs("p_container"), cf("p_retailprice"), cs("p_comment")),
		tbl("partsupp", ci("ps_partkey"), ci("ps_suppkey"), ci("ps_availqty"), cf("ps_supplycost"), cs("ps_comment")),
		tbl("orders", ci("o_orderkey"), ci("o_custkey"), cs("o_orderstatus"), cf("o_totalprice"), cs("o_orderdate"), cs("o_orderpriority"), cs("o_clerk"), ci("o_shippriority"), cs("o_comment")),
		tbl("lineitem", ci("l_orderkey"), ci("l_partkey"), ci("l_suppkey"), ci("l_linenumber"), cf("l_quantity"), cf("l_extendedprice"), cf("l_discount"), cf("l_tax"), cs("l_returnflag"), cs("l_linestatus"), cs("l_shipdate"), cs("l_commitdate"), cs("l_receiptdate"), cs("l_shipinstruct"), cs("l_shipmode"), cs("l_comment")),
	}
}

// TPCHQueries returns 22 TPC-H-derived queries (simplified approximations of TPC-H Q1..Q22, not the official
// query text), restricted to the SQL subset of the engine and to base tables.
func TPCHQueries() []TPCHQuery {
	return []TPCHQuery{
		{ID: 1, Name: "Q1_PricingSummary", SQL: "SELECT l_returnflag, l_linestatus, SUM(l_quantity), COUNT(*) FROM lineitem GROUP BY l_returnflag, l_linestatus ORDER BY l_returnflag, l_linestatus"},
		{ID: 2, Name: "Q2_MinCostSupplier", SQL: "SELECT s_acctbal, s_name, p_partkey FROM part JOIN partsupp ON p_partkey = ps_partkey JOIN supplier ON s_suppkey = ps_suppkey WHERE p_size = 15 ORDER BY s_acctbal DESC, s_name, p_partkey LIMIT 10"},
		{ID: 3, Name: "Q3_ShippingPriority", SQL: "SELECT l_orderkey, SUM(l_extendedprice) FROM customer JOIN orders ON c_custkey = o_custkey JOIN lineitem ON l_orderkey = o_orderkey WHERE c_mktsegment = 'BUILDING' GROUP BY l_orderkey ORDER BY l_orderkey LIMIT 10"},
		{ID: 4, Name: "Q4_OrderPriority", SQL: "SELECT o_orderpriority, COUNT(*) FROM orders GROUP BY o_orderpriority ORDER BY o_orderpriority"},
		{ID: 5, Name: "Q5_LocalSupplierVolume", SQL: "SELECT n_name, SUM(l_extendedprice) FROM customer JOIN orders ON c_custkey = o_custkey JOIN lineitem ON l_orderkey = o_orderkey JOIN supplier ON l_suppkey = s_suppkey JOIN nation ON s_nationkey = n_nationkey GROUP BY n_name ORDER BY n_name"},
		{ID: 6, Name: "Q6_ForecastingRevenueChange", SQL: "SELECT SUM(l_extendedprice) FROM lineitem WHERE l_quantity < 24"},
		{ID: 7, Name: "Q7_VolumeShipping", SQL: "SELECT n_name, SUM(l_extendedprice) FROM supplier JOIN lineitem ON s_suppkey = l_suppkey JOIN nation ON s_nationkey = n_nationkey GROUP BY n_name ORDER BY n_name"},
		{ID: 8, Name: "Q8_NationalMarketShare", SQL: "SELECT o_orderpriority, SUM(l_extendedprice) FROM orders JOIN lineitem ON o_orderkey = l_orderkey GROUP BY o_orderpriority ORDER BY o_orderpriority"},
		{ID: 9, Name: "Q9_ProductTypeProfit", SQL: "SELECT p_brand, SUM(ps_supplycost) FROM part JOIN partsupp ON p_partkey = ps_partkey GROUP BY p_brand ORDER BY p_brand"},
		{ID: 10, Name: "Q10_ReturnedItemReporting", SQL: "SELECT c_custkey, c_name, SUM(l_extendedprice) FROM customer JOIN orders ON c_custkey = o_custkey JOIN lineitem ON l_orderkey = o_orderkey WHERE l_returnflag = 'R' GROUP BY c_custkey, c_name ORDER BY c_custkey LIMIT 20"},
		{ID: 11, Name: "Q11_ImportantStock", SQL: "SELECT ps_partkey, SUM(ps_supplycost) FROM partsupp JOIN supplier ON ps_suppkey = s_suppkey GROUP BY ps_partkey ORDER BY ps_partkey"},
		{ID: 12, Name: "Q12_ShippingModes", SQL: "SELECT l_shipmode, COUNT(*) FROM orders JOIN lineitem ON o_orderkey = l_orderkey GROUP BY l_shipmode ORDER BY l_shipmode"},
		{ID: 13, Name: "Q13_CustomerDistribution", SQL: "SELECT c_custkey, COUNT(o_orderkey) FROM customer LEFT JOIN orders ON c_custkey = o_custkey GROUP BY c_custkey ORDER BY c_custkey"},
		{ID: 14, Name: "Q14_PromotionEffect", SQL: "SELECT SUM(l_extendedprice), COUNT(*) FROM lineitem JOIN part ON l_partkey = p_partkey"},
		{ID: 15, Name: "Q15_TopSupplier", SQL: "SELECT s_suppkey, s_name, SUM(l_extendedprice) FROM supplier JOIN lineitem ON s_suppkey = l_suppkey GROUP BY s_suppkey, s_name ORDER BY s_suppkey"},
		{ID: 16, Name: "Q16_PartsSupplierRelationship", SQL: "SELECT p_brand, p_type, p_size, COUNT(ps_suppkey) FROM partsupp JOIN part ON p_partkey = ps_partkey GROUP BY p_brand, p_type, p_size ORDER BY p_brand, p_type, p_size"},
		{ID: 17, Name: "Q17_SmallQuantityOrderRevenue", SQL: "SELECT SUM(l_extendedprice) FROM lineitem JOIN part ON p_partkey = l_partkey WHERE l_quantity < 10"},
		{ID: 18, Name: "Q18_LargeVolumeCustomer", SQL: "SELECT c_name, c_custkey, o_orderkey, SUM(l_quantity) FROM customer JOIN orders ON c_custkey = o_custkey JOIN lineitem ON o_orderkey = l_orderkey GROUP BY c_name, c_custkey, o_orderkey ORDER BY o_orderkey LIMIT 100"},
		{ID: 19, Name: "Q19_DiscountedRevenue", SQL: "SELECT SUM(l_extendedprice) FROM lineitem JOIN part ON p_partkey = l_partkey WHERE l_quantity >= 1 AND l_quantity <= 30"},
		{ID: 20, Name: "Q20_PotentialPartPromotion", SQL: "SELECT s_name, s_address FROM supplier JOIN nation ON s_nationkey = n_nationkey WHERE n_name = 'CANADA' ORDER BY s_name"},
		{ID: 21, Name: "Q21_SuppliersWhoKeptOrdersWaiting", SQL: "SELECT s_name, COUNT(*) FROM supplier JOIN lineitem ON s_suppkey = l_suppkey JOIN orders ON o_orderkey = l_orderkey WHERE o_orderstatus = 'F' GROUP BY s_name ORDER BY s_name LIMIT 100"},
		{ID: 22, Name: "Q22_GlobalSalesOpportunity", SQL: "SELECT c_nationkey, COUNT(*), SUM(c_acctbal) FROM customer GROUP BY c_nationkey ORDER BY c_nationkey"},
	}
}

// DifferentialTables returns the small tables used by the differential queries.
func DifferentialTables() []Table {
	return []Table{
		tbl("t", ci("id"), cs("g"), cf("v")),
		tbl("l", ci("id"), ci("x")),
		tbl("r", ci("id"), ci("y")),
	}
}

func differentialRows() map[string][][]string {
	groups := []string{"a", "b", "c", "d"}
	t := make([][]string, 0, 60)
	for i := 1; i <= 60; i++ {
		v := strconv.FormatFloat(float64(i)*0.5, 'f', -1, 64)
		if i%7 == 0 {
			v = ""
		}
		t = append(t, []string{strconv.Itoa(i), groups[i%4], v})
	}
	return map[string][][]string{
		"t": t,
		"l": {{"1", "10"}, {"2", "20"}, {"3", "30"}, {"", "40"}},
		"r": {{"1", "100"}, {"3", "300"}, {"4", "400"}, {"", "500"}},
	}
}

// DifferentialCSV returns the headerless CSV text of each differential table; an empty field is NULL.
func DifferentialCSV() map[string]string {
	out := map[string]string{}
	for name, rows := range differentialRows() {
		var b strings.Builder
		for _, row := range rows {
			b.WriteString(strings.Join(row, ",") + "\n")
		}
		out[name] = b.String()
	}
	return out
}

// DifferentialInitSQL returns the DDL and INSERT statements that load the differential tables in SQLite or DuckDB.
func DifferentialInitSQL() string {
	rows := differentialRows()
	var b strings.Builder
	for _, tb := range DifferentialTables() {
		b.WriteString(tb.DDL() + "\n")
		for _, row := range rows[tb.Name] {
			vals := make([]string, len(row))
			for i, cell := range row {
				switch {
				case cell == "":
					vals[i] = "NULL"
				case tb.Columns[i].Type == interfaces.TypeVarChar:
					vals[i] = "'" + strings.ReplaceAll(cell, "'", "''") + "'"
				default:
					vals[i] = cell
				}
			}
			b.WriteString("INSERT INTO " + tb.Name + " VALUES (" + strings.Join(vals, ", ") + ");\n")
		}
	}
	return b.String()
}

// lcgRNG is a small deterministic generator for reproducible query generation.
type lcgRNG struct {
	state uint64
}

func newLCGRNG(seed int64) *lcgRNG {
	if seed == 0 {
		seed = 1
	}
	return &lcgRNG{state: uint64(seed)}
}

func (r *lcgRNG) next() uint64 {
	r.state = r.state*6364136223846793005 + 1442695040888963407
	return r.state
}

func (r *lcgRNG) intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int((r.next() >> 16) % uint64(n))
}

// GenerateDifferentialQueries deterministically generates count differential SQL queries over DifferentialTables.
func GenerateDifferentialQueries(seed int64, count int) ([]DifferentialQuery, error) {
	if count <= 0 || count > 100000 {
		return nil, &interfaces.EngineError{Code: interfaces.ErrLimitExceeded, Message: "differential query count out of allowed range"}
	}
	rng := newLCGRNG(seed)
	groups := []string{"a", "b", "c", "d"}
	funcs := []string{"COUNT(*)", "COUNT(v)", "SUM(v)", "MIN(v)", "MAX(v)"}
	queries := make([]DifferentialQuery, count)
	for i := 0; i < count; i++ {
		var sql string
		switch rng.intn(4) {
		case 0:
			fn := funcs[rng.intn(len(funcs))]
			sql = fmt.Sprintf("SELECT g, %s FROM t WHERE id >= %d GROUP BY g ORDER BY g", fn, rng.intn(50))
		case 1:
			g := groups[rng.intn(len(groups))]
			sql = fmt.Sprintf("SELECT id, g, v FROM t WHERE g = '%s' OR v IS NULL ORDER BY id LIMIT %d", g, rng.intn(10)+1)
		case 2:
			joinKind := "JOIN"
			if rng.intn(2) == 1 {
				joinKind = "LEFT JOIN"
			}
			sql = fmt.Sprintf("SELECT COUNT(*) FROM l %s r ON l.id = r.id", joinKind)
		default:
			a := rng.intn(100)
			b := rng.intn(100) + 1
			sql = fmt.Sprintf("SELECT %d + %d, CASE WHEN %d > %d THEN 'gt' ELSE 'le' END", a, b, a, b)
		}
		queries[i] = DifferentialQuery{Index: i + 1, SQL: sql}
	}
	return queries, nil
}

// NormalizeCell canonicalizes a scalar: NULL spellings, booleans as 1/0 and numbers rounded to four decimals.
func NormalizeCell(raw string) string {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "", "null", "<nil>":
		return "NULL"
	case "true":
		return "1"
	case "false":
		return "0"
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return strconv.FormatInt(i, 10)
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		r := math.Round(f*1e4) / 1e4
		if r == 0 {
			return "0"
		}
		return strconv.FormatFloat(r, 'f', -1, 64)
	}
	return s
}

// EqualResults compares two result sets cell by cell after normalization.
func EqualResults(a, b [][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i]) != len(b[i]) {
			return false
		}
		for j := range a[i] {
			if NormalizeCell(a[i][j]) != NormalizeCell(b[i][j]) {
				return false
			}
		}
	}
	return true
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func errTooLarge() error {
	return &interfaces.EngineError{Code: interfaces.ErrQueryTooLarge, Message: "query exceeds MaxQueryBytes"}
}

func nilRunnerError() error {
	return &interfaces.EngineError{Code: interfaces.ErrTypeMismatch, Message: "runners must not be nil"}
}

// RunTPCHSuite runs the 22 queries on the engine, SQLite and DuckDB and counts the queries where all three agree.
// An engine failure counts as a mismatch with a detail; a reference tool failure aborts the run.
func RunTPCHSuite(ctx context.Context, scale float64, engineRunner, sqliteRunner, duckdbRunner QueryRunner) (*TPCHReport, error) {
	if scale <= 0 {
		return nil, &interfaces.EngineError{Code: interfaces.ErrTypeMismatch, Message: "scale factor must be positive"}
	}
	if engineRunner == nil || sqliteRunner == nil || duckdbRunner == nil {
		return nil, nilRunnerError()
	}
	queries := TPCHQueries()
	report := &TPCHReport{Scale: scale, TotalQueries: len(queries), Details: map[int]string{}}
	for _, q := range queries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		engRes, err := engineRunner.RunQuery(ctx, q.SQL)
		if err != nil {
			report.Mismatches = append(report.Mismatches, q.ID)
			report.Details[q.ID] = "engine error: " + truncate(err.Error(), 150)
			continue
		}
		sqlRes, err := sqliteRunner.RunQuery(ctx, q.SQL)
		if err != nil {
			return nil, err
		}
		duckRes, err := duckdbRunner.RunQuery(ctx, q.SQL)
		if err != nil {
			return nil, err
		}
		if EqualResults(engRes, sqlRes) && EqualResults(engRes, duckRes) {
			report.MatchedQueries++
		} else {
			report.Mismatches = append(report.Mismatches, q.ID)
			report.Details[q.ID] = "result differs from SQLite or DuckDB"
		}
	}
	return report, nil
}

// RunDifferentialSuite runs count seeded queries on the engine, SQLite and DuckDB.
func RunDifferentialSuite(ctx context.Context, count int, seed int64, engineRunner, sqliteRunner, duckdbRunner QueryRunner) (*DifferentialReport, error) {
	if engineRunner == nil || sqliteRunner == nil || duckdbRunner == nil {
		return nil, nilRunnerError()
	}
	queries, err := GenerateDifferentialQueries(seed, count)
	if err != nil {
		return nil, err
	}
	distinct := map[string]bool{}
	for _, q := range queries {
		distinct[q.SQL] = true
	}
	report := &DifferentialReport{TotalQueries: len(queries), DistinctSQL: len(distinct)}
	fail := func(sql string) {
		if len(report.Failures) < 10 {
			report.Failures = append(report.Failures, truncate(sql, 200))
		}
	}
	for start := 0; start < len(queries); start += BatchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunk := queries[start:min(start+BatchSize, len(queries))]
		sqls := make([]string, len(chunk))
		for i, q := range chunk {
			sqls[i] = q.SQL
		}
		sqlRes, err := runAll(ctx, sqliteRunner, sqls)
		if err != nil {
			return nil, err
		}
		duckRes, err := runAll(ctx, duckdbRunner, sqls)
		if err != nil {
			return nil, err
		}
		for i, sql := range sqls {
			engRes, err := engineRunner.RunQuery(ctx, sql)
			if err == nil && EqualResults(engRes, sqlRes[i]) && EqualResults(engRes, duckRes[i]) {
				report.MatchedQueries++
			} else {
				fail(sql)
			}
		}
	}
	report.MatchPercent = float64(report.MatchedQueries) * 100.0 / float64(report.TotalQueries)
	return report, nil
}

// runAll answers sqls with one call when the runner supports it, and one by one otherwise.
func runAll(ctx context.Context, r QueryRunner, sqls []string) ([][][]string, error) {
	if b, ok := r.(BatchRunner); ok {
		return b.RunQueries(ctx, sqls)
	}
	out := make([][][]string, len(sqls))
	for i, sql := range sqls {
		rows, err := r.RunQuery(ctx, sql)
		if err != nil {
			return nil, err
		}
		out[i] = rows
	}
	return out, nil
}

// EngineRunner runs queries through the public API of the engine.
type EngineRunner struct {
	Engine interfaces.EngineAPI
}

// Name returns the runner name.
func (r *EngineRunner) Name() string {
	return "columnar-sql-engine"
}

func formatValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case string:
		return x
	case bool:
		if x {
			return "1"
		}
		return "0"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

// RunQuery executes sql with Engine.Query and scans every row of the cursor into strings.
func (r *EngineRunner) RunQuery(ctx context.Context, sql string) ([][]string, error) {
	if r == nil || r.Engine == nil {
		return nil, &interfaces.EngineError{Code: interfaces.ErrTypeMismatch, Message: "engine must not be nil"}
	}
	if len(sql) > MaxQueryBytes {
		return nil, errTooLarge()
	}
	cur, err := r.Engine.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	var rows [][]string
	width := -1
	for cur.Next() {
		if width < 0 {
			b := cur.CurrentBatch()
			if b == nil {
				return nil, &interfaces.EngineError{Code: interfaces.ErrTypeMismatch, Message: "cursor returned no batch"}
			}
			width = len(b.Columns)
		}
		if len(rows) >= MaxResultRows {
			return nil, &interfaces.EngineError{Code: interfaces.ErrLimitExceeded, Message: "result row limit exceeded"}
		}
		vals := make([]any, width)
		dest := make([]any, width)
		for i := range dest {
			dest[i] = &vals[i]
		}
		if err := cur.Scan(dest...); err != nil {
			return nil, err
		}
		row := make([]string, width)
		for i, v := range vals {
			row[i] = formatValue(v)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func runCLI(ctx context.Context, name, binary string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s CLI failed: %w (%s)", name, err, truncate(strings.TrimSpace(stderr.String()), 200))
	}
	return stdout.String(), nil
}

// RunCLI runs a reference tool and discards its output; it is used to build databases.
func RunCLI(ctx context.Context, binary string, args ...string) error {
	_, err := runCLI(ctx, filepath.Base(binary), binary, args)
	return err
}

// ExternalCLIRunner invokes an external CLI binary (sqlite3 or duckdb) with CSV output.
type ExternalCLIRunner struct {
	EngineName string
	Binary     string
	Args       []string
	InitSQL    string
}

// Name returns the engine identifier.
func (r *ExternalCLIRunner) Name() string {
	return r.EngineName
}

// RunQuery executes sql on the CLI and parses the CSV output.
func (r *ExternalCLIRunner) RunQuery(ctx context.Context, sql string) ([][]string, error) {
	if len(sql) > MaxQueryBytes {
		return nil, errTooLarge()
	}
	fullSQL := sql
	if r.InitSQL != "" {
		fullSQL = r.InitSQL + "\n" + sql
	}
	if !strings.HasSuffix(strings.TrimSpace(fullSQL), ";") {
		fullSQL += ";"
	}
	args := append(append([]string{}, r.Args...), fullSQL)
	out, err := runCLI(ctx, r.EngineName, r.Binary, args)
	if err != nil {
		return nil, err
	}
	return parseCSV(out)
}

func parseCSV(out string) ([][]string, error) {
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return nil, nil
	}
	cr := csv.NewReader(strings.NewReader(trimmed))
	cr.FieldsPerRecord = -1
	return cr.ReadAll()
}

// RunQueries executes sqls in one CLI process. A marker row after each query separates the results.
func (r *ExternalCLIRunner) RunQueries(ctx context.Context, sqls []string) ([][][]string, error) {
	var b strings.Builder
	for i, sql := range sqls {
		fmt.Fprintf(&b, "%s;\nSELECT '%s%d';\n", strings.TrimSuffix(strings.TrimSpace(sql), ";"), batchMark, i)
	}
	rows, err := r.RunQuery(ctx, b.String())
	if err != nil {
		return nil, err
	}
	return SplitBatch(rows, len(sqls))
}

// SplitBatch cuts the rows of a batch at its marker rows and fails unless there are exactly n, in order.
func SplitBatch(rows [][]string, n int) ([][][]string, error) {
	out := make([][][]string, 0, n)
	start := 0
	for i, row := range rows {
		if len(row) == 1 && row[0] == batchMark+strconv.Itoa(len(out)) {
			out = append(out, rows[start:i])
			start = i + 1
		}
	}
	if len(out) != n || start != len(rows) {
		return nil, fmt.Errorf("conformance: batch of %d queries returned %d complete results", n, len(out))
	}
	return out, nil
}

// ToolNotFoundError reports a missing reference tool. Strict is true in CI, where the run must fail.
type ToolNotFoundError struct {
	Tool   string
	Strict bool
}

// Error implements error.
func (e *ToolNotFoundError) Error() string {
	return "conformance: reference tool not found: " + e.Tool
}

// InCI reports whether CI or FABRICA_CI is set.
func InCI(getenv func(string) string) bool {
	return getenv("CI") != "" || getenv("FABRICA_CI") != ""
}

// LocateTools resolves each tool name to a path or returns a *ToolNotFoundError.
func LocateTools(lookPath func(string) (string, error), getenv func(string) string, names ...string) (map[string]string, error) {
	paths := make(map[string]string, len(names))
	for _, n := range names {
		p, err := lookPath(n)
		if err != nil {
			return nil, &ToolNotFoundError{Tool: n, Strict: InCI(getenv)}
		}
		paths[n] = p
	}
	return paths, nil
}

// Dataset describes generated TPC-H data and the reference databases built from it.
type Dataset struct {
	Dir        string
	Tables     []Table
	SQLitePath string
	DuckDBPath string
}

// CSVPath returns the path of the generated CSV file of a table.
func (d *Dataset) CSVPath(table string) string {
	return filepath.Join(d.Dir, table+".csv")
}

// PrepareDataset generates TPC-H data with the tpch extension of the pinned DuckDB binary (dbgen), exports it
// to CSV and loads the same CSV into a SQLite and a DuckDB database under dir.
func PrepareDataset(ctx context.Context, dir, sqliteBin, duckdbBin string, scale float64) (*Dataset, error) {
	if scale < MinTPCHScale || scale > MaxTPCHScale {
		return nil, &interfaces.EngineError{Code: interfaces.ErrLimitExceeded, Message: "scale factor must be between 0.01 and 0.1"}
	}
	if strings.ContainsAny(dir, "'\" \n") {
		return nil, &interfaces.EngineError{Code: interfaces.ErrTypeMismatch, Message: "dataset directory must not contain quotes or whitespace"}
	}
	ds := &Dataset{Dir: dir, Tables: TPCHTables(), SQLitePath: filepath.Join(dir, "ref.sqlite"), DuckDBPath: filepath.Join(dir, "ref.duckdb")}
	genDB := filepath.Join(dir, "tpch-gen.duckdb")
	if err := RunCLI(ctx, duckdbBin, genDB, fmt.Sprintf("INSTALL tpch; LOAD tpch; CALL dbgen(sf=%g);", scale)); err != nil {
		return nil, err
	}
	var export, load, ddl strings.Builder
	for _, tb := range ds.Tables {
		export.WriteString(fmt.Sprintf("COPY %s TO '%s' (FORMAT CSV, HEADER false);\n", tb.Name, ds.CSVPath(tb.Name)))
		ddl.WriteString(tb.DDL() + "\n")
		load.WriteString(fmt.Sprintf("COPY %s FROM '%s' (FORMAT CSV, HEADER false);\n", tb.Name, ds.CSVPath(tb.Name)))
	}
	if err := RunCLI(ctx, duckdbBin, genDB, export.String()); err != nil {
		return nil, err
	}
	if err := RunCLI(ctx, duckdbBin, ds.DuckDBPath, ddl.String()+load.String()); err != nil {
		return nil, err
	}
	if err := RunCLI(ctx, sqliteBin, ds.SQLitePath, ddl.String()); err != nil {
		return nil, err
	}
	args := []string{ds.SQLitePath, ".mode csv"}
	for _, tb := range ds.Tables {
		args = append(args, ".import "+ds.CSVPath(tb.Name)+" "+tb.Name)
	}
	if err := RunCLI(ctx, sqliteBin, args...); err != nil {
		return nil, err
	}
	return ds, nil
}

// LoadEngine registers every generated CSV file as a table of the engine.
func LoadEngine(e interfaces.EngineAPI, ds *Dataset) error {
	for _, tb := range ds.Tables {
		if err := registerFile(e, tb, ds.CSVPath(tb.Name)); err != nil {
			return err
		}
	}
	return nil
}

func registerFile(e interfaces.EngineAPI, tb Table, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	r := io.MultiReader(strings.NewReader(tb.Header()), f)
	return e.RegisterCSV(tb.Name, r, tb.Schema())
}

// Header returns the CSV header line the engine requires before the headerless data rows.
func (t Table) Header() string {
	names := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		names[i] = c.Name
	}
	return strings.Join(names, ",") + "\n"
}

// NewSQLiteRunner returns a runner over a SQLite database file.
func NewSQLiteRunner(binary, dbPath string) *ExternalCLIRunner {
	return &ExternalCLIRunner{EngineName: "SQLite", Binary: binary, Args: []string{"-csv", "-noheader", dbPath}}
}

// NewDuckDBRunner returns a runner over a DuckDB database file.
func NewDuckDBRunner(binary, dbPath string) *ExternalCLIRunner {
	return &ExternalCLIRunner{EngineName: "DuckDB", Binary: binary, Args: []string{"-csv", "-noheader", dbPath}}
}

var knownLine = regexp.MustCompile(`^\s*[-*]\s*Q(\d+)\s*:\s*(\S.*)$`)

// ParseKnownMismatches reads the section titled "Known conformance mismatches" of a Markdown document.
// Each entry is a bullet of the form "Q<number>: cause"; it returns the cause by query id.
func ParseKnownMismatches(md string) (map[int]string, error) {
	out := map[int]string{}
	in := false
	found := false
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			if in {
				break
			}
			if strings.TrimSpace(strings.TrimLeft(trimmed, "#")) == KnownMismatchesHeading {
				in = true
				found = true
			}
			continue
		}
		if !in {
			continue
		}
		m := knownLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		id, err := strconv.Atoi(m[1])
		if err != nil || id < 1 || id > TotalTPCHQueries {
			return nil, fmt.Errorf("%w: query id out of range", ErrKnownMismatchList)
		}
		if _, dup := out[id]; dup {
			return nil, fmt.Errorf("%w: duplicate query id %d", ErrKnownMismatchList, id)
		}
		out[id] = strings.TrimSpace(m[2])
	}
	if !found {
		return nil, fmt.Errorf("%w: section %q not found", ErrKnownMismatchList, KnownMismatchesHeading)
	}
	return out, nil
}

// LoadKnownMismatches reads and parses the known mismatch section of the Markdown file at path.
func LoadKnownMismatches(path string) (map[int]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > MaxKnownMismatchFileBytes {
		return nil, &interfaces.EngineError{Code: interfaces.ErrLimitExceeded, Message: "known mismatch file too large"}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseKnownMismatches(string(data))
}
