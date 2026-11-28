package app

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/content"
)

// 站点质量体检：只看内容本身（不触发构建），给出可解释的分数与问题列表。
// 前端「概览」与「部署」页都复用它，保证看到的是同一套结论。
const (
	AuditError   = "error"
	AuditWarning = "warning"
	AuditInfo    = "info"
)

// AuditIssue 是一条体检问题。
type AuditIssue struct {
	Level   string `json:"level"` // error | warning | info
	Code    string `json:"code"`
	Message string `json:"message"`
	Path    string `json:"path,omitempty"`
}

// AuditStats 汇总体检覆盖到的内容规模。
type AuditStats struct {
	Posts         int `json:"posts"`
	Pages         int `json:"pages"`
	Drafts        int `json:"drafts"`
	Words         int `json:"words"`
	Errors        int `json:"errors"`
	Warnings      int `json:"warnings"`
	Infos         int `json:"infos"`
	LinksChecked  int `json:"linksChecked"`
	ImagesChecked int `json:"imagesChecked"`
}

// SiteAuditResult 是站点体检结果。
type SiteAuditResult struct {
	Score     int          `json:"score"`
	Issues    []AuditIssue `json:"issues"`
	Stats     AuditStats   `json:"stats"`
	CheckedAt string       `json:"checkedAt"`
}

// markdownLinkRE 匹配行内链接/图片：![alt](url) 与 [text](url)。
// 目标两侧可能带 <>，末尾可能带 "title"，这里一并吃掉。
var markdownLinkRE = regexp.MustCompile(`!?\[[^\]]*\]\(\s*<?([^)\s>]+)>?(\s+"[^"]*")?\s*\)`)

// SiteAudit 扫描全部内容并返回体检结果。
func (a *App) SiteAudit() (*SiteAuditResult, error) {
	cfg := a.Config()
	all, err := content.LoadDir(a.root, cfg.Build.ContentDir)
	if err != nil {
		return nil, fmt.Errorf("读取内容失败: %w", err)
	}
	content.SortPosts(all)

	res := &SiteAuditResult{
		Issues:    []AuditIssue{},
		CheckedAt: time.Now().Format(time.RFC3339),
	}
	st := &res.Stats

	// 先算 URL，用于重复固定链接与站内绝对路径的校验。
	urlPaths := map[string][]string{}
	for _, p := range all {
		key := auditURLKey(auditPostURL(p, cfg.Build.Permalink))
		urlPaths[key] = append(urlPaths[key], p.SourcePath)
		if p.Kind == content.KindPage {
			st.Pages++
		} else {
			st.Posts++
		}
		st.Words += p.WordCount
	}
	for key, paths := range urlPaths {
		if len(paths) > 1 {
			res.Issues = append(res.Issues, AuditIssue{
				Level:   AuditError,
				Code:    "duplicate-permalink",
				Message: fmt.Sprintf("固定链接 /%s/ 被多篇文章占用：%s", key, strings.Join(uniqueStrings(paths), "、")),
				Path:    paths[0],
			})
		}
	}

	titlePaths := map[string][]string{}
	add := func(level, code, msg, p string) {
		res.Issues = append(res.Issues, AuditIssue{Level: level, Code: code, Message: msg, Path: p})
	}

	now := time.Now()
	for _, p := range all {
		if p.Draft {
			st.Drafts++
		}
		if strings.TrimSpace(p.Title) == "" || (auditFrontMatterTitle(p.Raw) == "" && !auditHasH1(p.Body)) {
			add(AuditWarning, "missing-title", "文章缺少标题（建议在 front-matter 中写 title）", p.SourcePath)
		}
		if strings.TrimSpace(p.Body) == "" {
			add(AuditWarning, "empty-body", "正文为空", p.SourcePath)
		}
		lowerTitle := strings.ToLower(strings.TrimSpace(p.Title))
		if lowerTitle != "" {
			titlePaths[lowerTitle] = append(titlePaths[lowerTitle], p.SourcePath)
		}
		if !p.Draft && p.Description == "" && p.Summary == "" {
			add(AuditWarning, "missing-description", "缺少描述（description/summary），会影响搜索结果与分享摘要", p.SourcePath)
		}
		if !p.Draft && p.DateParsed.After(now) {
			add(AuditWarning, "future-date", "发布日期在未来："+p.DateParsed.Format("2006-01-02 15:04"), p.SourcePath)
		}
		a.auditLinks(cfg, p, urlPaths, st, add)
	}
	for _, paths := range titlePaths {
		if len(paths) > 1 {
			add(AuditWarning, "duplicate-title",
				"存在同名文章："+strings.Join(uniqueStrings(paths), "、"), paths[0])
		}
	}
	if st.Drafts > 0 {
		add(AuditInfo, "drafts", fmt.Sprintf("有 %d 篇草稿尚未发布", st.Drafts), "")
	}
	if strings.TrimSpace(cfg.Site.BaseURL) == "" {
		add(AuditWarning, "missing-base-url", "未配置 site.baseURL，RSS 与分享链接会不正确", "config.yaml")
	}

	for _, is := range res.Issues {
		switch is.Level {
		case AuditError:
			st.Errors++
		case AuditWarning:
			st.Warnings++
		default:
			st.Infos++
		}
	}
	sort.SliceStable(res.Issues, func(i, j int) bool {
		ri, rj := auditLevelRank(res.Issues[i].Level), auditLevelRank(res.Issues[j].Level)
		if ri != rj {
			return ri < rj
		}
		return res.Issues[i].Path < res.Issues[j].Path
	})

	// 扣分规则保持直观：错误最重，警告次之，提示很轻。
	penalty := st.Errors*10 + st.Warnings*3 + st.Infos
	if penalty > 100 {
		penalty = 100
	}
	res.Score = 100 - penalty
	return res, nil
}

