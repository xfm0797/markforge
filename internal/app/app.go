// Package app 是 MarkForge 桌面应用的装配层：它把 config、content、build、
// server、deploy、credentials 粘合起来，并以 RPC 方法的形式暴露给前端 UI。
//
// 事件流向：
//
//	构建/部署/服务器状态变化 → a.emit → 控制服务器 WebSocket → 前端
package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/markforge/markforge/internal/build"
	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/content"
	"github.com/markforge/markforge/internal/credentials"
	"github.com/markforge/markforge/internal/deploy"
	"github.com/markforge/markforge/internal/license"
	"github.com/markforge/markforge/internal/markdown"
	"github.com/markforge/markforge/internal/plugin"
	"github.com/markforge/markforge/internal/server"
	"github.com/markforge/markforge/internal/theme"

	"gopkg.in/yaml.v3"

	mf "github.com/markforge/markforge"
)

// Version 是应用版本号。
const Version = "0.1.0"

// Event 是推送给前端的事件。
type Event struct {
	Type    string `json:"type"`
	Payload any    `json:"payload,omitempty"`
}

// EventFunc 由上层（rpc/webui）注册，用于把事件推给前端。
type EventFunc func(Event)

// App 是应用实例（一个站点项目对应一个实例）。
type App struct {
	root   string
	creds  credentials.Store
	loader *theme.Loader
	lic    *license.Manager

	mu     sync.RWMutex
	cfg    *config.Config
	reg    *plugin.Registry
	server *server.Server
	logs   []string

	emit   EventFunc
	ctx    context.Context
	cancel context.CancelFunc

	buildMu sync.Mutex
	lastRes *build.Result

	// saveMu 串行化「读取当前版本 → 比对 → 写盘」。
	// 中间任何一段被打断，两个窗口用同一个 version 并发保存时就都会通过
	// 乐观锁检查，后写入者静默覆盖前者的内容。
	saveMu sync.Mutex

	// 文章索引缓存：搜索框每次输入都会调用 Posts()，
	// 解析 500 篇文章约 18ms；缓存解析结果并预先生成小写检索串后降到 1ms 级。
	postsMu  sync.Mutex
	postsIdx *postsIndex
}

// postsIndex 是文章列表的只读索引（含检索用的预计算串）。
type postsIndex struct {
	fp    string
	posts []*content.Post
	// hay 与 posts 一一对应：标题 + 正文 + 标签的小写拼接，供全文搜索直接比较。
	hay []string
}

// Open 打开已有项目（root 下必须存在 config.yaml）。
func Open(root string, emit EventFunc) (*App, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(abs, config.FileName)); err != nil {
		return nil, fmt.Errorf("%s 不是 MarkForge 项目（缺少 config.yaml）", abs)
	}
	cfg, err := config.Load(abs)
	if err != nil {
		return nil, err
	}
	return newApp(abs, cfg, emit), nil
}

// Create 创建新项目：写入 config.yaml、复制默认主题、生成示例文章。
func Create(root string, emit EventFunc) (*App, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(abs, config.FileName)); err == nil {
		return nil, fmt.Errorf("%s 已是 MarkForge 项目", abs)
	}
	cfg := config.Default()
	cfg.Site.BaseURL = "http://localhost:4000"
	if err := cfg.Save(abs); err != nil {
		return nil, err
	}
	for _, d := range []string{"content/posts", "content/pages", "static/uploads", "plugins"} {
		if err := os.MkdirAll(filepath.Join(abs, d), 0o755); err != nil {
			return nil, err
		}
	}
	// 落地内置主题，方便用户直接修改
	loader := &theme.Loader{Dir: "", Builtin: BuiltinThemes}
	if t, err := loader.Load(cfg.Theme.Name); err == nil && t.Builtin {
		if err := copyThemeToProject(t, filepath.Join(abs, "themes", cfg.Theme.Name)); err != nil {
			return nil, fmt.Errorf("落地默认主题失败: %w", err)
		}
	}
	welcome := `---
title: 欢迎使用 MarkForge
date: %s
tags: [开始]
categories: [指南]
description: 三步开始写作：新建文章 → 实时预览 → 一键部署。
---

# 欢迎使用 MarkForge

1. 在左侧新建文章，直接写 Markdown
2. 打开右侧预览，保存即热重载
3. 在「部署」页绑定平台，一键发布

> 这篇文章可以随意修改或删除。
`
	if err := os.WriteFile(filepath.Join(abs, "content", "posts", "hello-markforge.md"),
		[]byte(fmt.Sprintf(welcome, time.Now().Format("2006-01-02 15:04:05"))), 0o644); err != nil {
		return nil, err
	}
	about := `---
title: 关于
layout: page
---

# 关于

用一句话介绍你自己。
`
	if err := os.WriteFile(filepath.Join(abs, "content", "pages", "about.md"), []byte(about), 0o644); err != nil {
		return nil, err
	}
	return newApp(abs, cfg, emit), nil
}

// BuiltinThemes 是内嵌主题文件系统（themes/<name>/...），
// 默认指向二进制内嵌资源，测试可整体替换。
var BuiltinThemes fs.FS = mf.ThemesFS

