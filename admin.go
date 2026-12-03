package main

import (
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

const adminPageSize = 50

// adminLoginFailDelay slows failed password attempts to damp online brute force.
// A single global slot per Server bounds delayed unauthenticated failures to one
// goroutine; no client IP or forwarded header is trusted for this accounting.
const adminLoginFailDelay = time.Second

type usageTotals struct {
	Calls      int64   `json:"calls"`
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	Cache      int64   `json:"cache"`
	Uncached   int64   `json:"uncached"`
	FirstToken float64 `json:"first_token"`
}

type usageChart struct {
	Labels      []string  `json:"labels"`
	Calls       []int64   `json:"calls"`
	Input       []int64   `json:"input"`
	Output      []int64   `json:"output"`
	Cache       []int64   `json:"cache"`
	Uncached    []int64   `json:"uncached"`
	FirstToken  []float64 `json:"first_token"`
	OutputSpeed []float64 `json:"output_speed"`
}

func (s *Server) requireDB(w http.ResponseWriter, r *http.Request) bool {
	if s.DB != nil {
		return true
	}
	writeAdminError(w, r, http.StatusServiceUnavailable, "database unavailable")
	return false
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	page := newAdminPageData("login", "nanollm admin — sign in", "", adminFilter{})
	switch r.Method {
	case http.MethodGet:
		if s.adminCookieValid(r) {
			http.Redirect(w, r, "/usage", http.StatusFound)
			return
		}
		s.renderAdmin(w, r, page)
	case http.MethodPost:
		if err := r.ParseForm(); err != nil {
			writeAdminError(w, r, http.StatusBadRequest, "bad form")
			return
		}
		// Serialize the memory-hard derivation independently of the failed-response
		// delay slot. Successful logins can still complete while a failure sleeps.
		var loginOK bool
		select {
		case s.adminLoginScryptSlot <- struct{}{}:
			func() {
				defer func() { <-s.adminLoginScryptSlot }()
				loginOK = s.checkAdminLogin(r.Form.Get("username"), r.Form.Get("password"))
			}()
		case <-r.Context().Done():
			return
		}
		if !loginOK {
			select {
			case s.adminLoginFailureSlot <- struct{}{}:
				defer func() { <-s.adminLoginFailureSlot }()
				time.Sleep(adminLoginFailDelay)
				page.LoginError = "invalid username or password"
				s.renderAdminStatus(w, r, page, http.StatusUnauthorized)
			default:
				writeAdminError(w, r, http.StatusTooManyRequests, "too many failed login attempts")
			}
			return
		}
		s.setAdminCookie(w, r)
		http.Redirect(w, r, "/usage", http.StatusFound)
	default:
		writeAdminError(w, r, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	if !s.adminCookieValid(r) {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if !adminLogoutSameOrigin(r) {
		writeAdminError(w, r, http.StatusForbidden, "cross-site logout rejected")
		return
	}
	s.clearAdminCookie(w, r)
	http.Redirect(w, r, "/login", http.StatusFound)
}

func (s *Server) handleAdminUsage(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w, r) {
		return
	}
	f := parseAdminFilter(r.URL.Query(), time.Now().UTC(), "usage")
	series, err := queryUsageSeries(s.DB, f)
	if err != nil {
		log.Println("admin usage series:", err)
		writeAdminError(w, r, http.StatusInternalServerError, "query failed")
		return
	}
	totals, err := queryUsageTotals(s.DB, f)
	if err != nil {
		log.Println("admin usage totals:", err)
		writeAdminError(w, r, http.StatusInternalServerError, "query failed")
		return
	}
	opts, err := queryFilterOptions(s.DB, f)
	if err != nil {
		log.Println("admin usage options:", err)
		writeAdminError(w, r, http.StatusInternalServerError, "query failed")
		return
	}
	chartSeries := series
	if f.Bounded {
		chartSeries = fillUsageBuckets(f.window(), series)
	}
	chart := usageChart{
		Labels:      make([]string, 0, len(chartSeries)),
		Calls:       make([]int64, 0, len(chartSeries)),
		Input:       make([]int64, 0, len(chartSeries)),
		Output:      make([]int64, 0, len(chartSeries)),
		Cache:       make([]int64, 0, len(chartSeries)),
		Uncached:    make([]int64, 0, len(chartSeries)),
		FirstToken:  make([]float64, 0, len(chartSeries)),
		OutputSpeed: make([]float64, 0, len(chartSeries)),
	}
	for _, b := range chartSeries {
		chart.Labels = append(chart.Labels, b.Bucket)
		chart.Calls = append(chart.Calls, b.Calls)
		chart.Input = append(chart.Input, b.Input)
		chart.Output = append(chart.Output, b.Output)
		chart.Cache = append(chart.Cache, b.Cache)
		chart.Uncached = append(chart.Uncached, b.Uncached)
		chart.FirstToken = append(chart.FirstToken, math.Round(b.FirstTokenMs*10)/10)
		chart.OutputSpeed = append(chart.OutputSpeed, math.Round(b.OutputSpeed*10)/10)
	}
	filter := makeAdminFilterData(f, "usage", opts)
	page := newAdminPageData("usage", "nanollm admin — usage", "usage", f)
	page.Filter = &filter
	page.Totals = &totals
	page.Chart = &chart
	s.renderAdmin(w, r, page)
}

func (s *Server) handleAdminCalls(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w, r) {
		return
	}
	q := r.URL.Query()
	if q.Has("offset") {
		writeAdminError(w, r, http.StatusBadRequest, "offset pagination is not supported; use page or before/after cursors")
		return
	}
	before, after := strings.TrimSpace(q.Get("before")), strings.TrimSpace(q.Get("after"))
	if before != "" && after != "" {
		writeAdminError(w, r, http.StatusBadRequest, "before and after cursors are mutually exclusive")
		return
	}
	for _, cursor := range []string{before, after} {
		if cursor != "" {
			if _, err := ulid.ParseStrict(cursor); err != nil {
				writeAdminError(w, r, http.StatusBadRequest, "invalid ULID cursor")
				return
			}
		}
	}
	f := parseAdminFilter(q, time.Now().UTC(), "calls")
	numeric := before == "" && after == ""
	page := int64(1)
	if q.Has("page") {
		if !numeric {
			writeAdminError(w, r, http.StatusBadRequest, "page and before/after cursors are mutually exclusive")
			return
		}
		raw := strings.TrimSpace(q.Get("page"))
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 1 {
			writeAdminError(w, r, http.StatusBadRequest, "page must be a positive integer")
			return
		}
		page = parsed
	}

	var rows []callListRow
	var prev, next string
	var total, totalPages int64
	var err error
	lv := f.values()
	if numeric {
		rows, total, totalPages, err = listCallsPage(s.DB, f, page, adminPageSize)
		if err == nil {
			lv.Set("page", strconv.FormatInt(page, 10))
			if len(rows) > 0 {
				if page > 1 {
					if _, planErr := planAdminNumericPage(total, page-1, adminPageSize); planErr == nil {
						prev = callsPageURL(f, page-1)
					} else {
						prev = callsCursorURL(f, "", rows[0].ID)
					}
				}
				if page < totalPages {
					if _, planErr := planAdminNumericPage(total, page+1, adminPageSize); planErr == nil {
						next = callsPageURL(f, page+1)
					} else {
						next = callsCursorURL(f, rows[len(rows)-1].ID, "")
					}
				}
			}
		}
	} else {
		var hasNewer, hasOlder bool
		rows, hasNewer, hasOlder, err = listCalls(s.DB, f, before, after, adminPageSize)
		if err == nil {
			if len(rows) > 0 {
				if hasNewer {
					prev = callsCursorURL(f, "", rows[0].ID)
				}
				if hasOlder {
					next = callsCursorURL(f, rows[len(rows)-1].ID, "")
				}
			} else if before != "" && hasNewer {
				// A stale cursor can outlive its rows. Still provide a route back to the
				// nearest newer page without falling back to an unbounded page number.
				prev = callsCursorURL(f, "", before)
			} else if after != "" && hasOlder {
				next = callsCursorURL(f, after, "")
			}
			if before != "" {
				lv.Set("before", before)
			}
			if after != "" {
				lv.Set("after", after)
			}
		}
	}
	if errors.Is(err, errAdminPageOutOfRange) {
		writeAdminError(w, r, http.StatusBadRequest, "page exceeds total pages")
		return
	}
	if errors.Is(err, errAdminPageTooDeep) {
		writeAdminError(w, r, http.StatusBadRequest, "numeric jumps are limited to 10000 rows from either end; use before/after cursors for deep history")
		return
	}
	if err != nil {
		log.Println("admin calls:", err)
		writeAdminError(w, r, http.StatusInternalServerError, "query failed")
		return
	}
	opts, err := queryFilterOptions(s.DB, f)
	if err != nil {
		log.Println("admin calls options:", err)
		writeAdminError(w, r, http.StatusInternalServerError, "query failed")
		return
	}
	detailQuery := lv.Encode()
	if rows == nil {
		rows = []callListRow{}
	}
	for i := range rows {
		rows[i].DetailURL = "/calls/" + rows[i].ID
		if detailQuery != "" {
			rows[i].DetailURL += "?" + detailQuery
		}
	}
	filter := makeAdminFilterData(f, "calls", opts)
	data := newAdminPageData("calls", "nanollm admin — calls", "calls", f)
	data.Filter = &filter
	data.Calls = &adminCallsData{
		Rows: rows, Prev: prev, Next: next, Total: total, TotalPages: totalPages,
		Page: page, PageSize: adminPageSize, MaxOffset: maxAdminNumericOffset,
		BaseURL: callsCursorURL(f, "", ""),
	}
	if !numeric {
		data.Calls.Page = 0
		data.Calls.PageSize = 0
		data.Calls.MaxOffset = 0
	}
	s.renderAdmin(w, r, data)
}

func parseDetailCursor(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if _, err := ulid.ParseStrict(v); err != nil {
		return ""
	}
	return v
}

func (s *Server) handleAdminCall(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w, r) {
		return
	}
	detail, ok := s.loadAdminCallDetail(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := parseAdminFilter(q, time.Now().UTC(), "calls")
	before, after := parseDetailCursor(q.Get("before")), parseDetailCursor(q.Get("after"))
	if before != "" && after != "" {
		before, after = "", ""
	}
	detail.BackURL = callsCursorURL(f, before, after)
	if before == "" && after == "" && q.Has("page") {
		if page, err := strconv.ParseInt(strings.TrimSpace(q.Get("page")), 10, 64); err == nil && page > 0 {
			detail.BackURL = callsPageURL(f, page)
		}
	}
	data := newAdminPageData("detail", "nanollm admin — call "+detail.Call.ID, "calls", f)
	data.Detail = &detail
	s.renderAdmin(w, r, data)
}

const maxAdminMetaBytes = 4 << 20

var errAdminObjectTooLarge = errors.New("stored object exceeds admin read limit")
var errAdminInvalidMetadata = errors.New("invalid metadata")

func readStoreObject(r *http.Request, store CallDetailStore, key string, maxBytes int64) ([]byte, error) {
	body, err := store.Get(r.Context(), key)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, errAdminObjectTooLarge
	}
	return raw, nil
}

func writeAdminError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if acceptsAdminJSON(r) {
		writeJSON(w, status, map[string]string{"error": message})
		return
	}
	http.Error(w, message, status)
}