// auditLinks 检查正文里的图片与站内链接。
func (a *App) auditLinks(cfg *config.Config, p *content.Post, urls map[string][]string, st *AuditStats, add func(level, code, msg, path string)) {
	body := auditStripCodeFences(p.Body)
	for _, m := range markdownLinkRE.FindAllStringSubmatch(body, -1) {
		isImage := strings.HasPrefix(m[0], "!")
		target := auditCleanTarget(m[1])
		if target == "" {
			continue
		}
		if isImage {
			st.ImagesChecked++
			if !a.auditImageExists(cfg, p, target) {
				add(AuditError, "missing-image", "引用的图片不存在："+target, p.SourcePath)
			}
			continue
		}
		if strings.HasSuffix(strings.ToLower(target), ".md") || strings.HasSuffix(strings.ToLower(target), ".markdown") {
			st.LinksChecked++
			if !a.auditMarkdownLinkExists(cfg, p, target) {
				add(AuditWarning, "broken-link", "链接指向的文章不存在："+target, p.SourcePath)
			}
			continue
		}
		if strings.HasPrefix(target, "/") {
			st.LinksChecked++
			if !auditSitePathExists(a.root, cfg, target, urls) {
				add(AuditWarning, "broken-link", "站内链接不存在："+target, p.SourcePath)
			}
		}
	}
}

// auditPostURL 与构建器保持一致的 URL 规则。
func auditPostURL(p *content.Post, pattern string) string {
	if p.Kind != content.KindPage {
		return content.Permalink(p, pattern)
	}
	rel := strings.TrimPrefix(filepath.ToSlash(p.RelPath), "pages/")
	rel = strings.TrimSuffix(rel, path.Ext(rel))
	if rel == "index" || rel == "" {
		return "/"
	}
	if p.Slug != "" {
		dir := path.Dir(rel)
		if dir == "." {
			rel = p.Slug
		} else {
			rel = path.Join(dir, p.Slug)
		}
	}
	return "/" + strings.Trim(rel, "/") + "/"
}