func newApp(root string, cfg *config.Config, emit EventFunc) *App {
	if emit == nil {
		emit = func(Event) {}
	}
	a := &App{
		root:   root,
		creds:  credentials.New(),
		loader: &theme.Loader{Dir: filepath.Join(root, "themes"), Builtin: BuiltinThemes},
		lic:    license.NewManager(license.DefaultPath()),
		cfg:    cfg,
		reg:    plugin.NewRegistry(nil),
		emit:   emit,
		logs:   []string{},
	}
	a.reg.SetConfig(cfg)
	for _, warning := range a.reg.LoadExternal(filepath.Join(root, "plugins"), root) {
		a.Logger("warn", warning)
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.startLicenseWatch()
	return a
}

// licenseCheckInterval 是后台在线吊销校验的间隔。
const licenseCheckInterval = 5 * time.Minute

// LicenseRefresh 主动向授权服务端确认一次授权状态（界面「立即校验」）。
func (a *App) LicenseRefresh() license.Status {
	st, _ := a.lic.Refresh(a.ctx)
	return st
}

// startLicenseWatch 定期在线校验授权：服务端吊销后立即回落试用并通知界面。
func (a *App) startLicenseWatch() {
	go func() {
		last := a.lic.Status()
		check := func() {
			st, _ := a.lic.Refresh(a.ctx)
			if st.Licensed != last.Licensed || st.Revoked != last.Revoked {
				a.emit(Event{Type: "license.changed", Payload: st})
			}
			last = st
		}
		check()
		ticker := time.NewTicker(licenseCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
				check()
			}
		}
	}()
}

// Root 返回项目根目录。
func (a *App) Root() string { return a.root }

// Config 返回配置的深拷贝（线程安全）。
func (a *App) Config() *config.Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.Clone()
}

// SetEmitter 设置事件回调（在应用启动后由控制服务器注入）。
func (a *App) SetEmitter(fn EventFunc) {
	a.mu.Lock()
	if fn == nil {
		a.emit = func(Event) {}
	} else {
		a.emit = fn
	}
	a.mu.Unlock()
}

// Logger 记录运行日志（环形缓冲 200 条）。
func (a *App) Logger(level, msg string) {
	a.mu.Lock()
	a.logs = append(a.logs, fmt.Sprintf("%s [%s] %s", time.Now().Format("15:04:05"), level, msg))
	if len(a.logs) > 200 {
		a.logs = a.logs[len(a.logs)-200:]
	}
	a.mu.Unlock()
}

// Logs 返回最近日志。
func (a *App) Logs() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]string, len(a.logs))
	copy(out, a.logs)
	return out
}

// Close 释放资源。
func (a *App) Close() {
	a.mu.RLock()
	srv := a.server
	cancel := a.cancel
	a.mu.RUnlock()
	if srv != nil {
		srv.Stop()
	}
	if cancel != nil {
		cancel()
	}
	a.reg.Close()
}

// ---------------------------------------------------------------------------
// 配置
// ---------------------------------------------------------------------------

// SaveConfig 校验并保存配置；开发服务器运行时自动应用。
func (a *App) SaveConfig(cfg *config.Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	cfg = cfg.Clone()
	a.mu.Lock()
	a.cfg = cfg
	srv := a.server
	a.mu.Unlock()
	// Registry 自带锁，必须在 a.mu 之外调用，避免锁序交叉。
	a.reg.SetConfig(cfg)
	if err := cfg.Save(a.root); err != nil {
		return err
	}
	if srv != nil {
		if _, err := srv.UpdateConfig(a.ctx, cfg); err != nil {
			a.Logger("error", "应用配置失败: "+err.Error())
		}
	}
	a.emit(Event{Type: "config.updated"})
	return nil
}

// ---------------------------------------------------------------------------
// 文章管理
// ---------------------------------------------------------------------------

type PostSummary struct {
	SourcePath string   `json:"sourcePath"`
	Title      string   `json:"title"`
	Date       string   `json:"date"`
	Tags       []string `json:"tags"`
	Categories []string `json:"categories"`
	Draft      bool     `json:"draft"`
	WordCount  int      `json:"wordCount"`
	Excerpt    string   `json:"excerpt"`
	Cover      string   `json:"cover"`
	Kind       string   `json:"kind"`
}

// Posts 返回文章列表（支持全文搜索与草稿过滤）。
func (a *App) Posts(query string, includeDrafts bool) ([]PostSummary, error) {
	a.mu.RLock()
	cfg := a.cfg.Clone()
	a.mu.RUnlock()
	idx, err := a.loadIndex(cfg)
	if err != nil {
		return nil, err
	}
	var out []PostSummary
	q := strings.ToLower(strings.TrimSpace(query))
	for i, p := range idx.posts {
		if p.Draft && !includeDrafts {
			continue
		}
		tags := p.Tags
		if tags == nil {
			tags = []string{}
		}
		cats := p.Categories
		if cats == nil {
			cats = []string{}
		}
		sum := PostSummary{
			SourcePath: p.SourcePath,
			Title:      p.Title,
			Date:       p.DateParsed.Format("2006-01-02 15:04"),
			Tags:       tags,
			Categories: cats,
			Draft:      p.Draft,
			WordCount:  p.WordCount,
			Kind:       string(p.Kind),
			Cover:      p.Cover,
		}
		if q != "" && !strings.Contains(idx.hay[i], q) {
			continue
		}
		out = append(out, sum)
	}
	if out == nil {
		out = []PostSummary{}
	}
	return out, nil
}

