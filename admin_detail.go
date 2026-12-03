package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/oklog/ulid/v2"
	"gorm.io/gorm"
)

type adminCallMetadata struct {
	ID             string    `json:"id"`
	CreatedAt      time.Time `json:"created_at"`
	Model          string    `json:"model"`
	Provider       string    `json:"provider"`
	APIKeyName     string    `json:"api_key_name"`
	InputTokens    int64     `json:"input_tokens"`
	OutputTokens   int64     `json:"output_tokens"`
	CacheTokens    int64     `json:"cache_tokens"`
	ResponseMode   string    `json:"response_mode"`
	TTFBMs         int64     `json:"ttfb_ms"`
	FirstTokenMs   int64     `json:"first_token_ms"`
	OutputSpeed    float64   `json:"output_speed"`
	HTTPStatus     int       `json:"http_status"`
	Error          string    `json:"error"`
	S3Missing      bool      `json:"s3_missing"`
	ProviderModel  string    `json:"provider_model"`
	UncachedTokens int64     `json:"uncached_tokens"`
	RequestBytes   int64     `json:"request_bytes"`
	ResponseBytes  int64     `json:"response_bytes"`
	FileCount      int       `json:"file_count"`
}

type adminCallFile struct {
	SHA256   string `json:"sha256"`
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	Size     int    `json:"size"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
}

type adminDetailData struct {
	Call         adminCallMetadata `json:"call"`
	Files        []adminCallFile   `json:"files"`
	RequestURL   string            `json:"request_url"`
	ResponseURL  string            `json:"response_url"`
	BackURL      string            `json:"back_url"`
	Direct       bool              `json:"direct"`
	PublicOrigin string            `json:"public_origin"`
}

func (s *Server) detailProxyEnabled() bool {
	return s.Config != nil && s.Config.S3.DetailProxy
}

func (s *Server) storePublicOrigin() string {
	if store, ok := s.Store.(interface{ PublicOrigin() string }); ok {
		return store.PublicOrigin()
	}
	return ""
}

func (s *Server) lookupAdminCall(w http.ResponseWriter, r *http.Request) (LLMCallIndex, bool) {
	var call LLMCallIndex
	id := r.PathValue("id")
	if _, err := ulid.ParseStrict(id); err != nil {
		writeAdminError(w, r, http.StatusNotFound, "unknown_call")
		return call, false
	}
	if err := s.DB.Where("id = ?", id).First(&call).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeAdminError(w, r, http.StatusNotFound, "unknown_call")
			return call, false
		}
		log.Println("admin call lookup:", err)
		writeAdminError(w, r, http.StatusInternalServerError, "query failed")
		return call, false
	}
	return call, true
}

// loadAdminCallDetail reads only the small manifest. Request/response bytes are
// fetched by the browser through their URLs or by the opt-in streaming proxy.
func (s *Server) loadAdminCallDetail(w http.ResponseWriter, r *http.Request) (adminDetailData, bool) {
	var detail adminDetailData
	call, ok := s.lookupAdminCall(w, r)
	if !ok {
		return detail, false
	}
	if s.Store == nil || call.S3Prefix == "" {
		writeAdminError(w, r, http.StatusNotFound, "s3_missing: detail storage is not configured")
		return detail, false
	}
	var meta callMeta
	rawMeta, err := readStoreObject(r, s.Store, call.S3Prefix+"/meta.json", maxAdminMetaBytes)
	if err == nil {
		if json.Unmarshal(rawMeta, &meta) != nil {
			err = errAdminInvalidMetadata
		}
	}
	if err != nil {
		writeAdminStoreError(w, r, call.S3Prefix+"/meta.json", err)
		return detail, false
	}
	detail = adminDetailData{
		Call: adminCallMetadata{
			ID: call.ID, CreatedAt: call.CreatedAt, Model: call.Model, Provider: call.Provider,
			ProviderModel: call.ProviderModel, APIKeyName: call.APIKeyName,
			InputTokens: call.InputTokens, OutputTokens: call.OutputTokens,
			CacheTokens: call.CacheTokens, UncachedTokens: call.UncachedTokens,
			ResponseMode: call.ResponseMode, TTFBMs: call.TTFBMs, FirstTokenMs: call.FirstTokenMs,
			OutputSpeed: call.OutputSpeed, HTTPStatus: call.HTTPStatus, Error: call.Error,
			S3Missing: call.S3Missing, RequestBytes: call.RequestBytes, ResponseBytes: call.ResponseBytes,
			FileCount: call.FileCount,
		},
		Files:        make([]adminCallFile, 0, len(meta.Files)),
		Direct:       !s.detailProxyEnabled(),
		PublicOrigin: s.storePublicOrigin(),
	}
	if s.detailProxyEnabled() {
		if call.RequestBytes > 0 {
			detail.RequestURL = "/calls/" + call.ID + "/request"
		}
		if call.ResponseBytes > 0 {
			detail.ResponseURL = "/calls/" + call.ID + "/response"
		}
	} else {
		if call.RequestBytes > 0 {
			detail.RequestURL, err = s.Store.DetailURL(r.Context(), call.S3Prefix+"/request.txt")
			if err != nil {
				writeAdminStoreError(w, r, call.S3Prefix+"/request.txt", err)
				return detail, false
			}
		}
		if call.ResponseBytes > 0 {
			detail.ResponseURL, err = s.Store.DetailURL(r.Context(), call.S3Prefix+"/response.txt")
			if err != nil {
				writeAdminStoreError(w, r, call.S3Prefix+"/response.txt", err)
				return detail, false
			}
		}
	}
	for _, file := range meta.Files {
		if !validFileSHA256(file.SHA256) {
			writeAdminStoreError(w, r, call.S3Prefix+"/meta.json", errAdminInvalidMetadata)
			return detail, false
		}
		url, err := s.Store.FileURL(r.Context(), file.SHA256)
		if err != nil {
			writeAdminStoreError(w, r, file.FileKey, err)
			return detail, false
		}
		detail.Files = append(detail.Files, adminCallFile{
			SHA256: file.SHA256, Name: file.Name, MimeType: file.MimeType,
			Size: file.Size, Kind: fileKind(file.MimeType), URL: url,
		})
	}
	return detail, true
}

// handleAdminDetailProxy streams one fixed call object without an admin preview
// size cap. ObjectStore.Get transparently decompresses archived gzip content.
func (s *Server) handleAdminDetailProxy(w http.ResponseWriter, r *http.Request, kind string) {
	if !s.detailProxyEnabled() || (kind != "request" && kind != "response") {
		http.NotFound(w, r)
		return
	}
	if !s.requireDB(w, r) {
		return
	}
	call, ok := s.lookupAdminCall(w, r)
	if !ok {
		return
	}
	if s.Store == nil || call.S3Prefix == "" {
		writeAdminError(w, r, http.StatusNotFound, "s3_missing: detail storage is not configured")
		return
	}
	if (kind == "request" && call.RequestBytes == 0) || (kind == "response" && call.ResponseBytes == 0) {
		writeAdminError(w, r, http.StatusNotFound, "s3_missing: detail body is empty")
		return
	}
	key := call.S3Prefix + "/" + kind + ".txt"
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.Method == http.MethodHead {
		// GET implicitly routes HEAD here. Authentication and index validation
		// above still apply, but metadata discovery must not fetch/decompress.
		w.WriteHeader(http.StatusOK)
		return
	}
	body, err := s.Store.Get(r.Context(), key)
	if err != nil {
		writeAdminStoreError(w, r, key, err)
		return
	}
	defer body.Close()
	if _, err := io.Copy(w, body); err != nil {
		log.Println("admin detail proxy copy failed:", key)
	}
}
