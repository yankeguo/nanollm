package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
)

const adminDistinctLimit = 200
const maxAdminNumericOffset int64 = 10000

var (
	errAdminPageOutOfRange = errors.New("page exceeds total pages")
	errAdminPageTooDeep    = errors.New("numeric page is in the deep middle; use before/after cursors")
)

type usageBucket struct {
	Bucket       string
	Calls        int64
	Input        int64
	Output       int64
	Cache        int64
	Uncached     int64
	FirstTokenMs float64
	OutputSpeed  float64
}

type callListRow struct {
	ID           string    `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	Model        string    `json:"model"`
	Provider     string    `json:"provider"`
	APIKeyName   string    `json:"api_key_name"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	CacheTokens  int64     `json:"cache_tokens"`
	ResponseMode string    `json:"response_mode"`
	TTFBMs       int64     `json:"ttfb_ms"`
	FirstTokenMs int64     `json:"first_token_ms"`
	OutputSpeed  float64   `json:"output_speed"`
	HTTPStatus   int       `json:"http_status"`
	Error        string    `json:"error"`
	S3Missing    bool      `json:"s3_missing"`
	HasDetail    bool      `json:"has_detail"`
	DetailURL    string    `json:"detail_url"`
}

// outcomeSQL maps an outcome filter to a WHERE clause. The four outcomes
// partition llm_call_index: ok (2xx, no upstream error), canceled (client disconnected,
// before or after the response started), no_response (no HTTP status ever
// arrived, e.g. transport failure), error (anything else with an HTTP
// status: 4xx/5xx, rewrite failures, mid-stream copy errors).
func outcomeSQL(outcome string) (string, []any) {
	switch outcome {
	case "ok":
		return "http_status >= ? AND http_status < ? AND (error = '' OR error IS NULL)", []any{200, 300}
	case "canceled":
		return "error = ?", []any{errCanceled}
	case "no_response":
		return "http_status = ? AND (error IS NULL OR error != ?)", []any{0, errCanceled}
	case "error":
		return "http_status != ? AND (error IS NULL OR error != ?) AND (http_status < ? OR http_status >= ? OR (error IS NOT NULL AND error != ''))", []any{0, errCanceled, 200, 300}
	default:
		return "", nil
	}
}

func adminFilterSQL(f adminFilter, skip string) (string, []any) {
	var b strings.Builder
	var args []any
	if f.Bounded {
		b.WriteString(" AND created_at >= ? AND created_at < ?")
		args = append(args, f.From, f.To)
	}
	if f.Model != "" && skip != "model" {
		b.WriteString(" AND model = ?")
		args = append(args, f.Model)
	}
	if f.Provider != "" && skip != "provider" {
		b.WriteString(" AND provider = ?")
		args = append(args, f.Provider)
	}
	if f.APIKey != "" && skip != "api_key_name" {
		b.WriteString(" AND api_key_name = ?")
		args = append(args, f.APIKey)
	}
	if clause, cargs := outcomeSQL(f.Outcome); clause != "" {
		b.WriteString(" AND (")
		b.WriteString(clause)
		b.WriteString(")")
		args = append(args, cargs...)
	}
	return b.String(), args
}

func applyAdminFilter(q *gorm.DB, f adminFilter, skip string) *gorm.DB {
	sql, args := adminFilterSQL(f, skip)
	if sql == "" {
		return q
	}
	return q.Where(strings.TrimPrefix(sql, " AND "), args...)
}