func writeAdminStoreError(w http.ResponseWriter, r *http.Request, key string, err error) {
	if errors.Is(err, ErrS3Missing) {
		writeAdminError(w, r, http.StatusNotFound, "s3_missing: "+key)
		return
	}
	if errors.Is(err, errAdminObjectTooLarge) {
		writeAdminError(w, r, http.StatusRequestEntityTooLarge, "stored object exceeds admin read limit")
		return
	}
	if errors.Is(err, errAdminInvalidMetadata) {
		// The object read succeeded; its contents are not valid metadata. Never
		// log the JSON error or bytes, which can disclose archived call content.
		log.Println("admin invalid/corrupt metadata:", key)
		writeAdminError(w, r, http.StatusInternalServerError, "invalid metadata")
		return
	}
	// SDK errors can contain signed URLs. Log only the key and never the raw
	// provider error, credentials, or presigned query parameters.
	log.Println("admin s3 read failed:", key)
	writeAdminError(w, r, http.StatusBadGateway, "object storage unavailable")
}

func (s *Server) handleAdminFile(w http.ResponseWriter, r *http.Request) {
	sha := r.PathValue("sha")
	if !validFileSHA256(sha) || s.Store == nil {
		http.NotFound(w, r)
		return
	}
	url, err := s.Store.FileURL(r.Context(), sha)
	if err != nil {
		writeAdminStoreError(w, r, "files/"+sha, err)
		return
	}
	http.Redirect(w, r, url, http.StatusFound)
}
