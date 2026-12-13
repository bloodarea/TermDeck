// update_api.go：用户主动触发的「检测更新」——只查询发布源并与本机版本比对，不下载、不安装、不定时轮询。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 发布源只能是后端配置（默认项目自己的 Releases），绝不接受前端传入 URL，避免变成任意 URL 代理（SSRF）。
//  2. 网络或解析失败必须如实报 502 update_check_failed，不能退化成「已是最新版本」。
//  3. 只在用户点击时访问外网；错误正文不回显响应体，不写日志、不进审计。
//  4. 结果缓存只记成功查询，并按发布源分区：偶发 502 不能被缓存粘住，换了发布源也不能串结果。
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// defaultUpdateFeed 指向项目自己的发布列表；GitHub 的列表接口按发布时间倒序返回，含预发布版本。
const defaultUpdateFeed = "https://api.github.com/repos/bloodarea/TermDeck/releases?per_page=10"

// updateCheckTimeout 是单次查询的总预算：菜单点击后用户最多等这么久。
const updateCheckTimeout = 8 * time.Second

// updateFeedBodyLimit 限制单次响应体，防止异常发布源把内存吃满。
const updateFeedBodyLimit = 1 << 20

// updateCheckTTL 是「检测更新」结果的内存缓存时长。
// 一次「检测更新 + 准备」会对未认证的 api.github.com 发两次请求，而上限只有 60 次/小时；
// 60 秒足够挡掉连点与失败重试，又不会让人以为按钮没反应。
const updateCheckTTL = 60 * time.Second

// errNoUsableRelease 表示发布源返回了列表但没有可用版本；对外一律报 update_check_failed。
var errNoUsableRelease = errors.New("更新源里没有可用的发布版本")

// updateCheckCache 缓存最近一次成功的发布查询，并兼作「单飞」闸门：
// 抓取全程持锁，因此同一时刻只有一个请求真的访问上游，其余请求等在锁上，随后直接命中缓存。
// 代价是一次最多约 8 秒的排队，换来的是不会因为连点把未认证配额打光。
// mu 保护下面所有字段：读缓存也必须持锁，否则与 store 的写入构成数据竞争（race 测试会抓到）。
type updateCheckCache struct {
	// mu 保护下面所有字段，同时充当单飞锁。
	mu sync.Mutex
	// ttl 是结果有效期；<= 0 表示禁用缓存（测试与排障用）。
	ttl time.Duration
	// feed 是产生这条结果的发布源；键不同即视为未命中。
	feed string
	// at 是那次抓取完成的时间（直接作为响应里的 checkedAt）。
	at     time.Time
	latest releaseInfo
	valid  bool
}

// newUpdateCheckCache 构造一个缓存；ttl <= 0 时永不命中，等价于关闭缓存。
func newUpdateCheckCache(ttl time.Duration) *updateCheckCache {
	return &updateCheckCache{ttl: ttl}
}

// fresh 报告缓存是否还能用；能用时一并返回缓存里的最新发布与它的抓取时间。
// 调用方必须持有 mu（或独占访问权）。
func (c *updateCheckCache) fresh(feed string, now time.Time) (releaseInfo, time.Time, bool) {
	if c.ttl <= 0 || !c.valid || c.feed != feed {
		return releaseInfo{}, time.Time{}, false
	}
	age := now.Sub(c.at)
	if age < 0 || age >= c.ttl {
		return releaseInfo{}, time.Time{}, false
	}
	return c.latest, c.at, true
}

// store 记录一次成功查询。调用方必须持有 mu（或独占访问权）。
func (c *updateCheckCache) store(feed string, latest releaseInfo, at time.Time) {
	c.feed, c.latest, c.at, c.valid = feed, latest, at, true
}

type releaseInfo struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
	Draft       bool   `json:"draft"`
	// Assets 是发布附带的文件列表；「准备更新」从里面找完整包与 SHA256SUMS。
	Assets []releaseAsset `json:"assets"`
}

// releaseAsset 是发布附件的最小信息：只需要名字与下载地址。
type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// handleUpdateCheck 返回「本机版本 / 最新版本 / 是否有更新」。
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	latest, checkedAt, cached, err := s.latestRelease(r.Context(), forceFromQuery(r))
	if err != nil {
		writeErr(w, 502, "update_check_failed", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"currentVersion":  Version,
		"latestVersion":   strings.TrimPrefix(latest.TagName, "v"),
		"updateAvailable": compareVersions(latest.TagName, Version) > 0,
		"prerelease":      latest.Prerelease,
		"releaseName":     latest.Name,
		"releaseUrl":      latest.HTMLURL,
		"publishedAt":     latest.PublishedAt,
		"checkedAt":       checkedAt.UTC().Format(time.RFC3339),
		"cached":          cached,
	})
}

// forceFromQuery 解析 ?force=1 / ?force=true：只认切换语义，别的值一律按「用缓存」处理。
func forceFromQuery(r *http.Request) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("force"))) {
	case "1", "true":
		return true
	}
	return false
}