// Usage chart averages include only measurable samples. Both exclude JSON,
// incomplete, and legacy rows via response_mode; TTFT additionally requires
// output tokens so usage-less/zero-output streams cannot skew latency. These
// expressions are constants so their filter contract is unit-tested without a
// database (see TestUsageMetricSQLContract). Legacy rows are not read.
const (
	usageTTFTAvgSQL  = `AVG(CASE WHEN response_mode IN ('sse', 'ndjson') AND output_tokens > 0 THEN NULLIF(first_token_ms, 0) END)`
	usageSpeedAvgSQL = `AVG(CASE WHEN response_mode IN ('sse', 'ndjson') THEN NULLIF(output_speed, 0) END)`
	usageSeriesSQL   = `SELECT DATE_FORMAT(created_at, ?) AS bucket,
       COUNT(*) AS calls,
       COALESCE(SUM(input_tokens), 0) AS input,
       COALESCE(SUM(output_tokens), 0) AS output,
       COALESCE(SUM(cache_tokens), 0) AS cache,
       COALESCE(SUM(uncached_tokens), 0) AS uncached,
       COALESCE(` + usageTTFTAvgSQL + `, 0) AS first_token_ms,
       COALESCE(` + usageSpeedAvgSQL + `, 0) AS output_speed
FROM llm_call_index
WHERE 1=1`
	usageTotalsSQL = `SELECT COUNT(*) AS calls,
       COALESCE(SUM(input_tokens), 0) AS input,
       COALESCE(SUM(output_tokens), 0) AS output,
       COALESCE(SUM(cache_tokens), 0) AS cache,
       COALESCE(SUM(uncached_tokens), 0) AS uncached,
       COALESCE(` + usageTTFTAvgSQL + `, 0) AS first_token
FROM llm_call_index
WHERE 1=1`
)

