// Package importer 把已有静态站点（Hexo / Hugo）的内容迁移进 MarkForge 项目。
//
// 设计边界：
//   - 只搬运 Markdown 与静态资源，不猜测源站点的主题、构建配置；
//   - 目标文件已存在时跳过而不是覆盖，迁移永远不破坏现有文章；
//   - TOML front-matter（+++）暂不支持，跳过并在报告里明确说明；
//   - dry-run 只扫描与校验，不写任何文件。
package importer

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/markforge/markforge/internal/content"
)

// Options 描述一次导入。
type Options struct {
	Source     string // 源站点根目录
	Root       string // 目标 MarkForge 项目根目录
	ContentDir string // 目标内容目录（默认 content）
	StaticDir  string // 目标静态目录（默认 static）
	Kind       string // auto | hexo | hugo
	DryRun     bool
}

// Report 是导入结果。
type Report struct {
	Kind     string   `json:"kind"`
	Source   string   `json:"source"`
	Imported int      `json:"imported"`
	Skipped  int      `json:"skipped"`
	Assets   int      `json:"assets"`
	Files    []string `json:"files"`
	Warnings []string `json:"warnings"`
}

func (r *Report) warn(format string, args ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, args...))
}

// Detect 根据目录结构识别源站点类型。
func Detect(src string) (string, bool) {
	if dirExists(filepath.Join(src, "source", "_posts")) {
		return "hexo", true
	}
	if dirExists(filepath.Join(src, "content")) {
		return "hugo", true
	}
	return "", false
}

// Run 执行导入。
func Run(o Options) (*Report, error) {
	src, err := filepath.Abs(o.Source)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(o.Root)
	if err != nil {
		return nil, err
	}
	if !dirExists(src) {
		return nil, fmt.Errorf("源目录不存在: %s", src)
	}
	if o.ContentDir == "" {
		o.ContentDir = "content"
	}
	if o.StaticDir == "" {
		o.StaticDir = "static"
	}
	o.Source, o.Root = src, root

	kind := strings.ToLower(strings.TrimSpace(o.Kind))
	if kind == "" || kind == "auto" {
		detected, ok := Detect(src)
		if !ok {
			return nil, fmt.Errorf("无法识别源站点类型（支持 Hexo: source/_posts，Hugo: content/）")
		}
		kind = detected
	}
	rep := &Report{Kind: kind, Source: src, Files: []string{}, Warnings: []string{}}
	switch kind {
	case "hexo":
		err = importHexo(o, rep)
	case "hugo":
		err = importHugo(o, rep)
	default:
		err = fmt.Errorf("不支持的导入类型 %q（可选 auto|hexo|hugo）", kind)
	}
	if err != nil {
		return rep, err
	}
	return rep, nil
}

