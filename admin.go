package main

import (
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"time"
)

const adminPageSize = 50
const maxAdminPage = 1_000_000

// adminLoginFailDelay slows failed password attempts to damp online brute force.
const adminLoginFailDelay = time.Second

type usageTotals struct {
	Calls    int64 `json:"calls"`
	Input    int64 `json:"input"`
	Output   int64 `json:"output"`
	Cache    int64 `json:"cache"`
	Uncached int64 `json:"uncached"`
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

func (s *Server) requireDB(w http.ResponseWriter) bool {
	if s.DB != nil {
		return true
	}
	http.Error(w, "database unavailable", http.StatusServiceUnavailable)
	return false
}

func clampAdminPage(raw string) int {
	page, _ := strconv.Atoi(raw)
	if page < 1 {
		return 1
	}
	if page > maxAdminPage {
		return maxAdminPage
	}
	return page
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
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if !s.checkAdminLogin(r.Form.Get("username"), r.Form.Get("password")) {
			time.Sleep(adminLoginFailDelay)
			page.LoginError = "invalid username or password"
			s.renderAdminStatus(w, r, page, http.StatusUnauthorized)
			return
		}
		s.setAdminCookie(w, r)
		http.Redirect(w, r, "/usage", http.StatusFound)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	if !s.adminCookieValid(r) {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if !adminLogoutSameOrigin(r) {
		http.Error(w, "cross-site logout rejected", http.StatusForbidden)
		return
	}
	s.clearAdminCookie(w, r)
	http.Redirect(w, r, "/login", http.StatusFound)
}

func (s *Server) handleAdminUsage(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) {
		return
	}
	f := parseAdminFilter(r.URL.Query(), time.Now().UTC(), "usage")
	series, err := queryUsageSeries(s.DB, f)
	if err != nil {
		log.Println("admin usage series:", err)
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	opts, err := queryFilterOptions(s.DB, f)
	if err != nil {
		log.Println("admin usage options:", err)
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	totals := usageTotals{}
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
		totals.Calls += b.Calls
		totals.Input += b.Input
		totals.Output += b.Output
		totals.Cache += b.Cache
		totals.Uncached += b.Uncached
	}
	filter := makeAdminFilterData(f, "usage", opts)
	page := newAdminPageData("usage", "nanollm admin — usage", "usage", f)
	page.Filter = &filter
	page.Totals = &totals
	page.Chart = &chart
	s.renderAdmin(w, r, page)
}

func (s *Server) handleAdminCalls(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) {
		return
	}
	q := r.URL.Query()
	f := parseAdminFilter(q, time.Now().UTC(), "calls")
	page := clampAdminPage(q.Get("page"))
	offset := (page - 1) * adminPageSize
	rows, total, err := listCalls(s.DB, f, offset, adminPageSize)
	if err != nil {
		log.Println("admin calls:", err)
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	opts, err := queryFilterOptions(s.DB, f)
	if err != nil {
		log.Println("admin calls options:", err)
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	var prev, next string
	if page > 1 {
		prev = pagerURL(f, int64(page-1))
	}
	if int64(offset+len(rows)) < total {
		next = pagerURL(f, int64(page+1))
	}
	totalPages := (total + adminPageSize - 1) / adminPageSize
	if totalPages < 1 {
		totalPages = 1
	}
	lv := f.values("calls")
	if page > 1 {
		lv.Set("page", strconv.Itoa(page))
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
		Rows: rows, Total: total, Page: page, TotalPages: totalPages,
		Pages: pagerItems(f, page, totalPages), Prev: prev, Next: next,
	}
	s.renderAdmin(w, r, data)
}

func (s *Server) handleAdminCall(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) {
		return
	}
	detail, ok := s.loadAdminCallDetail(w, r)
	if !ok {
		return
	}
	f := parseAdminFilter(r.URL.Query(), time.Now().UTC(), "calls")
	page := clampAdminPage(r.URL.Query().Get("page"))
	detail.BackURL = pagerURL(f, int64(page))
	data := newAdminPageData("detail", "nanollm admin — call "+detail.Call.ID, "calls", f)
	data.Detail = &detail
	s.renderAdmin(w, r, data)
}

const maxAdminMetaBytes = 4 << 20

var errAdminObjectTooLarge = errors.New("stored object exceeds admin read limit")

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

func writeAdminStoreError(w http.ResponseWriter, key string, err error) {
	if errors.Is(err, ErrS3Missing) {
		http.Error(w, "s3_missing: "+key, http.StatusNotFound)
		return
	}
	if errors.Is(err, errAdminObjectTooLarge) {
		http.Error(w, "stored object exceeds admin read limit", http.StatusRequestEntityTooLarge)
		return
	}
	// SDK errors can contain signed URLs. Log only the key and never the raw
	// provider error, credentials, or presigned query parameters.
	log.Println("admin s3 read failed:", key)
	http.Error(w, "object storage unavailable", http.StatusBadGateway)
}

func (s *Server) handleAdminFile(w http.ResponseWriter, r *http.Request) {
	sha := r.PathValue("sha")
	if !validFileSHA256(sha) || s.Store == nil {
		http.NotFound(w, r)
		return
	}
	url, err := s.Store.FileURL(r.Context(), sha)
	if err != nil {
		writeAdminStoreError(w, "files/"+sha, err)
		return
	}
	http.Redirect(w, r, url, http.StatusFound)
}
