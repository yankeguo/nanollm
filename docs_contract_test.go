package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDocumentationContracts pins operational claims that were previously
// stale or ambiguous. Keep the checks static: restoring the old documentation
// must fail even when no MySQL, object store, browser, or frontend build exists.
func TestDocumentationContracts(t *testing.T) {
	files := make(map[string]string, 21)
	for _, name := range []string{
		"README.md", "README.zh.md", "AGENTS.md", "config.example.yaml", "web_static.go",
		"docs/admin.md", "docs/admin.zh.md",
		"docs/architecture.md", "docs/architecture.zh.md",
		"docs/configuration.md", "docs/configuration.zh.md",
		"docs/deployment.md", "docs/deployment.zh.md",
		"docs/development.md", "docs/development.zh.md",
		"docs/release.md", "docs/release.zh.md",
		"docs/storage.md", "docs/storage.zh.md",
		"docs/troubleshooting.md", "docs/troubleshooting.zh.md",
	} {
		raw, err := os.ReadFile(name)
		require.NoError(t, err)
		files[name] = string(raw)
	}

	contracts := []struct {
		id        string
		required  map[string][]string
		forbidden map[string][]string
	}{
		{
			id: "F-8_static_entry_comment",
			required: map[string][]string{
				"web_static.go": {"login, usage, calls, or detail", "/static/usage-1a2b3c4d.js"},
			},
			forbidden: map[string][]string{
				"web_static.go": {`bundle entry name ("admin")`, "/static/admin-1a2b3c4d.js"},
			},
		},
		{
			id: "D-2_no_legacy_html_preview_cap",
			required: map[string][]string{
				"docs/admin.md":    {"without buffering the whole body"},
				"docs/admin.zh.md": {"不缓冲整个正文"},
			},
			forbidden: map[string][]string{
				"docs/admin.md":    {"HTML preview size cap"},
				"docs/admin.zh.md": {"HTML 预览大小上限"},
			},
		},
		{
			id: "D-3_meta_over_4MiB_is_413",
			required: map[string][]string{
				"docs/admin.md":    {"`meta.json` larger than the **4 MiB** admin read limit returns **413", "corrupt manifest JSON returns **500 `invalid metadata`**"},
				"docs/admin.zh.md": {"`meta.json` 大于管理端 **4 MiB** 读取上限时返回 **413", "manifest JSON 损坏返回 **500 `invalid metadata`**"},
				"AGENTS.md":        {"`meta.json` over 4 MiB is 413"},
			},
		},
		{
			id: "D-4_exact_extraction_thresholds",
			required: map[string][]string{
				"docs/storage.md":    {"16 MiB − 1 byte (16,777,215 bytes)", "smaller than **32 bytes**", "Responses larger than **16 MiB − 1 byte** spill"},
				"docs/storage.zh.md": {"16 MiB − 1 字节（16,777,215 字节）", "小于 **32 字节**", "大于 **16 MiB − 1 字节**的响应"},
				"AGENTS.md":          {"16 MiB − 1 byte"},
			},
			forbidden: map[string][]string{
				"docs/storage.md":    {"Bodies larger than 16 MiB skip extraction", "Responses larger than 16 MiB spill"},
				"docs/storage.zh.md": {"大于 16 MiB 的 request/response 归档体", "超过 16 MiB 的响应会从内存日志"},
			},
		},
		{
			id: "D-5_gzip_threshold_only_controls_pipe",
			required: map[string][]string{
				"config.example.yaml": {"All JSON uploads already stream", "threshold only selects a streaming", "does not control streaming uploads"},
			},
			forbidden: map[string][]string{
				"config.example.yaml": {"Objects larger than 1 MiB use streaming uploads"},
			},
		},
		{
			id: "D-7_go_1_27_4_minimum",
			required: map[string][]string{
				"docs/development.md":    {"Go 1.27.4+"},
				"docs/development.zh.md": {"Go 1.27.4+"},
				"AGENTS.md":              {"Go (1.27.4+)"},
			},
			forbidden: map[string][]string{
				"docs/development.md":    {"Go 1.27+"},
				"docs/development.zh.md": {"Go 1.27+"},
				"AGENTS.md":              {"Go (1.27+)"},
			},
		},
		{
			id: "D-8_rewrite_failure_http_400",
			required: map[string][]string{
				"docs/storage.md":    {"local request-rewrite failure, which records **400** with `response_mode=none`"},
				"docs/storage.zh.md": {"本地 request rewrite 失败例外，记录 **400** 且 `response_mode=none`"},
				"AGENTS.md":          {"Local request-rewrite failures record `http_status=400` with `response_mode=none`"},
			},
		},
		{
			id: "D-9_yaml_enables_env_detail_proxy_does_not",
			required: map[string][]string{
				"docs/configuration.md":    {"any non-null YAML **`s3:` mapping enables S3**", "including a mapping containing only `detail_proxy: true`"},
				"docs/configuration.zh.md": {"任何非 null 的 YAML **`s3:` 映射都会启用 S3**", "即使只写 `detail_proxy: true`"},
				"AGENTS.md":                {"environment variable alone does not enable S3", "including one containing only `detail_proxy`"},
			},
			forbidden: map[string][]string{
				"AGENTS.md": {"`S3_DETAIL_PROXY` / `s3.detail_proxy` defaults false and alone does not enable S3"},
			},
		},
		{
			id: "D-10_bilingual_ops_links_permissions_troubleshooting",
			required: map[string][]string{
				"README.md": {
					"[中文 README](README.zh.md)",
				},
				"docs/admin.md": {
					"Only authenticated admin responses add the selected S3 public origin to CSP",
				},
				"docs/deployment.md": {
					"**AutoMigrate/ALTER privileges**",
					"**PutObject, GetObject, and HeadObject**",
				},
				"docs/troubleshooting.md": {
					"### Admin and storage troubleshooting",
				},
				"README.zh.md": {
					"[English README](README.md)",
					"[完整通用 YAML 字段表](README.md#config)",
					"[发布凭据细节](README.md#release-credentials)",
				},
				"docs/deployment.zh.md": {
					"AutoMigrate 权限",
					"Put/Get/Head 权限",
				},
				"docs/troubleshooting.zh.md": {
					"常见现象：",
				},
			},
		},
		{
			id: "P3-10_D-12_catastrophic_5xx_cap_and_response_bytes",
			required: map[string][]string{
				"docs/storage.md": {
					"failover-eligible catastrophic **502/503/504** response",
					"reads and archives at most **256 KiB**",
					"`response_bytes` counts only the capped **256 KiB maximum** read/archived portion",
				},
				"docs/storage.zh.md": {
					"灾难性 **502/503/504** 响应",
					"最多只读取并归档 **256 KiB**",
					"`response_bytes` | 提取附件前的上游原始响应字节数",
					"只计最多 **256 KiB** 的已读取/归档部分",
				},
				"AGENTS.md": {"whose `response_bytes` counts only that capped portion"},
			},
		},
		{
			id: "D-13_cors_get_required_head_expose_optional",
			required: map[string][]string{
				"docs/deployment.md":    {"**Only `GET` is required**", "`HEAD` and `ExposeHeaders`", "optional conveniences for external tooling"},
				"docs/deployment.zh.md": {"**只必需 `GET`**", "`HEAD` 以及", "可选项，不是 Preact UI 的要求"},
			},
			forbidden: map[string][]string{
				"docs/deployment.md":    {"The required methods are `GET, HEAD`"},
				"docs/deployment.zh.md": {"`AllowedMethods` 需要 `GET, HEAD`", "`ExposeHeaders` 需要 `Content-Length, Content-Range, ETag`"},
			},
		},
		{
			id: "D-14_path_style_localhost_and_ip",
			required: map[string][]string{
				"docs/deployment.md":    {"`localhost` is **not** forced to path-style", "AWS SDK automatically uses path-style for IP-literal endpoints"},
				"docs/deployment.zh.md": {"不会仅因 hostname 是 `localhost` 就强制 path-style", "AWS SDK 对 IP 字面量 endpoint 自动使用 path-style"},
				"AGENTS.md":             {"localhost has no forced special case", "AWS SDK automatically uses path-style for IP-literal endpoints"},
			},
		},
		{
			id: "S3_rustfs_real_e2e_docs",
			required: map[string][]string{
				"docs/development.md":    {"`TestRustFSRealEndToEnd`", "`NANOLLM_TEST_S3=1`", "`NANOLLM_TEST_S3_IMAGE`", "127.0.0.1:5001/superhive/rustfs:1.0.0", "no MinIO/Bitnami or local-binary compatibility path"},
				"docs/development.zh.md": {"`TestRustFSRealEndToEnd`", "`NANOLLM_TEST_S3=1`", "`NANOLLM_TEST_S3_IMAGE`", "没有 MinIO/Bitnami 或本地 binary 兼容分支"},
				"AGENTS.md":              {"`TestRustFSRealEndToEnd`", "`NANOLLM_TEST_S3=1`", "no MinIO/Bitnami/local-binary compatibility path"},
			},
			forbidden: map[string][]string{
				"docs/development.md":    {"NANOLLM_TEST_MINIO", "TestMinIORealEndToEnd"},
				"docs/development.zh.md": {"NANOLLM_TEST_MINIO", "TestMinIORealEndToEnd"},
				"AGENTS.md":              {"NANOLLM_TEST_MINIO", "TestMinIORealEndToEnd"},
			},
		},
		{
			id: "Q-1_calls_default_7d_numbered_and_keyset",
			required: map[string][]string{
				"docs/admin.md":    {"default window is the rolling last **7 days**", "numbered `page=N`", "one filtered `COUNT`", "legacy `before`/`after`"},
				"docs/admin.zh.md": {"默认滚动最近 7 天", "数字 `page=N`", "筛选后的 COUNT", "旧 `before`/`after`"},
				"AGENTS.md":        {"Usage and Calls default to a shared rolling 7-day window", "numbered `page=N`", "legacy `before`/`after`"},
			},
		},
		{
			id: "P3-3_file_count_extracted_descriptors",
			required: map[string][]string{
				"docs/storage.md":    {"Number of extracted attachment descriptors", "not proof that uploads or the manifest completed"},
				"docs/storage.zh.md": {"**已提取的附件描述符数量**", "不证明对象上传或 manifest 已完成"},
				"AGENTS.md":          {"`file_count` is the number of extracted descriptors", "not all inline payloads or an archive-completeness guarantee"},
			},
		},
		{
			id: "A-4_global_failure_slot_ignores_xff",
			required: map[string][]string{
				"docs/admin.md":    {"one global failure slot per server", "429 `too many failed login attempts`", "does not read `RemoteAddr`, `X-Forwarded-For`"},
				"docs/admin.zh.md": {"每个 Server 一个全局失败槽（容量 1）", "429 `too many failed login attempts`", "完全不读取 `RemoteAddr`、`X-Forwarded-For`"},
				"AGENTS.md":        {"one global failure slot per Server", "without reading RemoteAddr/X-Forwarded-For or other IP headers"},
			},
		},
		{
			id: "A-7_conditional_hsts_trusted_xfp",
			required: map[string][]string{
				"docs/admin.md":    {"`Strict-Transport-Security: max-age=31536000`", "single value `https` (case-insensitive)", "not `localhost`, a `.localhost` subdomain, or a loopback IP", "`includeSubDomains` and `preload` are not set", "trusted proxy to set or overwrite `X-Forwarded-Proto`"},
				"docs/admin.zh.md": {"`Strict-Transport-Security: max-age=31536000`", "单值 `https`（**大小写不敏感**）", "不是 `localhost`、`.localhost` 子域或 loopback IP", "不添加 `includeSubDomains` 或 `preload`", "可信代理设置或覆盖 `X-Forwarded-Proto`"},
				"AGENTS.md":        {"HSTS is `max-age=31536000` only for TLS or single-value XFP=https (case-insensitive)", "no includeSubDomains/preload"},
			},
		},
		{
			id: "D-15_csr_data_sizes_and_manual_evidence",
			required: map[string][]string{
				"docs/admin.md":    {"initially empty `#app`", "**client-render (CSR)**", "HTML byte size is data-dependent"},
				"docs/admin.zh.md": {"初始为空的 `#app`", "客户端渲染（CSR）", "字节数随数据变化"},
				"AGENTS.md":        {"this is CSR, not SSR markup hydration", "HTML byte counts data-dependent", "manual verification, not a committed automated assertion"},
			},
			forbidden: map[string][]string{
				"docs/admin.md":    {"hydrate that data", "two-level lazy expansion", "100-entry collection batches"},
				"docs/admin.zh.md": {"四个 Preact entry 分别 hydrate", "JSON 默认展开两层", "集合每批 100 项"},
				"AGENTS.md":        {"Dark UI", "JSON depth/collections are lazy"},
			},
		},
		{
			id: "D-16_bilingual_architecture_and_compression_parity",
			required: map[string][]string{
				"docs/architecture.md":     {"GET` | `/healthz`", "64 MiB"},
				"docs/architecture.zh.md":  {"GET /healthz", "64 MiB"},
				"docs/configuration.zh.md": {"64 MiB"},
			},
		},
	}

	for _, contract := range contracts {
		t.Run(contract.id, func(t *testing.T) {
			for name, snippets := range contract.required {
				for _, snippet := range snippets {
					require.Truef(t, strings.Contains(files[name], snippet), "%s must contain %q", name, snippet)
				}
			}
			for name, snippets := range contract.forbidden {
				for _, snippet := range snippets {
					require.Falsef(t, strings.Contains(files[name], snippet), "%s must not restore stale text %q", name, snippet)
				}
			}
		})
	}
}