func importHexo(o Options, rep *Report) error {
	postsRoot := filepath.Join(o.Source, "source", "_posts")
	if !dirExists(postsRoot) {
		return fmt.Errorf("Hexo 源缺少 source/_posts 目录")
	}
	if err := walkFiles(postsRoot, func(p, rel string) error {
		if !strings.HasSuffix(strings.ToLower(rel), ".md") {
			return nil
		}
		destRel := filepath.ToSlash(filepath.Join(o.ContentDir, "posts", rel))
		importPost(p, destPath(o.Root, destRel), destRel, rep, o.DryRun)
		return nil
	}); err != nil {
		return err
	}

	// source/ 下除 _posts、_drafts 之外的资源进入 static/。
	sourceRoot := filepath.Join(o.Source, "source")
	if dirExists(sourceRoot) {
		_ = filepath.WalkDir(sourceRoot, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != sourceRoot {
					name := d.Name()
					if name == "_posts" || name == "_drafts" || strings.HasPrefix(name, ".") {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			rel, rerr := filepath.Rel(sourceRoot, p)
			if rerr != nil {
				return nil
			}
			destRel := filepath.ToSlash(filepath.Join(o.StaticDir, filepath.ToSlash(rel)))
			importAsset(p, destPath(o.Root, destRel), destRel, rep, o.DryRun)
			return nil
		})
	}
	return nil
}

func importHugo(o Options, rep *Report) error {
	contentRoot := filepath.Join(o.Source, "content")
	if !dirExists(contentRoot) {
		return fmt.Errorf("Hugo 源缺少 content 目录")
	}
	if err := walkFiles(contentRoot, func(p, rel string) error {
		if !strings.HasSuffix(strings.ToLower(rel), ".md") {
			return nil
		}
		base := strings.ToLower(filepath.Base(rel))
		if base == "_index.md" {
			rep.Skipped++
			rep.warn("%s: Hugo 列表页 _index.md 不是文章，已跳过", rel)
			return nil
		}
		top := strings.Split(rel, "/")[0]
		var destRel string
		switch top {
		case "posts", "post", "blog":
			destRel = filepath.ToSlash(filepath.Join(o.ContentDir, "posts", strings.TrimPrefix(rel, top+"/")))
		case "pages":
			destRel = filepath.ToSlash(filepath.Join(o.ContentDir, "pages", strings.TrimPrefix(rel, "pages/")))
		default:
			// Hugo 的顶层/其他章节默认按页面处理，避免全部变成博客文章。
			destRel = filepath.ToSlash(filepath.Join(o.ContentDir, "pages", rel))
		}
		importPost(p, destPath(o.Root, destRel), destRel, rep, o.DryRun)
		return nil
	}); err != nil {
		return err
	}

	staticRoot := filepath.Join(o.Source, "static")
	if dirExists(staticRoot) {
		_ = walkFiles(staticRoot, func(p, rel string) error {
			if strings.HasPrefix(filepath.Base(rel), ".") {
				return nil
			}
			destRel := filepath.ToSlash(filepath.Join(o.StaticDir, rel))
			importAsset(p, destPath(o.Root, destRel), destRel, rep, o.DryRun)
			return nil
		})
	}
	return nil
}

// importPost 校验并复制一篇 Markdown。
func importPost(srcFile, destFull, destRel string, rep *Report, dry bool) {
	data, err := os.ReadFile(srcFile)
	if err != nil {
		rep.Skipped++
		rep.warn("%s: 读取失败: %v", destRel, err)
		return
	}
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("+++")) {
		rep.Skipped++
		rep.warn("%s: TOML front-matter（+++）暂不支持，请转换为 YAML 后重试", destRel)
		return
	}
	fm, _, err := content.SplitFrontMatter(data)
	if err != nil {
		rep.Skipped++
		rep.warn("%s: %v", destRel, err)
		return
	}
	if len(fm) > 0 {
		if _, err := content.ParseFrontMatter(fm); err != nil {
			rep.Skipped++
			rep.warn("%s: %v", destRel, err)
			return
		}
	}
	if _, err := os.Stat(destFull); err == nil {
		rep.Skipped++
		rep.warn("%s 已存在，跳过（不覆盖现有内容）", destRel)
		return
	}
	if !dry {
		if err := os.MkdirAll(filepath.Dir(destFull), 0o755); err != nil {
			rep.Skipped++
			rep.warn("%s: 创建目录失败: %v", destRel, err)
			return
		}
		if err := os.WriteFile(destFull, data, 0o644); err != nil {
			rep.Skipped++
			rep.warn("%s: 写入失败: %v", destRel, err)
			return
		}
	}
	rep.Imported++
	rep.Files = append(rep.Files, destRel)
}

// importAsset 复制静态资源；同名文件同样跳过，不覆盖。
func importAsset(srcFile, destFull, destRel string, rep *Report, dry bool) {
	if _, err := os.Stat(destFull); err == nil {
		rep.Skipped++
		rep.warn("%s 已存在，跳过（不覆盖现有资源）", destRel)
		return
	}
	if dry {
		rep.Assets++
		return
	}
	data, err := os.ReadFile(srcFile)
	if err != nil {
		rep.Skipped++
		rep.warn("%s: 读取失败: %v", destRel, err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(destFull), 0o755); err != nil {
		rep.Skipped++
		rep.warn("%s: 创建目录失败: %v", destRel, err)
		return
	}
	if err := os.WriteFile(destFull, data, 0o644); err != nil {
		rep.Skipped++
		rep.warn("%s: 写入失败: %v", destRel, err)
		return
	}
	rep.Assets++
}

func walkFiles(base string, fn func(path, rel string) error) error {
	return filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != base && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(base, p)
		if rerr != nil {
			return nil
		}
		return fn(p, filepath.ToSlash(rel))
	})
}

func destPath(root, rel string) string {
	return filepath.Join(root, filepath.FromSlash(rel))
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
