package main

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAdminRange  = "7d"
	maxAdminUsageRange = 366 * 24 * time.Hour
)

type adminWindow struct {
	Range  string
	Bucket string
	From   time.Time
	To     time.Time
}

type adminFilter struct {
	Range    string
	Bucket   string
	From     time.Time
	To       time.Time
	Bounded  bool
	TZ       string
	Model    string
	Provider string
	APIKey   string
	Outcome  string
}

type filterOptions struct {
	Models    []string
	Providers []string
	Keys      []string
}

func parseAdminFilter(q url.Values, now time.Time, kind string) adminFilter {
	now = now.UTC()
	f := adminFilter{
		Model:    strings.TrimSpace(q.Get("model")),
		Provider: strings.TrimSpace(q.Get("provider")),
		APIKey:   strings.TrimSpace(q.Get("api_key")),
		Outcome:  parseOutcome(q.Get("outcome")),
	}
	if tz := strings.TrimSpace(q.Get("tz")); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			f.TZ = loc.String()
		}
	}
	loc := f.tzLoc()
	rng := q.Get("range")
	switch rng {
	case "24h", "7d", "30d", "90d", "custom":
	case "all":
		if kind != "calls" {
			rng = defaultAdminRange
		}
	default:
		rng = defaultAdminRange
	}
	f.Range = rng

	switch rng {
	case "all":
		// unbounded
	case "custom":
		from, okFrom := parseAdminTime(q.Get("from"), loc)
		to, okTo := parseAdminTime(q.Get("to"), loc)
		if !okFrom || !okTo || !to.After(from) || (kind == "usage" && to.Sub(from) > maxAdminUsageRange) {
			f.Range = defaultAdminRange
			f.Bounded = true
			f.From, f.To = presetWindow(f.Range, now)
			break
		}
		f.Bounded = true
		f.From = from
		f.To = to
	default:
		f.Bounded = true
		f.From, f.To = presetWindow(rng, now)
	}
	if f.Bounded {
		f.Bucket = deriveAdminBucket(f.From, f.To)
	}
	return f
}

// tzLoc resolves the filter's display timezone, defaulting to UTC.
func (f adminFilter) tzLoc() *time.Location {
	if f.TZ != "" {
		if loc, err := time.LoadLocation(f.TZ); err == nil {
			return loc
		}
	}
	return time.UTC
}

// deriveAdminBucket picks the bucket granularity from the window span; users
// no longer choose it. Short windows get hours, medium days, long weeks.
func deriveAdminBucket(from, to time.Time) string {
	switch span := to.Sub(from); {
	case span <= 48*time.Hour:
		return "hour"
	case span <= 62*24*time.Hour:
		return "day"
	default:
		return "week"
	}
}

func parseOutcome(s string) string {
	switch strings.TrimSpace(s) {
	case "ok", "error", "canceled", "no_response":
		return s
	default:
		return ""
	}
}

func presetWindow(rng string, now time.Time) (time.Time, time.Time) {
	var dur time.Duration
	switch rng {
	case "24h":
		dur = 24 * time.Hour
	case "30d":
		dur = 30 * 24 * time.Hour
	case "90d":
		dur = 90 * 24 * time.Hour
	default:
		dur = 7 * 24 * time.Hour
	}
	return now.Add(-dur), now
}