func TestDocsLinksAndAnchors(t *testing.T) {
	docFiles := []string{"README.md", "README.zh.md"}
	entries, err := os.ReadDir("docs")
	require.NoError(t, err)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			docFiles = append(docFiles, filepath.Join("docs", entry.Name()))
		}
	}

	headingsByFile := make(map[string]map[string]bool, len(docFiles))
	headingRe := regexp.MustCompile(`(?m)^#{1,6}\s+(.+?)\s*$`)
	for _, file := range docFiles {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		anchors := make(map[string]bool)
		seen := make(map[string]int)
		for _, match := range headingRe.FindAllStringSubmatch(string(raw), -1) {
			slug := githubHeadingSlug(match[1])
			if slug == "" {
				continue
			}
			if count := seen[slug]; count > 0 {
				anchors[fmtSlugCount(slug, count)] = true
			} else {
				anchors[slug] = true
			}
			seen[slug]++
		}
		headingsByFile[filepath.Clean(file)] = anchors
	}

	linkRe := regexp.MustCompile(`\[[^\]]+\]\(([^)\s]+)\)`)
	for _, file := range docFiles {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		baseDir := filepath.Dir(file)
		for _, match := range linkRe.FindAllStringSubmatch(string(raw), -1) {
			target := match[1]
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			pathPart, anchor, hasAnchor := strings.Cut(target, "#")
			resolved := file
			if pathPart != "" {
				resolved = filepath.Clean(filepath.Join(baseDir, pathPart))
			}
			info, statErr := os.Stat(resolved)
			require.NoErrorf(t, statErr, "%s: broken link target %q", file, target)
			require.Falsef(t, info.IsDir(), "%s: link target %q is a directory", file, target)
			if hasAnchor && strings.HasSuffix(resolved, ".md") {
				anchors := headingsByFile[resolved]
				require.Truef(t, anchors[anchor], "%s: missing heading anchor #%s in %s", file, anchor, resolved)
			}
		}
	}
}

func githubHeadingSlug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(heading)) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 0x7f:
			if r != '`' && r != '*' && r != '（' && r != '）' && r != '：' && r != '、' && r != '，' && r != '。' && r != '？' && r != '！' && r != '“' && r != '”' {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func fmtSlugCount(slug string, n int) string {
	var b strings.Builder
	b.WriteString(slug)
	b.WriteByte('-')
	// small positive integer formatter without importing strconv/fmt
	digits := make([]byte, 0, 4)
	for x := n; x > 0; x /= 10 {
		digits = append(digits, byte('0'+x%10))
	}
	for i := len(digits) - 1; i >= 0; i-- {
		b.WriteByte(digits[i])
	}
	return b.String()
}
