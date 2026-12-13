// update_api.go：用户主动触发的「检测更新」——只查询发布源并与本机版本比对，不下载、不安装、不定时轮询。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 发布源只能是后端配置（默认项目自己的 Releases），绝不接受前端传入 URL，避免变成任意 URL 代理（SSRF）。
//  2. 网络或解析失败必须如实报 502 update_check_failed，不能退化成「已是最新版本」。
//  3. 只在用户点击时访问外网；错误正文不回显响应体，不写日志、不进审计。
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
	"time"
)

// defaultUpdateFeed 指向项目自己的发布列表；GitHub 的列表接口按发布时间倒序返回，含预发布版本。
const defaultUpdateFeed = "https://api.github.com/repos/bloodarea/TermDeck/releases?per_page=10"

// updateCheckTimeout 是单次查询的总预算：菜单点击后用户最多等这么久。
const updateCheckTimeout = 8 * time.Second

// updateFeedBodyLimit 限制单次响应体，防止异常发布源把内存吃满。
const updateFeedBodyLimit = 1 << 20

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
	releases, err := s.fetchReleases(r.Context())
	if err != nil {
		writeErr(w, 502, "update_check_failed", err.Error())
		return
	}
	latest, ok := pickLatestRelease(releases)
	if !ok {
		writeErr(w, 502, "update_check_failed", "更新源里没有可用的发布版本")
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
		"checkedAt":       time.Now().UTC().Format(time.RFC3339),
	})
}

// fetchReleases 拉取发布列表：地址只来自后端配置（默认项目自己的 Releases）。
// 返回的 error 文本可以直接展示给用户，且不包含响应体，避免把发布源内容透出到界面。
func (s *Server) fetchReleases(ctx context.Context) ([]releaseInfo, error) {
	feed := strings.TrimSpace(s.updateFeed)
	if feed == "" {
		feed = defaultUpdateFeed
	}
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