// loadIndex 返回文章索引，命中指纹缓存时避免重复读盘与解析。
//
// 指纹由 (相对路径, mtime, size) 组成：文件新增/删除/修改都会改变指纹，
// 因此外部编辑器或 CLI 的改动同样能被感知，不需要额外的失效通知。
func (a *App) loadIndex(cfg *config.Config) (*postsIndex, error) {
	dir := cfg.Abs(a.root, cfg.Build.ContentDir)
	fp, err := contentFingerprint(dir)
	if err != nil {
		return nil, err
	}

	a.postsMu.Lock()
	defer a.postsMu.Unlock()
	if a.postsIdx != nil && a.postsIdx.fp == fp {
		return a.postsIdx, nil
	}
	all, err := content.LoadDir(a.root, cfg.Build.ContentDir)
	if err != nil {
		return nil, err
	}
	content.SortPosts(all)
	idx := &postsIndex{fp: fp, posts: all, hay: make([]string, len(all))}
	for i, p := range all {
		idx.hay[i] = strings.ToLower(p.Title + "\n" + p.Body + "\n" + strings.Join(p.Tags, " "))
	}
	a.postsIdx = idx
	return idx, nil
}

// invalidatePosts 主动失效文章缓存（保存/新建/删除后调用）。
func (a *App) invalidatePosts() {
	a.postsMu.Lock()
	a.postsIdx = nil
	a.postsMu.Unlock()
}

// contentFingerprint 计算内容目录的轻量指纹。
// 只做 stat 不做读取，500 个文件约 1ms。
func contentFingerprint(dir string) (string, error) {
	h := sha256.New()
	var buf [64]byte
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(h, "%s|%d|%d\n", filepath.ToSlash(rel), info.ModTime().UnixNano(), info.Size())
		return nil
	})
	if err != nil {
		return "", err
	}
	sum := h.Sum(buf[:0])
	return hex.EncodeToString(sum[:8]), nil
}

// GetPost 读取文章原始内容（front-matter + 正文）。
// ConflictError 表示乐观锁冲突：文章在本次编辑会话之外被修改过。
// RPC 层识别该类型后会给响应附上 code=save-conflict 与服务器当前版本，
// 前端据此提示用户选择「覆盖」还是「加载最新」。
type ConflictError struct {
	Path    string `json:"path"`
	Current string `json:"current"`
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("文章已被其他窗口或程序修改（当前版本 %s），保存前请先确认", e.Current)
}

func (e *ConflictError) Code() string { return "save-conflict" }

// contentVersion 返回内容的版本指纹（sha256 前 16 位十六进制）。
// 用于编辑器的乐观锁：保存时带上打开文章时拿到的版本，
// 不一致说明磁盘内容已变。
func contentVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func (a *App) GetPost(sourcePath string) (map[string]any, error) {
	full, err := a.safeContentPath(sourcePath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"path":    sourcePath,
		"raw":     string(data),
		"version": contentVersion(data),
	}, nil
}

