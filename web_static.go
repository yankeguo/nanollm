package main

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// web/dist holds the bundles built by the bun project in web/
// (`bun run build`); only .gitkeep is committed, so run the frontend build
// before compiling the binary.
//
//go:embed all:web/dist
var staticFS embed.FS

func staticDir() fs.FS {
	sub, err := fs.Sub(staticFS, "web/dist")
	if err != nil {
		panic(err)
	}
	return sub
}

var staticFiles = func() []string {
	entries, err := fs.ReadDir(staticDir(), ".")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}()

// matchAsset finds "<name>-<hash>.<ext>" (or a plain "<name>.<ext>") among
// files.
func matchAsset(files []string, name, ext string) string {
	plain := name + "." + ext
	prefix := name + "-"
	suffix := "." + ext
	for _, f := range files {
		if f == plain {
			return f
		}
		if strings.HasPrefix(f, prefix) && strings.HasSuffix(f, suffix) {
			return f
		}
	}
	return ""
}

// jsAsset resolves a per-page bundle entry (login, usage, calls, or detail) to
// its served path (for example "/static/usage-1a2b3c4d.js"). When the bundle
// has not been built it falls back to the unhashed name, which 404s until
// `bun run build` has run.
func jsAsset(name string) string {
	if match := matchAsset(staticFiles, name, "js"); match != "" {
		return "/static/" + match
	}
	return "/static/" + name + ".js"
}

// cssAsset is the stylesheet counterpart of jsAsset ("/static/main-1a2b3c4d.css").
func cssAsset(name string) string {
	if match := matchAsset(staticFiles, name, "css"); match != "" {
		return "/static/" + match
	}
	return "/static/" + name + ".css"
}

// hashedStaticAsset reports whether the final path segment carries an esbuild
// content hash. Only those immutable bytes receive a year-long cache policy.
func hashedStaticAsset(name string) bool {
	base := path.Base(name)
	ext := path.Ext(base)
	if ext != ".js" && ext != ".css" {
		return false
	}
	stem := strings.TrimSuffix(base, ext)
	sep := strings.LastIndexByte(stem, '-')
	if sep <= 0 || len(stem)-sep-1 < 8 {
		return false
	}
	for _, r := range stem[sep+1:] {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// staticHandler serves only regular embedded files. Directory listings and
// missing/unhashed fallback names never receive an immutable error response.
func staticHandler() http.Handler {
	files := http.StripPrefix("/static/", http.FileServerFS(staticDir()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		if name == "" || strings.HasSuffix(name, "/") {
			http.NotFound(w, r)
			return
		}
		info, err := fs.Stat(staticDir(), name)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if hashedStaticAsset(name) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}