func auditURLKey(u string) string { return strings.Trim(u, "/") }

// auditCleanTarget 去掉锚点/查询串，并过滤外链与非文件协议。
func auditCleanTarget(raw string) string {
	t := strings.TrimSpace(raw)
	t = strings.Trim(t, "<>")
	if i := strings.IndexAny(t, "#?"); i >= 0 {
		t = t[:i]
	}
	if t == "" {
		return ""
	}
	lower := strings.ToLower(t)
	if strings.Contains(t, "://") || strings.HasPrefix(t, "//") ||
		strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "tel:") ||
		strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "javascript:") {
		return ""
	}
	return t
}

// auditImageExists 图片必须能在静态目录或内容目录中找到。
func (a *App) auditImageExists(cfg *config.Config, p *content.Post, target string) bool {
	if strings.HasPrefix(target, "/") {
		rel := strings.TrimPrefix(target, "/")
		if strings.HasPrefix(rel, "assets/") { // 主题资源，构建时统一复制
			return true
		}
		return auditFileExists(filepath.Join(cfg.Abs(a.root, cfg.Build.StaticDir), filepath.FromSlash(rel)))
	}
	return auditFileExists(filepath.Join(cfg.Abs(a.root, cfg.Build.ContentDir),
		filepath.FromSlash(path.Dir(p.RelPath)), filepath.FromSlash(target)))
}

// auditMarkdownLinkExists 相对 Markdown 链接按内容目录解析。
func (a *App) auditMarkdownLinkExists(cfg *config.Config, p *content.Post, target string) bool {
	if strings.HasPrefix(target, "/") {
		return auditFileExists(filepath.Join(cfg.Abs(a.root, cfg.Build.ContentDir), filepath.FromSlash(strings.TrimPrefix(target, "/"))))
	}
	return auditFileExists(filepath.Join(cfg.Abs(a.root, cfg.Build.ContentDir),
		filepath.FromSlash(path.Dir(p.RelPath)), filepath.FromSlash(target)))
}

// auditSitePathExists 绝对路径可能来自文章、静态文件或构建器生成的固定页面。
func auditSitePathExists(root string, cfg *config.Config, target string, urls map[string][]string) bool {
	key := auditURLKey(target)
	if _, ok := urls[key]; ok {
		return true
	}
	rel := strings.TrimPrefix(target, "/")
	if auditFileExists(filepath.Join(cfg.Abs(root, cfg.Build.StaticDir), filepath.FromSlash(rel))) {
		return true
	}
	switch {
	case strings.HasPrefix(rel, "assets/"), strings.HasPrefix(rel, "uploads/"):
		return true
	case key == "", key == "archives", key == "tags", key == "categories", key == "search":
		return true
	case strings.HasPrefix(key, "tags/"), strings.HasPrefix(key, "categories/"), strings.HasPrefix(key, "page/"):
		return true
	case key == "sitemap.xml", key == "robots.txt", key == "index.xml", key == "atom.xml", key == "feed.xml":
		return true
	}
	return false
}

func auditFileExists(full string) bool {
	info, err := os.Stat(full)
	return err == nil && !info.IsDir()
}

func auditFrontMatterTitle(raw []byte) string {
	fmBytes, _, err := content.SplitFrontMatter(raw)
	if err != nil {
		return ""
	}
	fm, err := content.ParseFrontMatter(fmBytes)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(fm.Title)
}

// auditStripCodeFences 去掉围栏代码块，避免把示例代码里的链接当成真实引用。
func auditStripCodeFences(body string) string {
	var b strings.Builder
	inFence := false
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if !inFence {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func auditHasH1(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "# ") {
			return true
		}
	}
	return false
}

func auditLevelRank(level string) int {
	switch level {
	case AuditError:
		return 0
	case AuditWarning:
		return 1
	default:
		return 2
	}
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