// SavePost 保存文章；path 为相对站点根的路径（content/posts/xxx.md）。
//
// expectedVersion 是乐观锁：非空时与磁盘当前内容的指纹比对，不一致则返回
// *ConflictError 而不落盘——避免两个编辑窗口（或用户在外部编辑器里改过）
// 互相静默覆盖。传空字符串表示「强制覆盖」。
func (a *App) SavePost(sourcePath, raw string, expectedVersion string) (string, error) {
	full, err := a.safeContentPath(sourcePath)
	if err != nil {
		return "", err
	}
	// 锁必须覆盖「版本检查 + 写盘」整个过程：只锁写盘仍会让两个并发保存
	// 读到同一个旧版本，各自通过检查后互相覆盖。
	a.saveMu.Lock()
	defer a.saveMu.Unlock()

	// 乐观锁检查放在写盘之前：磁盘上没有这个文件（新建保存）时视作通过。
	if expectedVersion != "" {
		if cur, err := os.ReadFile(full); err == nil && contentVersion(cur) != expectedVersion {
			return "", &ConflictError{Path: sourcePath, Current: contentVersion(cur)}
		}
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	// 临时文件必须唯一（固定的 full+".tmp" 在并发保存同一篇时会互相覆盖），
	// 且放在同一目录以保证 Rename 是原子操作。
	tmp, err := os.CreateTemp(filepath.Dir(full), ".mf-save-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // 失败路径清理，成功时已被 Rename 掉
	if _, err := tmp.WriteString(raw); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return "", err
	}
	a.invalidatePosts()
	a.Logger("info", "已保存 "+sourcePath)
	a.emit(Event{Type: "posts.changed"})
	// 返回落盘后的新版本指纹，前端把它作为下一次保存的乐观锁基线。
	return contentVersion([]byte(raw)), nil
}

// CreatePost 新建文章，返回文件路径。
func (a *App) CreatePost(title string, kind string, draft bool) (string, error) {
	a.mu.RLock()
	cfg := a.cfg.Clone()
	a.mu.RUnlock()
	if strings.TrimSpace(title) == "" {
		return "", fmt.Errorf("标题不能为空")
	}
	slug := slugify(title)
	if kind != "page" {
		kind = "post"
	}
	dir := "posts"
	if kind == "page" {
		dir = "pages"
	}
	now := time.Now()
	name := now.Format("2006-01-02") + "-" + slug + ".md"
	relPath := filepath.ToSlash(filepath.Join(cfg.Build.ContentDir, dir, name))
	full := filepath.Join(a.root, relPath)
	if _, err := os.Stat(full); err == nil {
		// 同日同名：加序号
		for i := 2; i < 100; i++ {
			alt := fmt.Sprintf("%s-%d.md", strings.TrimSuffix(name, ".md"), i)
			full = filepath.Join(a.root, cfg.Build.ContentDir, dir, alt)
			relPath = filepath.ToSlash(filepath.Join(cfg.Build.ContentDir, dir, alt))
			if _, err := os.Stat(full); err != nil {
				break
			}
		}
	}
	fm, err := buildNewFrontMatter(title, now, draft)
	if err != nil {
		return "", err
	}
	body := fm + "\n# " + strings.ReplaceAll(title, "\n", " ") + "\n\n"
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	// O_EXCL 创建：两个窗口同时新建同名文章时只有一个成功，
	// 不会出现后写者把先写者的文章整个覆盖掉。
	f, err := os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if os.IsExist(err) {
		for i := 2; i < 100; i++ {
			alt := fmt.Sprintf("%s-%d.md", strings.TrimSuffix(name, ".md"), i)
			relPath = filepath.ToSlash(filepath.Join(cfg.Build.ContentDir, dir, alt))
			full = filepath.Join(a.root, relPath)
			f, err = os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err == nil {
				break
			}
			if !os.IsExist(err) {
				return "", err
			}
		}
	}
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(body); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	a.invalidatePosts()
	a.emit(Event{Type: "posts.changed"})
	return relPath, nil
}

// buildNewFrontMatter 生成新文章的 YAML front-matter。
//
// 必须走 YAML 序列化而不是字符串拼接：标题里出现 ": "、"# "、"[" 或以
// 引号/括号开头时（中文标题里非常常见，如「Redis 入门: 从零开始」），
// 手写拼接会产出非法 YAML，导致整篇文章读不出来。
func buildNewFrontMatter(title string, now time.Time, draft bool) (string, error) {
	type newPost struct {
		Title      string   `yaml:"title"`
		Date       string   `yaml:"date"`
		Draft      bool     `yaml:"draft"`
		Tags       []string `yaml:"tags"`
		Categories []string `yaml:"categories"`
	}
	data, err := yaml.Marshal(newPost{
		Title:      strings.TrimSpace(strings.ReplaceAll(title, "\n", " ")),
		Date:       now.Format("2006-01-02 15:04:05"),
		Draft:      draft,
		Tags:       []string{},
		Categories: []string{},
	})
	if err != nil {
		return "", err
	}
	return "---\n" + string(data) + "---\n", nil
}

// DeletePost 删除文章（限制在 content 目录内）。
func (a *App) DeletePost(sourcePath string) error {
	full, err := a.safeContentPath(sourcePath)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil {
		return err
	}
	a.invalidatePosts()
	a.Logger("info", "已删除 "+sourcePath)
	a.emit(Event{Type: "posts.changed"})
	return nil
}

// safeContentPath 防止路径穿越。
func (a *App) safeContentPath(sourcePath string) (string, error) {
	a.mu.RLock()
	cfg := a.cfg.Clone()
	a.mu.RUnlock()
	full := filepath.Clean(filepath.Join(a.root, sourcePath))
	base := filepath.Clean(filepath.Join(a.root, cfg.Build.ContentDir))
	if !strings.HasPrefix(full, base+string(filepath.Separator)) {
		return "", fmt.Errorf("路径越界：%s", sourcePath)
	}
	return full, nil
}

// maxUploadBytes 限制单张粘贴图片的大小（解码后）。
const maxUploadBytes = 10 << 20

// sniffImage 校验解码后的字节确实是常见图片格式。
//
// dataURL 完全由客户端声明 mime，不足为凭；写盘前做一次魔数检查，
// 防止「image/png」名义下的任意二进制（甚至脚本）落进 static/ 并被
// 原样部署到线上。
func sniffImage(data []byte, mimeType string) error {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n": // PNG
		return nil
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF: // JPEG
		return nil
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"): // GIF
		return nil
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP": // WebP
		return nil
	case len(data) >= 12 && string(data[4:8]) == "ftyp": // AVIF / HEIC 系列
		return nil
	case len(data) >= 5 && (bytes.HasPrefix(bytes.TrimSpace(data), []byte("<svg")) ||
		bytes.HasPrefix(bytes.TrimSpace(data), []byte("<?xml"))): // SVG（文本格式）
		return nil
	}
	return fmt.Errorf("文件内容不是受支持的图片格式（声明为 %s）", mimeType)
}

// sanitizeUploadName 清理上传文件名。
//
// 两个硬约束：
//  1. 只保留安全字符（unicode 字母/数字/-/._），其余一律丢弃——
//     控制字符进不了 URL，`#?&%!` 这类符号会让 Markdown 引用断裂；
//  2. 总长按**字节**算不超过 120——中文文件名一个 rune 占 3 字节，
//     按 rune 数截断会悄悄越过 Linux 255 字节的文件名上限，
//     后续 Stat/Write 全部报 ENAMETOOLONG。
func sanitizeUploadName(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	lastDash := false
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7F:
			// 控制字符直接丢弃
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
			lastDash = false
		case unicode.IsSpace(r):
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			// 其余符号丢弃
		}
	}
	name = strings.Trim(b.String(), "-.")
	if name == "" {
		return ""
	}
	ext := filepath.Ext(name)
	if len(ext) > 20 { // 扩展名离谱长时视为无扩展名
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	const maxNameBytes = 120
	if len(base)+len(ext) > maxNameBytes {
		var sb strings.Builder
		used := maxNameBytes - len(ext) - 1 // 留 1 字节余量
		for _, r := range base {
			n := utf8.RuneLen(r)
			if sb.Len()+n > used {
				break
			}
			sb.WriteRune(r)
		}
		base = sb.String()
	}
	return base + ext
}

