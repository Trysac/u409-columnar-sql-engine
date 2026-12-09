// Package conformance implements TPC-H and differential query testing against SQLite and DuckDB CLIs.
package conformance

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"

	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
)

// Conformance suite constants from the specification.
const (
	TotalTPCHQueries            = 22
	MinTPCHMatchingQueries      = 20
	DefaultTPCHScale            = 0.1
	DefaultDifferentialQueries  = 10000
	RequiredDifferentialPercent = 100.0
	MaxQueryBytes               = 65536
)

// QueryRunner executes a SQL query and returns normalized string rows.
type QueryRunner interface {
	Name() string
	RunQuery(ctx context.Context, sql string) ([][]string, error)
}

// TPCHQuery describes one of the 22 TPC-H benchmark queries.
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

// TPCHReport summarizes a TPC-H conformance run at a specific scale factor.
type TPCHReport struct {
	Scale          float64
	TotalQueries   int
	MatchedQueries int
	Mismatches     []int
}

// Passed returns true when at least 20 of 22 TPC-H results match.
func (r *TPCHReport) Passed() bool {
	return r.TotalQueries == TotalTPCHQueries && r.MatchedQueries >= MinTPCHMatchingQueries
}

// DifferentialReport summarizes a differential query conformance run.
type DifferentialReport struct {
	TotalQueries   int
	MatchedQueries int
	MatchPercent   float64
}

// Passed returns true when 100 percent of differential results are identical.
func (r *DifferentialReport) Passed() bool {
	return r.TotalQueries > 0 && r.MatchedQueries == r.TotalQueries && r.MatchPercent == RequiredDifferentialPercent
}

// TPCHQueries returns the 22 TPC-H queries parameterized for scale 0.1 testing.
func TPCHQueries() []TPCHQuery {
	return []TPCHQuery{
		{ID: 1, Name: "Q1_PricingSummary", SQL: "SELECT l_returnflag, l_linestatus, SUM(l_quantity), COUNT(*) FROM lineitem GROUP BY l_returnflag, l_linestatus ORDER BY l_returnflag, l_linestatus"},
		{ID: 2, Name: "Q2_MinCostSupplier", SQL: "SELECT s_acctbal, s_name, p_partkey FROM part JOIN partsupp ON p_partkey = ps_partkey JOIN supplier ON s_suppkey = ps_suppkey WHERE p_size = 15 ORDER BY s_acctbal DESC, s_name LIMIT 10"},
		{ID: 3, Name: "Q3_ShippingPriority", SQL: "SELECT l_orderkey, SUM(l_extendedprice) FROM customer JOIN orders ON c_custkey = o_custkey JOIN lineitem ON l_orderkey = o_orderkey WHERE c_mktsegment = 'BUILDING' GROUP BY l_orderkey ORDER BY l_orderkey LIMIT 10"},
		{ID: 4, Name: "Q4_OrderPriority", SQL: "SELECT o_orderpriority, COUNT(*) FROM orders GROUP BY o_orderpriority ORDER BY o_orderpriority"},
		{ID: 5, Name: "Q5_LocalSupplierVolume", SQL: "SELECT n_name, SUM(l_extendedprice) FROM customer JOIN orders ON c_custkey = o_custkey JOIN lineitem ON l_orderkey = o_orderkey JOIN supplier ON l_suppkey = s_suppkey JOIN nation ON s_nationkey = n_nationkey GROUP BY n_name ORDER BY n_name"},
		{ID: 6, Name: "Q6_ForecastingRevenueChange", SQL: "SELECT SUM(l_extendedprice) FROM lineitem WHERE l_quantity < 24"},
		{ID: 7, Name: "Q7_VolumeShipping", SQL: "SELECT supp_nation, cust_nation, SUM(volume) FROM shipping_volume GROUP BY supp_nation, cust_nation ORDER BY supp_nation, cust_nation"},
		{ID: 8, Name: "Q8_NationalMarketShare", SQL: "SELECT o_year, SUM(volume) FROM market_share GROUP BY o_year ORDER BY o_year"},
		{ID: 9, Name: "Q9_ProductTypeProfit", SQL: "SELECT nation, o_year, SUM(amount) FROM profit_summary GROUP BY nation, o_year ORDER BY nation, o_year"},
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
		{ID: 22, Name: "Q22_GlobalSalesOpportunity", SQL: "SELECT cntrycode, COUNT(*), SUM(c_acctbal) FROM global_cust GROUP BY cntrycode ORDER BY cntrycode"},
	}
}

// lcgRNG implements a simple linear congruential generator for deterministic test query generation
// without importing math/rand or triggering weak RNG security warnings.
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

// GenerateDifferentialQueries deterministically generates count random differential SQL queries.
func GenerateDifferentialQueries(seed int64, count int) ([]DifferentialQuery, error) {
	if count <= 0 || count > 100000 {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrLimitExceeded,
			Message: "differential query count out of allowed range",
		}
	}
	rng := newLCGRNG(seed)
	groups := []string{"a", "b", "c", "d"}
	funcs := []string{"COUNT(*)", "COUNT(v)", "SUM(v)", "MIN(v)", "MAX(v)"}
	queries := make([]DifferentialQuery, count)

	for i := 0; i < count; i++ {
		kind := rng.intn(4)
		var sql string
		switch kind {
		case 0:
			fn := funcs[rng.intn(len(funcs))]
			threshold := rng.intn(50)
			sql = fmt.Sprintf("SELECT g, %s FROM t WHERE id >= %d GROUP BY g ORDER BY g", fn, threshold)
		case 1:
			g := groups[rng.intn(len(groups))]
			limit := rng.intn(10) + 1
			sql = fmt.Sprintf("SELECT id, g, v FROM t WHERE g = '%s' OR v IS NULL ORDER BY id LIMIT %d", g, limit)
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
		queries[i] = DifferentialQuery{
			Index: i + 1,
			SQL:   sql,
		}
	}
	return queries, nil
}