// latestRelease 是「检测更新」与「准备更新」共用的入口：命中缓存就直接复用，未命中才访问上游。
// 返回值 fromCache 只用于让界面知道这次结果是不是缓存；force 为 true 时忽略缓存但仍然写缓存。
// 失败结果不写缓存——偶发 502 不能被粘住 60 秒。
func (s *Server) latestRelease(ctx context.Context, force bool) (releaseInfo, time.Time, bool, error) {
	feed := s.releaseFeed()
	cache := s.updateCheckCache
	if cache == nil {
		// New() 一定会初始化；保底直连，避免因为测试里手搓 Server 而 500。
		latest, err := s.fetchLatestRelease(ctx)
		return latest, time.Now().UTC(), false, err
	}
	// 全程持锁：既保证缓存字段的读写安全，也让并发请求只有一个真的去访问上游（单飞）。
	// 命中缓存时只在锁内做几次比较，代价可以忽略；未命中时后来者排队等结果，而不是再打一次上游。
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !force {
		if latest, at, ok := cache.fresh(feed, time.Now()); ok {
			return latest, at, true, nil
		}
	}
	latest, err := s.fetchLatestRelease(ctx)
	if err != nil {
		return releaseInfo{}, time.Time{}, false, err
	}
	at := time.Now().UTC()
	cache.store(feed, latest, at)
	return latest, at, false, nil
}

// releaseFeed 返回实际使用的发布源：只认后端配置，绝不接受前端传入。
func (s *Server) releaseFeed() string {
	if feed := strings.TrimSpace(s.updateFeed); feed != "" {
		return feed
	}
	return defaultUpdateFeed
}

// fetchLatestRelease 抓一次发布列表并挑出版本最大的非草稿条目。
func (s *Server) fetchLatestRelease(ctx context.Context) (releaseInfo, error) {
	releases, err := s.fetchReleases(ctx)
	if err != nil {
		return releaseInfo{}, err
	}
	latest, ok := pickLatestRelease(releases)
	if !ok {
		return releaseInfo{}, errNoUsableRelease
	}
	return latest, nil
}

// fetchReleases 拉取发布列表：地址只来自后端配置（默认项目自己的 Releases）。
// 返回的 error 文本可以直接展示给用户，且不包含响应体，避免把发布源内容透出到界面。
func (s *Server) fetchReleases(ctx context.Context) ([]releaseInfo, error) {
	feed := s.releaseFeed()
	client := &http.Client{Timeout: updateCheckTimeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feed, nil)
	if err != nil {
		return nil, errors.New("更新源地址无效")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TermDeck/"+Version)
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接更新源，请检查网络后重试")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("更新源返回 HTTP %d，请稍后重试", res.StatusCode)
	}
	var releases []releaseInfo
	if err := json.NewDecoder(io.LimitReader(res.Body, updateFeedBodyLimit)).Decode(&releases); err != nil {
		return nil, errors.New("更新源返回了无法解析的内容")
	}
	return releases, nil
}

// pickLatestRelease 在非草稿版本里取语义版本最大的一个；标签无法解析的条目直接跳过。
func pickLatestRelease(releases []releaseInfo) (releaseInfo, bool) {
	var latest releaseInfo
	found := false
	for _, item := range releases {
		if item.Draft || strings.TrimSpace(item.TagName) == "" {
			continue
		}
		if _, ok := parseVersion(item.TagName); !ok {
			continue
		}
		if !found || compareVersions(item.TagName, latest.TagName) > 0 {
			latest = item
			found = true
		}
	}
	return latest, found
}

// parsedVersion 是宽松的语义版本：数字段 + 可选的预发布标识（例如 0.1.0-alpha.3）。
type parsedVersion struct {
	numbers []int
	pre     []string
}

func parseVersion(raw string) (parsedVersion, bool) {
	text := strings.TrimSpace(raw)
	text = strings.TrimPrefix(strings.TrimPrefix(text, "v"), "V")
	if text == "" {
		return parsedVersion{}, false
	}
	core, pre := text, ""
	if i := strings.IndexAny(text, "-+"); i >= 0 {
		core = text[:i]
		if text[i] == '-' {
			pre = text[i+1:]
			if j := strings.IndexByte(pre, '+'); j >= 0 {
				pre = pre[:j]
			}
		}
	}
	parts := strings.Split(core, ".")
	numbers := make([]int, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return parsedVersion{}, false
		}
		numbers = append(numbers, n)
	}
	out := parsedVersion{numbers: numbers}
	if pre != "" {
		out.pre = strings.Split(pre, ".")
	}
	return out, true
}

// compareVersions 按语义版本规则比较，返回 -1/0/1；无法解析时按字符串比较兜底。
func compareVersions(left, right string) int {
	a, okA := parseVersion(left)
	b, okB := parseVersion(right)
	if !okA || !okB {
		return strings.Compare(strings.TrimPrefix(left, "v"), strings.TrimPrefix(right, "v"))
	}
	for i := 0; i < max(len(a.numbers), len(b.numbers)); i++ {
		av, bv := 0, 0
		if i < len(a.numbers) {
			av = a.numbers[i]
		}
		if i < len(b.numbers) {
			bv = b.numbers[i]
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	// 数字段相同：正式版高于同号预发布版。
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		aNum, aErr := strconv.Atoi(a.pre[i])
		bNum, bErr := strconv.Atoi(b.pre[i])
		switch {
		case aErr == nil && bErr == nil:
			if aNum != bNum {
				if aNum < bNum {
					return -1
				}
				return 1
			}
		case aErr == nil:
			return -1 // 数字标识低于字母标识
		case bErr == nil:
			return 1
		default:
			if c := strings.Compare(a.pre[i], b.pre[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(a.pre) == len(b.pre):
		return 0
	case len(a.pre) < len(b.pre):
		return -1
	default:
		return 1
	}
}