// UploadMedia 保存粘贴的图片（dataURL），返回站内 URL。
//
// 落盘位置跟随 config 的 build.staticDir（默认 static/），URL 为
// /uploads/<年>/<月>/<清理后的文件名>；同名文件自动加序号而不是覆盖——
// 同名覆盖对博客意味着旧文章里的图片悄悄换成新图。
func (a *App) UploadMedia(dataURL, filename string) (string, error) {
	const prefix = "data:"
	// base64 膨胀约 4/3，先按编码长度粗筛，避免为超大请求分配内存。
	if len(dataURL) > maxUploadBytes*4/3+1024 {
		return "", fmt.Errorf("图片超过 %d MB 上限", maxUploadBytes>>20)
	}
	if !strings.HasPrefix(dataURL, prefix) {
		return "", fmt.Errorf("仅支持 dataURL 格式")
	}
	comma := strings.Index(dataURL, ",")
	if comma < 0 {
		return "", fmt.Errorf("dataURL 格式错误")
	}
	head := dataURL[len(prefix):comma]
	parts := strings.Split(head, ";")
	mimeType := parts[0]
	data, err := base64.StdEncoding.DecodeString(dataURL[comma+1:])
	if err != nil {
		return "", fmt.Errorf("base64 解码失败: %w", err)
	}
	if len(data) > maxUploadBytes {
		return "", fmt.Errorf("图片超过 %d MB 上限", maxUploadBytes>>20)
	}
	if err := sniffImage(data, mimeType); err != nil {
		return "", err
	}
	ext := ""
	for _, e := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".avif"} {
		if mime.TypeByExtension(e) == mimeType || (e == ".jpg" && mimeType == "image/jpg") {
			ext = e
			break
		}
	}
	if ext == "" {
		if i := strings.Index(mimeType, "/"); i >= 0 {
			ext = "." + mimeType[i+1:]
		} else {
			ext = ".bin"
		}
	}
	if filename == "" {
		filename = fmt.Sprintf("paste-%s%s", time.Now().Format("20060102-150405"), ext)
	}
	filename = sanitizeUploadName(filepath.Base(filename))
	if filename == "" {
		filename = fmt.Sprintf("paste-%s%s", time.Now().Format("20060102-150405"), ext)
	}
	if filepath.Ext(filename) == "" {
		filename += ext
	}

	// staticDir 支持绝对路径（站点外），但上传目录始终相对站点根。
	a.mu.RLock()
	staticDir := a.cfg.Build.StaticDir
	a.mu.RUnlock()
	if staticDir == "" {
		staticDir = "static"
	}

	rel := filepath.ToSlash(filepath.Join("uploads", time.Now().Format("2006/01"), filename))
	full := filepath.Join(a.root, staticDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	// 同名自动加序号，绝不覆盖已有文件。
	for i := 2; ; i++ {
		if _, err := os.Stat(full); os.IsNotExist(err) {
			break
		}
		alt := fmt.Sprintf("%s-%d%s", strings.TrimSuffix(filename, filepath.Ext(filename)), i, filepath.Ext(filename))
		rel = filepath.ToSlash(filepath.Join("uploads", time.Now().Format("2006/01"), alt))
		full = filepath.Join(a.root, staticDir, filepath.FromSlash(rel))
		if i > 99 {
			return "", fmt.Errorf("同名文件过多，请整理 %s 目录", staticDir)
		}
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return "", err
	}
	return "/" + rel, nil
}

// ---------------------------------------------------------------------------
// 主题与插件
// ---------------------------------------------------------------------------

// RenderPreview 把 Markdown 原文渲染为 HTML 片段（编辑器实时预览）。
// 与正式构建走同一渲染器与插件管线，保证所见即所得。
func (a *App) RenderPreview(raw string) (string, error) {
	a.mu.RLock()
	cfg := a.cfg.Clone()
	reg := a.reg
	a.mu.RUnlock()

	fmBytes, body, err := content.SplitFrontMatter([]byte(raw))
	if err != nil {
		return "", err
	}
	fm, _ := content.ParseFrontMatter(fmBytes)
	r := markdown.New(markdown.Options{
		Highlight:      cfg.Build.Highlight,
		HighlightStyle: cfg.Build.HighlightStyle,
		Unsafe:         true,
		Math:           true,
	})
	res, err := r.Render(string(body), reg)
	if err != nil {
		return "", err
	}
	// 应用插件的 HTML 变换（外链处理等），与构建一致
	p := &content.Post{FrontMatter: fm}
	pc := &plugin.PageContext{Config: cfg, Post: p, HTML: string(res.HTML)}
	if err := reg.TransformHTML(pc); err != nil {
		return string(res.HTML), nil
	}
	return pc.HTML, nil
}