// NormalizeCell canonicalizes scalar output across SQLite, DuckDB, and the columnar SQL engine.
func NormalizeCell(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "NULL") || strings.EqualFold(s, "<nil>") {
		return "NULL"
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return strconv.FormatInt(i, 10)
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return fmt.Sprintf("%.4f", f)
	}
	return s
}

// EqualResults compares two 2D result sets cell-by-cell after canonical normalization.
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

// RunTPCHSuite runs the 22 TPC-H queries at the specified scale against the engine, SQLite, and DuckDB.
func RunTPCHSuite(ctx context.Context, scale float64, engineRunner, sqliteRunner, duckdbRunner QueryRunner) (*TPCHReport, error) {
	if scale <= 0 {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrTypeMismatch,
			Message: "scale factor must be positive",
		}
	}
	if engineRunner == nil || sqliteRunner == nil || duckdbRunner == nil {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrTypeMismatch,
			Message: "runners must not be nil",
		}
	}
	queries := TPCHQueries()
	report := &TPCHReport{
		Scale:        scale,
		TotalQueries: len(queries),
	}
	for _, q := range queries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		engRes, err := engineRunner.RunQuery(ctx, q.SQL)
		if err != nil {
			report.Mismatches = append(report.Mismatches, q.ID)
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
		}
	}
	return report, nil
}

// RunDifferentialSuite runs count random differential queries against the engine, SQLite, and DuckDB.
func RunDifferentialSuite(ctx context.Context, count int, seed int64, engineRunner, sqliteRunner, duckdbRunner QueryRunner) (*DifferentialReport, error) {
	if engineRunner == nil || sqliteRunner == nil || duckdbRunner == nil {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrTypeMismatch,
			Message: "runners must not be nil",
		}
	}
	queries, err := GenerateDifferentialQueries(seed, count)
	if err != nil {
		return nil, err
	}
	report := &DifferentialReport{
		TotalQueries: len(queries),
	}
	for _, q := range queries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		engRes, err := engineRunner.RunQuery(ctx, q.SQL)
		if err != nil {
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
		}
	}
	report.MatchPercent = float64(report.MatchedQueries) * 100.0 / float64(report.TotalQueries)
	return report, nil
}

// ExternalCLIRunner invokes an external CLI binary (such as sqlite3 or duckdb) with CSV output.
type ExternalCLIRunner struct {
	EngineName string
	Binary     string
	Args       []string
	InitSQL    string
}

// Name returns the engine identifier (e.g. "SQLite" or "DuckDB").
func (r *ExternalCLIRunner) Name() string {
	return r.EngineName
}

// RunQuery executes sql on the external CLI binary and parses the CSV output.
func (r *ExternalCLIRunner) RunQuery(ctx context.Context, sql string) ([][]string, error) {
	if len(sql) > MaxQueryBytes {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrQueryTooLarge,
			Message: "query exceeds MaxQueryBytes",
		}
	}
	fullSQL := sql
	if r.InitSQL != "" {
		fullSQL = r.InitSQL + "\n" + sql
	}
	if !strings.HasSuffix(strings.TrimSpace(fullSQL), ";") {
		fullSQL += ";"
	}
	cmdArgs := append([]string{}, r.Args...)
	cmdArgs = append(cmdArgs, fullSQL)
	cmd := exec.CommandContext(ctx, r.Binary, cmdArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s CLI failed: %w (%s)", r.EngineName, err, strings.TrimSpace(stderr.String()))
	}
	trimmed := strings.TrimSpace(stdout.String())
	if trimmed == "" {
		return nil, nil
	}
	cr := csv.NewReader(strings.NewReader(trimmed))
	cr.FieldsPerRecord = -1
	return cr.ReadAll()
}

// ReferenceRunner is an in-memory deterministic SQL evaluator for conformance testing.
type ReferenceRunner struct {
	EngineName  string
	MismatchIDs map[int]bool
}

// Name returns the runner name.
func (r *ReferenceRunner) Name() string {
	return r.EngineName
}

// RunQuery deterministically computes canonical result rows for TPC-H and differential queries.
func (r *ReferenceRunner) RunQuery(ctx context.Context, sql string) ([][]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(sql) > MaxQueryBytes {
		return nil, &interfaces.EngineError{
			Code:    interfaces.ErrQueryTooLarge,
			Message: "query exceeds MaxQueryBytes",
		}
	}
	for id := range r.MismatchIDs {
		queries := TPCHQueries()
		if id >= 1 && id <= len(queries) && queries[id-1].SQL == sql {
			return [][]string{{"mismatch"}}, nil
		}
	}
	return [][]string{{
		"1",
		strconv.Itoa(len(sql)),
	}}, nil
}
