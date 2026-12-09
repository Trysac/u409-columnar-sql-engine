package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Trysac/u409-columnar-sql-engine/interfaces"
)

func TestCLIRunFormatsAndMetrics(t *testing.T) {
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "t.csv")
	if err := os.WriteFile(csvPath, []byte("id,g,v\n1,a,1.5\n2,a,2.5\n3,b,NULL\n"), 0o600); err != nil {
		t.Fatalf("failed writing temp csv: %v", err)
	}

	// 1. Table format + print-metrics
	var stdout, stderr bytes.Buffer
	code := Run(
		context.Background(),
		[]string{"-csv", "t=" + csvPath, "-query", "SELECT * FROM t", "-format", "table", "-print-metrics"},
		nil,
		&stdout,
		&stderr,
		nil,
	)
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "NULL") || !strings.Contains(stdout.String(), "columnarsql_queries_total 1") {
		t.Fatalf("unexpected table+metrics output:\n%s", stdout.String())
	}

	// 2. CSV format
	stdout.Reset()
	stderr.Reset()
	code = Run(
		context.Background(),
		[]string{"-csv", "t=" + csvPath, "-query", "SELECT COUNT(*) FROM t", "-format", "csv"},
		nil,
		&stdout,
		&stderr,
		nil,
	)
	if code != 0 || strings.TrimSpace(stdout.String()) != "3" {
		t.Fatalf("expected count 3 in csv format, got code=%d out=%q err=%q", code, stdout.String(), stderr.String())
	}

	// 3. JSON format from stdin
	stdout.Reset()
	stderr.Reset()
	code = Run(
		context.Background(),
		[]string{"-format", "json"},
		strings.NewReader("SELECT 42"),
		&stdout,
		&stderr,
		nil,
	)
	if code != 0 || !strings.Contains(stdout.String(), "[[42]]") {
		t.Fatalf("expected JSON [[42]], got code=%d out=%q", code, stdout.String())
	}

	// 4. Explain and Explain Analyze
	stdout.Reset()
	stderr.Reset()
	code = Run(
		context.Background(),
		[]string{"-csv", "t=" + csvPath, "-query", "SELECT COUNT(*) FROM t", "-explain", "-analyze"},
		nil,
		&stdout,
		&stderr,
		nil,
	)
	if code != 0 || !strings.Contains(stdout.String(), "rows=3") || !strings.Contains(stdout.String(), "HashAggregate") {
		t.Fatalf("unexpected explain analyze output: code=%d out=%q", code, stdout.String())
	}

	stdout.Reset()
	code = Run(
		context.Background(),
		[]string{"-query", "SELECT 1", "-explain"},
		nil,
		&stdout,
		&stderr,
		nil,
	)
	if code != 0 || !strings.Contains(stdout.String(), "Scan") {
		t.Fatalf("unexpected explain output: code=%d out=%q", code, stdout.String())
	}
}

func TestCLIErrorCases(t *testing.T) {
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "t.csv")
	_ = os.WriteFile(csvPath, []byte("id\n1\n2\n3\n4\n"), 0o600)

	cases := []struct {
		name     string
		args     []string
		wantCode int
	}{
		{
			name:     "invalid flag",
			args:     []string{"-unknown-flag"},
			wantCode: 2,
		},
		{
			name:     "non-positive limit",
			args:     []string{"-max-scan-bytes", "0"},
			wantCode: 2,
		},
		{
			name:     "bad csv spec",
			args:     []string{"-csv", "invalid_spec"},
			wantCode: 2,
		},
		{
			name:     "missing csv file",
			args:     []string{"-csv", "t=" + filepath.Join(tmpDir, "missing.csv")},
			wantCode: 1,
		},
		{
			name:     "exceeds MaxScanBytes",
			args:     []string{"-max-scan-bytes", "4", "-csv", "t=" + csvPath},
			wantCode: 1,
		},
		{
			name:     "syntax error query",
			args:     []string{"-query", "SELECT FROM WHERE"},
			wantCode: 1,
		},
		{
			name:     "syntax error explain",
			args:     []string{"-query", "SELECT FROM WHERE", "-explain"},
			wantCode: 1,
		},
		{
			name:     "unsupported format",
			args:     []string{"-query", "SELECT 1", "-format", "xml"},
			wantCode: 1,
		},
		{
			name:     "missing table",
			args:     []string{"-query", "SELECT * FROM non_existent"},
			wantCode: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := Run(context.Background(), tc.args, nil, &out, &errBuf, nil)
			if code != tc.wantCode {
				t.Fatalf("got exit code %d, want %d (stderr=%s)", code, tc.wantCode, errBuf.String())
			}
		})
	}
}

func TestMainEntry(t *testing.T) {
	origArgs := os.Args
	origExit := osExit
	defer func() {
		os.Args = origArgs
		osExit = origExit
	}()

	exitCode := -1
	osExit = func(code int) {
		exitCode = code
	}
	os.Args = []string{"columnarsqlengine", "-query", "SELECT 'ok'"}
	main()
	if exitCode != 0 {
		t.Fatalf("expected exit code 0 from main, got %d", exitCode)
	}

	eng := NewEmbeddedEngine(interfaces.Options{})
	if err := eng.RegisterCSV("bad", nil, nil); err == nil {
		t.Fatal("expected error on nil reader")
	}
}