// parseAdminTime parses a custom range endpoint. Offset-bearing RFC3339 is
// honored as given; naive layouts are interpreted in loc (the selected tz).
func parseAdminTime(s string, loc *time.Location) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), true
	}
	layouts := []string{
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func (f adminFilter) window() adminWindow {
	return adminWindow{Range: f.Range, Bucket: f.Bucket, From: f.From, To: f.To}
}

func (f adminFilter) values(_ string) url.Values {
	v := url.Values{}
	if f.Range != "" && f.Range != defaultAdminRange {
		v.Set("range", f.Range)
	}
	if f.Range == "custom" && f.Bounded {
		if !f.From.IsZero() {
			v.Set("from", f.From.UTC().Format(time.RFC3339))
		}
		if !f.To.IsZero() {
			v.Set("to", f.To.UTC().Format(time.RFC3339))
		}
	}
	if f.TZ != "" && f.TZ != "UTC" {
		v.Set("tz", f.TZ)
	}
	if f.Model != "" {
		v.Set("model", f.Model)
	}
	if f.Provider != "" {
		v.Set("provider", f.Provider)
	}
	if f.APIKey != "" {
		v.Set("api_key", f.APIKey)
	}
	if f.Outcome != "" {
		v.Set("outcome", f.Outcome)
	}
	return v
}

func (f adminFilter) path(kind, base string) string {
	enc := f.values(kind).Encode()
	if enc == "" {
		return base
	}
	return base + "?" + enc
}

func (f adminFilter) forUsage() adminFilter {
	g := f
	if g.Range == "all" || g.Range == "" {
		g.Range = defaultAdminRange
		g.Bounded = true
		g.From = time.Time{}
		g.To = time.Time{}
	}
	return g
}

func makeAdminFilterData(f adminFilter, kind string, opts filterOptions) adminFilterData {
	ranges := []string{"24h", "7d", "30d", "90d"}
	if kind == "calls" {
		ranges = append([]string{"all"}, ranges...)
	}
	ranges = append(ranges, "custom")
	tz := f.TZ
	if tz == "" {
		tz = "UTC"
	}
	// RangeParam mirrors values(): omit the range hidden input for the shared
	// default so the dimension form does not pin it explicitly.
	rangeParam := f.Range
	if rangeParam == "" || rangeParam == defaultAdminRange {
		rangeParam = ""
	}
	data := adminFilterData{
		Action:          "/" + kind,
		Range:           f.Range,
		RangeOptions:    ranges,
		RangeParam:      rangeParam,
		Model:           f.Model,
		Provider:        f.Provider,
		APIKey:          f.APIKey,
		Outcome:         f.Outcome,
		ModelOptions:    mergeOption(opts.Models, f.Model),
		ProviderOptions: mergeOption(opts.Providers, f.Provider),
		KeyOptions:      mergeOption(opts.Keys, f.APIKey),
		TZ:              tz,
		TZExplicit:      f.TZ != "",
	}
	if data.ModelOptions == nil {
		data.ModelOptions = []string{}
	}
	if data.ProviderOptions == nil {
		data.ProviderOptions = []string{}
	}
	if data.KeyOptions == nil {
		data.KeyOptions = []string{}
	}
	if f.Bounded {
		loc := f.tzLoc()
		data.FromLocal = f.From.In(loc).Format("2006-01-02T15:04")
		data.ToLocal = f.To.In(loc).Format("2006-01-02T15:04")
		data.FromRFC = f.From.UTC().Format(time.RFC3339)
		data.ToRFC = f.To.UTC().Format(time.RFC3339)
	}
	return data
}

func mergeOption(opts []string, extra string) []string {
	if extra == "" {
		return opts
	}
	for _, o := range opts {
		if o == extra {
			return opts
		}
	}
	return append([]string{extra}, opts...)
}

// callsCursorURL preserves every filter while replacing navigation state with
// an exclusive ULID keyset cursor. before moves to older IDs; after moves to
// newer IDs. Empty cursors identify the newest page.
func callsCursorURL(f adminFilter, before, after string) string {
	v := f.values("calls")
	if before != "" {
		v.Set("before", before)
	}
	if after != "" {
		v.Set("after", after)
	}
	enc := v.Encode()
	if enc == "" {
		return "/calls"
	}
	return "/calls?" + enc
}

// callsPageURL preserves the complete filter window while replacing cursor
// navigation with a one-based numeric page.
func callsPageURL(f adminFilter, page int64) string {
	v := f.values("calls")
	v.Set("page", strconv.FormatInt(page, 10))
	return "/calls?" + v.Encode()
}
