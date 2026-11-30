package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	gormschema "gorm.io/gorm/schema"
)

func TestLLMCallIndexColumnTypes(t *testing.T) {
	model, err := gormschema.Parse(&LLMCallIndex{}, &sync.Map{}, gormschema.NamingStrategy{})
	require.NoError(t, err)
	expected := map[string]string{
		"created_at":      "datetime(3)",
		"input_tokens":    "bigint",
		"output_tokens":   "bigint",
		"cache_tokens":    "bigint",
		"uncached_tokens": "bigint",
		"ttfb_ms":         "bigint",
		"first_token_ms":  "bigint",
		"http_status":     "int",
		"request_bytes":   "bigint",
		"response_bytes":  "bigint",
		"file_count":      "int",
	}
	for column, want := range expected {
		field := model.LookUpField(column)
		require.NotNil(t, field, column)
		require.Equal(t, want, string(field.DataType), column)
	}
}

func TestNormalizeMySQLDSN(t *testing.T) {
	out, err := normalizeMySQLDSN("user:pass@tcp(127.0.0.1:3306)/nanollm?charset=latin1&parseTime=false&loc=Local&time_zone=%27Asia%2FShanghai%27")
	require.NoError(t, err)
	cfg, err := mysql.ParseDSN(out)
	require.NoError(t, err)
	require.True(t, cfg.ParseTime)
	require.Equal(t, time.UTC, cfg.Loc)
	require.Contains(t, out, "charset=utf8mb4")
	require.NotContains(t, out, "latin1")
	require.Equal(t, "'UTC'", cfg.Params["time_zone"])
}

func TestNormalizeMySQLDSNBare(t *testing.T) {
	out, err := normalizeMySQLDSN("nanollm:REPLACE_ME@tcp(127.0.0.1:3306)/nanollm")
	require.NoError(t, err)
	cfg, err := mysql.ParseDSN(out)
	require.NoError(t, err)
	require.True(t, cfg.ParseTime)
	require.Equal(t, time.UTC, cfg.Loc)
	require.Contains(t, out, "charset=utf8mb4")
	require.Equal(t, "'UTC'", cfg.Params["time_zone"])
}

func TestClipError(t *testing.T) {
	require.Equal(t, "short", clipError("short"))
	long := make([]byte, maxErrorLen+10)
	for i := range long {
		long[i] = 'x'
	}
	require.Len(t, clipError(string(long)), maxErrorLen)
}

func TestClipErrorUTF8(t *testing.T) {
	prefix := strings.Repeat("x", maxErrorLen-1)
	got := clipError(prefix + "世")
	require.True(t, utf8.ValidString(got))
	require.LessOrEqual(t, len(got), maxErrorLen)
	require.Equal(t, prefix, got)
}

type adminExplainRow struct {
	Type  string
	Key   string
	Rows  int64
	Extra string
}