func queryUsageSeries(db *gorm.DB, f adminFilter) ([]usageBucket, error) {
	extra, extraArgs := adminFilterSQL(f, "")
	args := append([]any{bucketSQLFormat(f.Bucket)}, extraArgs...)
	var rows []usageBucket
	err := db.Raw(usageSeriesSQL+extra+`
GROUP BY bucket
ORDER BY bucket`, args...).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func queryUsageTotals(db *gorm.DB, f adminFilter) (usageTotals, error) {
	extra, args := adminFilterSQL(f, "")
	var totals usageTotals
	err := db.Raw(usageTotalsSQL+extra, args...).Scan(&totals).Error
	return totals, err
}

func queryFilterOptions(db *gorm.DB, f adminFilter) (filterOptions, error) {
	var opts filterOptions
	var err error
	opts.Models, err = queryDistinct(db, f, "model")
	if err != nil {
		return opts, err
	}
	opts.Providers, err = queryDistinct(db, f, "provider")
	if err != nil {
		return opts, err
	}
	opts.Keys, err = queryDistinct(db, f, "api_key_name")
	return opts, err
}

func queryDistinct(db *gorm.DB, f adminFilter, col string) ([]string, error) {
	var windowIndex string
	switch col {
	case "model":
		windowIndex = "idx_llm_call_index_created_model"
	case "provider":
		windowIndex = "idx_llm_call_index_created_provider"
	case "api_key_name":
		windowIndex = "idx_llm_call_index_created_api_key"
	default:
		return nil, nil
	}
	q := db.Model(&LLMCallIndex{})
	if f.Bounded && db.Dialector.Name() == "mysql" {
		// Without a covering window index MySQL may prefer the dimension index
		// to avoid filesort and filter almost the whole table by created_at.
		// The col whitelist above makes this table/index interpolation safe.
		q = q.Table("llm_call_index FORCE INDEX (" + windowIndex + ")")
	}
	var names []string
	err := applyAdminFilter(q, f, col).
		Distinct().
		Order(col+" ASC").
		Limit(adminDistinctLimit).
		Pluck(col, &names).Error
	return names, err
}

const callListSelect = "id, created_at, model, provider, api_key_name, input_tokens, output_tokens, cache_tokens, response_mode, ttfb_ms, first_token_ms, output_speed, http_status, error, s3_missing, (s3_prefix != '') AS has_detail"

type adminNumericPagePlan struct {
	TotalPages int64
	Offset     int
	Limit      int
	Ascending  bool
}

// planAdminNumericPage chooses the cheaper end of the ordered index. Head pages
// scan descending from newest; tail pages scan ascending from oldest and are
// reversed afterwards. Both ends are capped, while an unbounded deep-middle
// OFFSET is rejected in favour of the existing keyset contract.
func planAdminNumericPage(total, page int64, limit int) (adminNumericPagePlan, error) {
	if total == 0 && page == 1 {
		return adminNumericPagePlan{}, nil
	}
	totalPages := (total + int64(limit) - 1) / int64(limit)
	if page < 1 || page > totalPages {
		return adminNumericPagePlan{}, errAdminPageOutOfRange
	}
	headOffset := (page - 1) * int64(limit)
	tailOffset := max(total-page*int64(limit), 0)
	pageRows := min(int64(limit), total-headOffset)
	plan := adminNumericPagePlan{TotalPages: totalPages, Limit: int(pageRows)}
	switch {
	case headOffset <= tailOffset && headOffset < maxAdminNumericOffset:
		plan.Offset = int(headOffset)
	case tailOffset+pageRows <= maxAdminNumericOffset:
		plan.Offset = int(tailOffset)
		plan.Ascending = true
	default:
		return adminNumericPagePlan{}, errAdminPageTooDeep
	}
	return plan, nil
}

func listCallsPage(db *gorm.DB, f adminFilter, page int64, limit int) (rows []callListRow, total, totalPages int64, err error) {
	q := applyAdminFilter(db.Model(&LLMCallIndex{}), f, "")
	if err = q.Count(&total).Error; err != nil {
		return nil, 0, 0, err
	}
	plan, err := planAdminNumericPage(total, page, limit)
	if err != nil {
		return nil, 0, 0, err
	}
	totalPages = plan.TotalPages
	if total == 0 {
		return []callListRow{}, 0, 0, nil
	}
	order := "id DESC"
	if plan.Ascending {
		order = "id ASC"
	}
	err = q.Select(callListSelect).Order(order).Offset(plan.Offset).Limit(plan.Limit).Find(&rows).Error
	if err != nil {
		return nil, 0, 0, err
	}
	if plan.Ascending {
		slices.Reverse(rows)
	}
	return rows, total, totalPages, nil
}

// listCalls fetches one keyset page plus a single lookahead row. ULIDs are the
// primary key and sort lexicographically in creation order. Reverse navigation
// reads the nearest newer rows in ascending order, then restores descending
// display order; this avoids both COUNT and OFFSET in either direction.
func listCalls(db *gorm.DB, f adminFilter, before, after string, limit int) (rows []callListRow, hasNewer, hasOlder bool, err error) {
	q := applyAdminFilter(db.Model(&LLMCallIndex{}), f, "")
	switch {
	case before != "":
		q = q.Where("id < ?", before).Order("id DESC")
	case after != "":
		q = q.Where("id > ?", after).Order("id ASC")
	default:
		q = q.Order("id DESC")
	}
	err = q.Select(callListSelect).Limit(limit + 1).Find(&rows).Error
	if err != nil {
		return nil, false, false, err
	}
	extra := len(rows) > limit
	if extra {
		rows = rows[:limit]
	}
	if after != "" {
		slices.Reverse(rows)
	}
	hasNewer = before != "" || (after != "" && extra)
	hasOlder = (len(rows) > 0 && after != "") || extra
	return rows, hasNewer, hasOlder, nil
}

func bucketSQLFormat(bucket string) string {
	switch bucket {
	case "hour":
		return "%Y-%m-%d %H:00"
	case "week":
		return "%x-W%v"
	default:
		return "%Y-%m-%d"
	}
}

func truncateToBucket(t time.Time, bucket string) time.Time {
	t = t.UTC()
	switch bucket {
	case "hour":
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.UTC)
	case "week":
		wd := t.Weekday()
		off := int(wd - time.Monday)
		if wd == time.Sunday {
			off = 6
		}
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		return day.AddDate(0, 0, -off)
	default:
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
}

func nextBucket(t time.Time, bucket string) time.Time {
	switch bucket {
	case "hour":
		return t.Add(time.Hour)
	case "week":
		return t.AddDate(0, 0, 7)
	default:
		return t.AddDate(0, 0, 1)
	}
}

func bucketLabel(t time.Time, bucket string) string {
	t = t.UTC()
	switch bucket {
	case "hour":
		return t.Format("2006-01-02 15:00")
	case "week":
		y, w := t.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", y, w)
	default:
		return t.Format("2006-01-02")
	}
}

func fillUsageBuckets(win adminWindow, rows []usageBucket) []usageBucket {
	byLabel := make(map[string]usageBucket, len(rows))
	for _, r := range rows {
		byLabel[r.Bucket] = r
	}
	if win.From.IsZero() || !win.To.After(win.From) {
		return rows
	}
	var out []usageBucket
	for t := truncateToBucket(win.From, win.Bucket); t.Before(win.To); t = nextBucket(t, win.Bucket) {
		label := bucketLabel(t, win.Bucket)
		if b, ok := byLabel[label]; ok {
			out = append(out, b)
		} else {
			out = append(out, usageBucket{Bucket: label})
		}
	}
	return out
}