// ThemeAsset 读取当前主题的静态资源（预览 iframe 与 CSS 加载用）。
func (a *App) ThemeAsset(rel string) ([]byte, error) {
	a.mu.RLock()
	cfg := a.cfg.Clone()
	loader := a.loader
	a.mu.RUnlock()
	th, err := (&theme.Loader{Dir: filepath.Join(a.root, "themes"), Builtin: loader.Builtin}).Load(cfg.Theme.Name)
	if err != nil {
		return nil, err
	}
	return th.ReadAsset(rel)
}

// Themes 返回可用主题列表。
func (a *App) Themes() []*theme.Theme {
	loader := &theme.Loader{Dir: filepath.Join(a.root, "themes"), Builtin: a.loader.Builtin}
	return loader.List()
}

// InstallTheme 把主题复制为项目内的可编辑副本（themes/<name>）。
//
// 内置主题存在二进制里，直接改不了；用户的定制路径应该是"复制一份再改"，
// 这样版本升级不会覆盖自己的修改。
func (a *App) InstallTheme(src, name string) error {
	a.mu.RLock()
	root := a.root
	builtin := a.loader.Builtin
	a.mu.RUnlock()
	if src == "" {
		src = "paper"
	}
	loader := &theme.Loader{Dir: filepath.Join(root, "themes"), Builtin: builtin}
	err := loader.Install(src, filepath.Join(root, "themes", name), name)
	if err != nil {
		return err
	}
	a.emit(Event{Type: "themes.installed", Payload: map[string]string{"name": name, "source": src}})
	return nil
}

// ApplyTheme 切换主题。
func (a *App) ApplyTheme(name string) error {
	a.mu.Lock()
	cfg := a.cfg.Clone()
	a.mu.Unlock()
	loader := &theme.Loader{Dir: filepath.Join(a.root, "themes"), Builtin: a.loader.Builtin}
	th, err := loader.Load(name)
	if err != nil {
		return fmt.Errorf("主题 %q 不存在: %w", name, err)
	}
	cfg.Theme.Name = name
	cfg.Theme.Params = th.Defaults()
	return a.SaveConfig(cfg)
}

// ThemeParams 读取当前主题参数（含默认值合并）。
func (a *App) ThemeParams() map[string]any {
	cfg := a.Config()
	th, err := (&theme.Loader{Dir: filepath.Join(a.root, "themes"), Builtin: a.loader.Builtin}).Load(cfg.Theme.Name)
	if err != nil {
		return cfg.Theme.Params
	}
	vals := th.Defaults()
	for k, v := range cfg.Theme.Params {
		vals[k] = v
	}
	return vals
}

// SaveThemeParams 保存主题参数。
func (a *App) SaveThemeParams(params map[string]any) error {
	cfg := a.Config()
	cfg.Theme.Params = params
	return a.SaveConfig(cfg)
}

// Plugins 返回插件列表（内置 + 进程外）。
func (a *App) Plugins() []map[string]any {
	a.mu.RLock()
	cfg := a.cfg.Clone()
	a.mu.RUnlock()
	a.reg.SetConfig(cfg)
	out := []map[string]any{}
	for _, d := range a.reg.List() {
		pc, enabled := a.reg.Enabled(d.Name)
		out = append(out, map[string]any{
			"name":        d.Name,
			"displayName": d.DisplayName,
			"version":     d.Version,
			"description": d.Description,
			"author":      d.Author,
			"builtin":     d.Command == nil,
			"enabled":     enabled,
			"options":     d.Options,
			"values":      pc.Options,
			"command":     d.Command,
		})
	}
	return out
}

// SetPluginEnabled 启用/禁用插件。
func (a *App) SetPluginEnabled(name string, enabled bool) error {
	cfg := a.Config()
	found := false
	for i := range cfg.Plugins {
		if cfg.Plugins[i].Name == name {
			cfg.Plugins[i].Enabled = config.Bool(enabled)
			found = true
			break
		}
	}
	if !found {
		cfg.Plugins = append(cfg.Plugins, config.PluginConfig{Name: name, Enabled: config.Bool(enabled)})
	}
	return a.SaveConfig(cfg)
}

// SavePluginOptions 保存插件参数。
func (a *App) SavePluginOptions(name string, options map[string]any) error {
	cfg := a.Config()
	found := false
	for i := range cfg.Plugins {
		if cfg.Plugins[i].Name == name {
			cfg.Plugins[i].Options = options
			found = true
			break
		}
	}
	if !found {
		cfg.Plugins = append(cfg.Plugins, config.PluginConfig{Name: name, Options: options})
	}
	return a.SaveConfig(cfg)
}

// ---------------------------------------------------------------------------
// 构建、预览与部署
// ---------------------------------------------------------------------------

// Build 执行生产构建。
func (a *App) Build() (*build.Result, error) {
	a.buildMu.Lock()
	defer a.buildMu.Unlock()
	a.mu.RLock()
	cfg := a.cfg.Clone()
	// 部署与手动构建均为生产构建：草稿不进入 dist
	cfg.Build.Drafts = false
	cfg.Server.DraftMode = false
	a.mu.RUnlock()

	b := build.New(a.root, cfg, a.reg, a.loader).
		WithLogger(a.Logger).
		WithProgress(func(p build.Progress) {
			a.emit(Event{Type: "build.progress", Payload: p})
		})
	res, err := b.Build(a.ctx)
	if err != nil {
		a.emit(Event{Type: "build.error", Payload: map[string]string{"error": err.Error()}})
		return nil, err
	}
	a.mu.Lock()
	a.lastRes = res
	a.mu.Unlock()
	a.emit(Event{Type: "build.done", Payload: res})
	return res, nil
}

