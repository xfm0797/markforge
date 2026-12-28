// Package deploy 实现「一键部署」：构建产物 → 平台适配器 → 返回预览链接。
//
// 适配器实现 Deployer 接口，新增平台只需三步：
//  1. 在 config.DeployConfig 中为目标平台增加参数结构体；
//  2. 实现 Deployer 并在 All() 中注册；
//  3. 前端部署页自动生成对应的表单（由 RequiredFields 驱动）。
//
// Token 不经过 config.yaml：由调用方从 internal/credentials 取出后放入 Request。
package deploy

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"lukechampine.com/blake3"

	"github.com/markforge/markforge/internal/config"
)

// File 是待部署的一个文件。
//
// 文件内容不常驻内存：CollectFiles 算完哈希就丢弃，上传时按需 Load。
// 一次性把所有产物读进内存会让峰值与 dist 体积同阶，含图片/视频的站点
// 很容易因此被系统 OOM 掉。
type File struct {
	Path   string // 站内绝对路径，如 /index.html
	Size   int64
	SHA1   string // hex（Netlify/Vercel），未请求时为空
	Blake3 string // hex（Cloudflare），未请求时为空
	CT     string // Content-Type 猜测

	diskPath string // dist 内的真实路径；合成文件为空
	content  []byte // 合成文件（如 CNAME）的内容
}

// Load 读取文件内容（合成文件直接返回内存内容）。
func (f *File) Load() ([]byte, error) {
	if f.diskPath == "" {
		return f.content, nil
	}
	return os.ReadFile(f.diskPath)
}

// HashFlags 指定需要计算哪些哈希：各平台各取所需，少算一遍 BLAKE3
// 在大站点上是实打实的 CPU 节省。
type HashFlags struct {
	SHA1   bool
	Blake3 bool
}

// Request 是一次部署请求。
type Request struct {
	DistDir string
	Cfg     *config.Config
	Token   string
	Log     func(level, msg string)
	// HTTPClient 允许测试注入（指向 httptest 服务器）。
	HTTPClient *http.Client
}

// Result 是部署结果。
type Result struct {
	URL          string        `json:"url"`
	DeploymentID string        `json:"deploymentId"`
	Files        int           `json:"files"`
	Bytes        int64         `json:"bytes"`
	Duration     time.Duration `json:"duration"`
	Logs         []string      `json:"logs"`
}

// Field 描述平台参数表单的一项（驱动前端自动渲染）。
type Field struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"` // text|password|number|select
	Required bool   `json:"required"`
	Help     string `json:"help"`
}

// Deployer 是平台适配器接口。
type Deployer interface {
	Name() string
	Label() string
	Description() string
	RequiredFields() []Field
	Deploy(ctx context.Context, req *Request) (*Result, error)
}

// All 返回全部已注册适配器（保持稳定顺序）。
func All() []Deployer {
	return []Deployer{
		&GitHubDeployer{},
		&CloudflareDeployer{},
		&NetlifyDeployer{},
		&VercelDeployer{},
	}
}

// Get 按名称查找适配器。
func Get(name string) (Deployer, error) {
	for _, d := range All() {
		if d.Name() == name {
			return d, nil
		}
	}
	return nil, fmt.Errorf("未知的部署平台 %q（可用: github, cloudflare, netlify, vercel）", name)
}

// ---------------------------------------------------------------------------
// 公共工具
// ---------------------------------------------------------------------------

// CollectFiles 扫描 dist 目录并计算指定平台所需的哈希。
func CollectFiles(distDir string, flags HashFlags) ([]*File, int64, error) {
	var files []*File
	var total int64
	err := filepath.WalkDir(distDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(distDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ".markforge-build.json" {
			return nil
		}
		ct := mime.TypeByExtension(path.Ext(rel))
		if ct == "" {
			ct = "application/octet-stream"
		}
		f := &File{
			Path:     "/" + rel,
			Size:     int64(len(data)),
			CT:       ct,
			diskPath: p,
		}
		if flags.SHA1 {
			h1 := sha1.Sum(data)
			f.SHA1 = hex.EncodeToString(h1[:])
		}
		if flags.Blake3 {
			h3 := blake3.Sum256(data)
			f.Blake3 = hex.EncodeToString(h3[:])
		}
		files = append(files, f)
		total += int64(len(data))
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, total, nil
}

// logger 包装日志回调，同时把日志收集进结果。
type logger struct {
	fn   func(level, msg string)
	logs []string
	mu   sync.Mutex
}

func (l *logger) infof(format string, args ...any)  { l.log("info", format, args...) }
func (l *logger) warnf(format string, args ...any)  { l.log("warn", format, args...) }
func (l *logger) errorf(format string, args ...any) { l.log("error", format, args...) }

func (l *logger) log(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.mu.Lock()
	l.logs = append(l.logs, "["+level+"] "+msg)
	l.mu.Unlock()
	if l.fn != nil {
		l.fn(level, msg)
	}
}

func httpClient(req *Request) *http.Client {
	if req.HTTPClient != nil {
		return req.HTTPClient
	}
	return &http.Client{Timeout: 120 * time.Second}
}

// apiErr 把非 2xx 响应转换成带响应体的错误。
func apiErr(resp *http.Response, body []byte, action string) error {
	preview := string(body)
	if len(preview) > 400 {
		preview = preview[:400] + "…"
	}
	return fmt.Errorf("%s 失败（HTTP %d）: %s", action, resp.StatusCode, strings.TrimSpace(preview))
}

// readBody 读取并限制响应体大小。
func readBody(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}