// TestAdminDistinctPlanMySQL pins the bounded filter-option query to its
// covering (created_at, model) index. Removing either the composite index or
// the FORCE INDEX clause makes this test fail instead of silently regressing
// to a near-full dimension-index scan as table statistics change.
func TestAdminDistinctPlanMySQL(t *testing.T) {
	rawDSN := os.Getenv("NANOLLM_TEST_MYSQL_DSN")
	if rawDSN == "" {
		t.Skip("set NANOLLM_TEST_MYSQL_DSN to a disposable MySQL 8.x database to run this SQL integration test")
	}
	dsn, err := normalizeMySQLDSN(rawDSN)
	require.NoError(t, err)
	db, err := gorm.Open(gormmysql.Open(dsn), &gorm.Config{
		NowFunc: func() time.Time { return time.Now().UTC() },
		Logger:  gormlogger.Default.LogMode(gormlogger.Silent),
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(&LLMCallIndex{}))
	require.NoError(t, db.Exec("DELETE FROM llm_call_index").Error)

	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	rows := make([]LLMCallIndex, 10_000)
	for i := range rows {
		rows[i] = LLMCallIndex{
			ID: fmt.Sprintf("%026d", i+1), CreatedAt: base.AddDate(0, 0, -(i % 90)),
			Model: fmt.Sprintf("model-%d", i%7), Provider: "p", APIKeyName: "k",
			ResponseMode: responseModeJSON, HTTPStatus: 200,
		}
	}
	require.NoError(t, db.CreateInBatches(&rows, 500).Error)
	require.NoError(t, db.Exec("ANALYZE TABLE llm_call_index").Error)
	f := adminFilter{Bounded: true, From: base.AddDate(0, 0, -7), To: base.Add(time.Hour)}
	names, err := queryDistinct(db, f, "model")
	require.NoError(t, err)
	require.Len(t, names, 7)

	statement := applyAdminFilter(db.Session(&gorm.Session{DryRun: true}).
		Model(&LLMCallIndex{}).Table("llm_call_index FORCE INDEX (idx_llm_call_index_created_model)"), f, "model").
		Distinct().Order("model ASC").Limit(adminDistinctLimit).Pluck("model", &[]string{}).Statement
	var plans []adminExplainRow
	require.NoError(t, db.Raw("EXPLAIN "+statement.SQL.String(), statement.Vars...).Scan(&plans).Error)
	require.Len(t, plans, 1)
	require.Equal(t, "idx_llm_call_index_created_model", plans[0].Key)
	require.Equal(t, "range", plans[0].Type)
	require.Less(t, plans[0].Rows, int64(5_000), "the 7-day window must bound the examined rows; table total is 10,000")
	t.Logf("EXPLAIN after: type=%s key=%s rows=%d extra=%s", plans[0].Type, plans[0].Key, plans[0].Rows, plans[0].Extra)
}

// TestUsageSeriesMetricAveragesMySQL verifies the /usage chart filters against
// a real MySQL instance. It is opt-in because unit tests must not start or
// require a database: set NANOLLM_TEST_MYSQL_DSN to a *disposable* MySQL 8.x
// database (for example a local `docker run mysql:8.4` container). The test
// owns and truncates llm_call_index, so never point it at production.
func TestUsageSeriesMetricAveragesMySQL(t *testing.T) {
	rawDSN := os.Getenv("NANOLLM_TEST_MYSQL_DSN")
	if rawDSN == "" {
		t.Skip("set NANOLLM_TEST_MYSQL_DSN to a disposable MySQL 8.x database to run this SQL integration test")
	}
	dsn, err := normalizeMySQLDSN(rawDSN)
	require.NoError(t, err)
	db, err := gorm.Open(gormmysql.Open(dsn), &gorm.Config{NowFunc: func() time.Time { return time.Now().UTC() }})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(&LLMCallIndex{}))
	require.NoError(t, db.Exec("DELETE FROM llm_call_index").Error)

	base := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	rows := []LLMCallIndex{
		// Measurable SSE sample.
		{CreatedAt: base, Model: "m", Provider: "p", ResponseMode: responseModeSSE, FirstTokenMs: 100, OutputTokens: 10, OutputSpeed: 20, HTTPStatus: 200},
		// SSE with no output tokens: counted for speed, excluded from TTFT.
		{CreatedAt: base.Add(1 * time.Minute), Model: "m", Provider: "p", ResponseMode: responseModeSSE, FirstTokenMs: 300, OutputTokens: 0, OutputSpeed: 40, HTTPStatus: 200},
		// JSON rows are excluded from both averages.
		{CreatedAt: base.Add(2 * time.Minute), Model: "m", Provider: "p", ResponseMode: responseModeJSON, FirstTokenMs: 900, OutputTokens: 10, OutputSpeed: 60, HTTPStatus: 200},
		// Legacy rows (pre-migration or old instances) are excluded.
		{CreatedAt: base.Add(3 * time.Minute), Model: "m", Provider: "p", ResponseMode: "", FirstTokenMs: 5000, OutputTokens: 10, OutputSpeed: 1000, HTTPStatus: 200},
		// Measurable NDJSON sample.
		{CreatedAt: base.Add(4 * time.Minute), Model: "m", Provider: "p", ResponseMode: responseModeNDJSON, FirstTokenMs: 600, OutputTokens: 5, OutputSpeed: 100, HTTPStatus: 200},
	}
	for i := range rows {
		rows[i].ID = fmt.Sprintf("test-call-%02d", i)
	}
	require.NoError(t, db.Create(&rows).Error)

	f := adminFilter{Bounded: true, Bucket: "hour", From: base.Add(-time.Hour), To: base.Add(time.Hour)}
	buckets, err := queryUsageSeries(db, f)
	require.NoError(t, err)
	require.Len(t, buckets, 1)
	got := buckets[0]
	require.Equal(t, int64(5), got.Calls)
	// TTFT: only the two sse/ndjson rows with output_tokens > 0: (100+600)/2.
	require.InDelta(t, 350, got.FirstTokenMs, 0.001)
	// Speed: every non-zero sse/ndjson row: (20+40+100)/3.
	require.InDelta(t, 160.0/3, got.OutputSpeed, 0.001)
}