// StartPreview 启动本地开发服务器（带草稿模式开关）。
func (a *App) StartPreview(drafts bool) (*server.Status, error) {
	a.mu.Lock()
	if a.server == nil {
		cfg := a.cfg.Clone()
		cfg.Server.DraftMode = drafts
		cfg.Build.Drafts = drafts
		srv := server.New(a.root, cfg, a.reg,
			&theme.Loader{Dir: filepath.Join(a.root, "themes"), Builtin: a.loader.Builtin},
			a.Logger)
		// 预览重建与「手动构建 / 部署构建」共用同一把锁。
		// 两者默认都写 dist，交叉执行会让一边读到另一边的半成品产物。
		srv.SetBuildLock(&a.buildMu)
		a.server = srv
	}
	srv := a.server
	a.mu.Unlock()

	st := srv.Status()
	if st.Running {
		if st.Drafts != drafts {
			if _, err := srv.SetDrafts(a.ctx, drafts); err != nil {
				return nil, err
			}
		}
	} else {
		if _, err := srv.SetDrafts(a.ctx, drafts); err != nil {
			return nil, err
		}
		if err := srv.Start(a.ctx); err != nil {
			return nil, err
		}
	}
	st = srv.Status()
	a.emit(Event{Type: "server.status", Payload: st})
	return &st, nil
}

// StopPreview 停止本地服务器。
func (a *App) StopPreview() {
	if a.server != nil {
		a.server.Stop()
	}
	a.emit(Event{Type: "server.status", Payload: a.serverStatus()})
}

func (a *App) serverStatus() *server.Status {
	if a.server == nil {
		return nil
	}
	st := a.server.Status()
	return &st
}

// PreviewStatus 返回预览服务器状态。
func (a *App) PreviewStatus() *server.Status { return a.serverStatus() }

// DeployTargets 返回平台元信息与当前配置。
func (a *App) DeployTargets() []map[string]any {
	cfg := a.Config()
	out := []map[string]any{}
	for _, d := range deploy.All() {
		stored := ""
		if v, err := a.creds.Get(credentials.KeyName(d.Name())); err == nil {
			stored = credentials.Mask(v)
		}
		fields := d.RequiredFields()
		// 合并当前配置值
		values := map[string]any{}
		switch d.Name() {
		case "github":
			values = map[string]any{"owner": cfg.Deploy.GitHub.Owner, "repo": cfg.Deploy.GitHub.Repo,
				"branch": cfg.Deploy.GitHub.Branch, "domain": cfg.Deploy.GitHub.Domain}
		case "cloudflare":
			values = map[string]any{"accountId": cfg.Deploy.Cloudflare.AccountID, "projectName": cfg.Deploy.Cloudflare.ProjectName,
				"branch": cfg.Deploy.Cloudflare.Branch}
		case "netlify":
			values = map[string]any{"siteId": cfg.Deploy.Netlify.SiteID}
		case "vercel":
			values = map[string]any{"project": cfg.Deploy.Vercel.Project, "teamId": cfg.Deploy.Vercel.TeamID}
		}
		out = append(out, map[string]any{
			"name":        d.Name(),
			"label":       d.Label(),
			"description": d.Description(),
			"fields":      fields,
			"values":      values,
			"tokenSet":    stored != "",
			"tokenMasked": stored,
			"active":      cfg.Deploy.Target == d.Name(),
		})
	}
	return out
}

// SaveDeployConfig 更新平台参数并切换目标平台。
func (a *App) SaveDeployConfig(target string, values map[string]any) error {
	cfg := a.Config()
	switch target {
	case "github":
		cfg.Deploy.GitHub.Owner = strOf(values, "owner")
		cfg.Deploy.GitHub.Repo = strOf(values, "repo")
		cfg.Deploy.GitHub.Branch = strOf(values, "branch")
		cfg.Deploy.GitHub.Domain = strOf(values, "domain")
	case "cloudflare":
		cfg.Deploy.Cloudflare.AccountID = strOf(values, "accountId")
		cfg.Deploy.Cloudflare.ProjectName = strOf(values, "projectName")
		cfg.Deploy.Cloudflare.Branch = strOf(values, "branch")
	case "netlify":
		cfg.Deploy.Netlify.SiteID = strOf(values, "siteId")
	case "vercel":
		cfg.Deploy.Vercel.Project = strOf(values, "project")
		cfg.Deploy.Vercel.TeamID = strOf(values, "teamId")
	default:
		return fmt.Errorf("未知平台 %q", target)
	}
	cfg.Deploy.Target = target
	return a.SaveConfig(cfg)
}

// SetDeployToken 保存平台 Token 到系统凭据库。
func (a *App) SetDeployToken(target, token string) error {
	if _, err := deploy.Get(target); err != nil {
		return err
	}
	if err := a.creds.Set(credentials.KeyName(target), strings.TrimSpace(token)); err != nil {
		return fmt.Errorf("保存凭据失败: %w", err)
	}
	a.Logger("info", "已保存 "+target+" 凭据")
	return nil
}

// RemoveDeployToken 删除平台 Token。
func (a *App) RemoveDeployToken(target string) error {
	return a.creds.Delete(credentials.KeyName(target))
}

// LicenseStatus 返回本机授权状态（未激活或无效时即试用版）。
func (a *App) LicenseStatus() license.Status {
	return a.lic.Status()
}

