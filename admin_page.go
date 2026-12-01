package main

import (
	"encoding/json"
	"html/template"
	"log"
	"mime"
	"net/http"
	"strings"
)

// adminPageData mirrors web/src/types.ts PageData. Keep the JSON contract in
// snake_case: the HTML shell and Accept: application/json use the same value.
type adminPageData struct {
	Page       string           `json:"page"`
	Title      string           `json:"title"`
	Nav        string           `json:"nav"`
	UsageURL   string           `json:"usage_url"`
	CallsURL   string           `json:"calls_url"`
	LoginError string           `json:"login_error,omitempty"`
	Filter     *adminFilterData `json:"filter,omitempty"`
	Totals     *usageTotals     `json:"totals,omitempty"`
	Chart      *usageChart      `json:"chart,omitempty"`
	Calls      *adminCallsData  `json:"calls,omitempty"`
	Detail     *adminDetailData `json:"detail,omitempty"`
}

type adminFilterData struct {
	Action          string   `json:"action"`
	Range           string   `json:"range"`
	RangeOptions    []string `json:"range_options"`
	RangeParam      string   `json:"range_param"`
	Model           string   `json:"model"`
	Provider        string   `json:"provider"`
	APIKey          string   `json:"api_key"`
	Outcome         string   `json:"outcome"`
	ModelOptions    []string `json:"model_options"`
	ProviderOptions []string `json:"provider_options"`
	KeyOptions      []string `json:"key_options"`
	TZ              string   `json:"tz"`
	TZExplicit      bool     `json:"tz_explicit"`
	FromLocal       string   `json:"from_local"`
	ToLocal         string   `json:"to_local"`
	FromRFC         string   `json:"from_rfc"`
	ToRFC           string   `json:"to_rfc"`
}

type adminCallsData struct {
	Rows       []callListRow `json:"rows"`
	Prev       string        `json:"prev"`
	Next       string        `json:"next"`
	Total      int64         `json:"total"`
	TotalPages int64         `json:"total_pages"`
	Page       int64         `json:"page"`
	PageSize   int           `json:"page_size"`
	MaxOffset  int64         `json:"max_offset"`
	BaseURL    string        `json:"base_url"`
}

func newAdminPageData(kind, title, nav string, f adminFilter) adminPageData {
	return adminPageData{
		Page:     kind,
		Title:    title,
		Nav:      nav,
		UsageURL: f.forUsage().path("usage", "/usage"),
		CallsURL: f.path("calls", "/calls"),
	}
}

func acceptsAdminJSON(r *http.Request) bool {
	for _, value := range strings.Split(r.Header.Get("Accept"), ",") {
		mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(value))
		if err == nil && mediaType == "application/json" {
			return true
		}
	}
	return false
}

type adminTemplateData struct {
	Entry       string
	Title       string
	InitialJSON template.JS
}

func (s *Server) renderAdmin(w http.ResponseWriter, r *http.Request, page adminPageData) {
	s.renderAdminStatus(w, r, page, http.StatusOK)
}

func (s *Server) renderAdminStatus(w http.ResponseWriter, r *http.Request, page adminPageData, status int) {
	if acceptsAdminJSON(r) {
		writeJSON(w, status, page)
		return
	}
	raw, err := json.Marshal(page)
	if err != nil {
		http.Error(w, "encode failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status != http.StatusOK {
		w.WriteHeader(status)
	}
	data := adminTemplateData{Entry: page.Page, Title: page.Title, InitialJSON: template.JS(raw)}
	if err := adminTmpl.ExecuteTemplate(w, "app.html", data); err != nil {
		log.Println("admin template:", err)
	}
}