// ActivateLicense 校验并保存授权码。
func (a *App) ActivateLicense(key string) (license.Status, error) {
	st, err := a.lic.Activate(key)
	if err != nil {
		return st, err
	}
	// 激活后立刻向服务端确认：已吊销的授权不会因为重新粘贴而"复活"
	if online, _ := a.lic.Refresh(a.ctx); online.Revoked {
		a.emit(Event{Type: "license.changed", Payload: online})
		return online, license.ErrRevoked
	}
	st = a.lic.Status()
	a.Logger("info", "授权已激活："+st.Edition)
	a.emit(Event{Type: "license.changed", Payload: st})
	return st, nil
}

// DeactivateLicense 移除本机授权，回到试用版。
func (a *App) DeactivateLicense() error {
	if err := a.lic.Deactivate(); err != nil {
		return err
	}
	a.emit(Event{Type: "license.changed", Payload: a.lic.Status()})
	return nil
}

// RunDeploy 构建并部署到目标平台，返回结果与日志。
func (a *App) RunDeploy(target string) (*deploy.Result, error) {
	d, err := deploy.Get(target)
	if err != nil {
		return nil, err
	}
	// 部署是授权版功能；先在线确认一次，保证吊销实时生效。
	_, _ = a.lic.Refresh(a.ctx)
	st := a.lic.Status()
	if st.Revoked {
		return nil, license.ErrRevoked
	}
	if !st.Licensed {
		return nil, license.ErrTrialRestricted
	}
	if !st.HasFeature(license.FeatureDeploy) {
		return nil, license.ErrFeatureMissing
	}
	token, err := a.creds.Get(credentials.KeyName(target))
	if err != nil {
		return nil, fmt.Errorf("未配置 %s Token，请先在部署页完成授权", d.Label())
	}

	// 部署使用独立的输出目录，原因有二：
	//  1. 与开发服务器共用 dist 时，保存文件触发的重建会和本次构建交叉写盘，
	//     可能把半成品上传到线上；
	//  2. 预览可能处于草稿模式，独立的目录可以确保线上产物一定不含草稿。
	a.mu.RLock()
	cfg := a.cfg.Clone()
	a.mu.RUnlock()
	cfg.Build.Drafts = false
	cfg.Server.DraftMode = false
	cfg.Build.CleanOutput = true
	outDir := filepath.Join(a.root, ".markforge", "deploy-dist")
	cfg.Build.OutputDir = outDir
	if err := os.RemoveAll(outDir); err != nil {
		return nil, err
	}

	a.buildMu.Lock()
	b := build.New(a.root, cfg, a.reg, a.loader).
		WithLogger(a.Logger).
		WithProgress(func(p build.Progress) {
			a.emit(Event{Type: "build.progress", Payload: p})
		})
	_, err = b.Build(a.ctx)
	a.buildMu.Unlock()
	if err != nil {
		a.emit(Event{Type: "deploy.error", Payload: map[string]string{"error": err.Error()}})
		return nil, fmt.Errorf("构建失败: %w", err)
	}

	req := &deploy.Request{
		DistDir: outDir,
		Cfg:     cfg,
		Token:   token,
		Log: func(level, msg string) {
			a.Logger(level, "[deploy] "+msg)
			a.emit(Event{Type: "deploy.log", Payload: map[string]string{"level": level, "message": msg}})
		},
	}
	out, err := d.Deploy(a.ctx, req)
	if err != nil {
		a.emit(Event{Type: "deploy.error", Payload: map[string]string{"error": err.Error()}})
		return nil, err
	}
	a.emit(Event{Type: "deploy.done", Payload: out})
	return out, nil
}

// Stats 返回仪表盘数据。
func (a *App) Stats() map[string]any {
	cfg := a.Config()
	posts, _ := content.LoadDir(a.root, cfg.Build.ContentDir)
	var drafts, words int
	for _, p := range posts {
		words += p.WordCount
		if p.Draft {
			drafts++
		}
	}
	st := map[string]any{
		"root":         a.root,
		"posts":        len(posts),
		"drafts":       drafts,
		"words":        words,
		"theme":        cfg.Theme.Name,
		"baseURL":      cfg.Site.BaseURL,
		"lastBuild":    a.lastRes,
		"preview":      a.serverStatus(),
		"deployTarget": cfg.Deploy.Target,
	}
	return st
}

func strOf(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		return strings.TrimSpace(fmt.Sprint(v))
	}
	return ""
}

func slugify(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	last := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
			last = false
		} else if !last && b.Len() > 0 {
			b.WriteByte('-')
			last = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return fmt.Sprintf("post-%d", time.Now().Unix())
	}
	return out
}

// RandomToken 生成会话鉴权 token。
func RandomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// copyThemeToProject 把主题（内置或外部）落到项目的 themes/ 目录。
func copyThemeToProject(t *theme.Theme, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	mb, err := t.ManifestYAML()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dst, "theme.yaml"), mb, 0o644); err != nil {
		return err
	}
	// layouts
	for name, src := range t.Layouts {
		full := filepath.Join(dst, "layouts", filepath.FromSlash(name)+".html")
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
			return err
		}
	}
	// assets
	for _, rel := range t.AssetList {
		data, err := t.ReadAsset(rel)
		if err != nil {
			return err
		}
		full := filepath.Join(dst, "assets", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
