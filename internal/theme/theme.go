// Package theme 负责主题的发现、解析与热加载。
//
// 主题即一个目录（与 Hexo/Hugo 一致）：
//
//	themes/<name>/
//	├── theme.yaml          # 元信息 + 可视化配置项 schema
//	├── layouts/            # html/template 模板
//	│   ├── base.html       # 骨架，定义 {{define "base"}}
//	│   ├── index.html      # 首页（定义 main 块）
//	│   ├── post.html       # 文章详情
//	│   ├── page.html       # 独立页面
//	│   ├── archive.html    # 归档
//	│   ├── taxonomy.html   # 标签/分类
//	│   ├── 404.html
//	│   └── partials/*.html # 局部模板
//	└── assets/             # 会被原样复制到 dist/assets/
package theme

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Field 是主题参数的可视化配置项（驱动前端表单）。
type Field struct {
	Key     string   `yaml:"key" json:"key"`
	Label   string   `yaml:"label" json:"label"`
	Type    string   `yaml:"type" json:"type"` // text|textarea|bool|color|select|number
	Default any      `yaml:"default" json:"default"`
	Help    string   `yaml:"help" json:"help"`
	Options []Option `yaml:"options" json:"options"`
	Min     *float64 `yaml:"min" json:"min,omitempty"`
	Max     *float64 `yaml:"max" json:"max,omitempty"`
}

// Option 是 select 类型的候选项。
type Option struct {
	Label string `yaml:"label" json:"label"`
	Value string `yaml:"value" json:"value"`
}

// Theme 是加载完成的主题。
type Theme struct {
	Name        string `yaml:"name" json:"name"`
	DisplayName string `yaml:"displayName" json:"displayName"`
	Version     string `yaml:"version" json:"version"`
	Author      string `yaml:"author" json:"author"`
	Description string `yaml:"description" json:"description"`
	License     string `yaml:"license" json:"license"`
	Homepage    string `yaml:"homepage" json:"homepage"`
	// Screenshot 是相对主题目录的预览图路径（可选）。
	Screenshot string  `yaml:"screenshot" json:"screenshot"`
	Config     []Field `yaml:"config" json:"config"`
	// MinVersion 声明所需的 MarkForge 版本，便于未来做兼容性提示。
	MinVersion string `yaml:"minVersion" json:"minVersion"`

	Dir       string            `json:"dir"`
	fsys      fs.FS             `json:"-"`
	Layouts   map[string]string `json:"-"` // name -> 模板源码
	AssetHash map[string]string `json:"-"` // 相对路径 -> 短哈希
	AssetList []string          `json:"assetList"`
	Hash      string            `json:"hash"` // 主题整体指纹（用于增量构建失效）
	Builtin   bool              `json:"builtin"`
}

// LoadDir 从磁盘主题目录加载。
func LoadDir(dir string) (*Theme, error) {
	return load(os.DirFS(dir), ".", false, dir)
}

// LoadFrom 从任意文件系统加载主题（用于内嵌的默认主题）。
func LoadFrom(fsys fs.FS, builtin bool) (*Theme, error) {
	return load(fsys, ".", builtin, "")
}

func load(fsys fs.FS, root string, builtin bool, dir string) (*Theme, error) {
	t := &Theme{
		Layouts:   map[string]string{},
		AssetHash: map[string]string{},
		Dir:       dir,
		Builtin:   builtin,
		fsys:      fsys,
	}
	data, err := fs.ReadFile(fsys, path.Join(root, "theme.yaml"))
	if err != nil {
		return nil, fmt.Errorf("读取 theme.yaml 失败: %w", err)
	}
	if err := yaml.Unmarshal(data, t); err != nil {
		return nil, fmt.Errorf("解析 theme.yaml 失败: %w", err)
	}
	if t.Name == "" {
		t.Name = path.Base(dir)
	}
	if t.DisplayName == "" {
		t.DisplayName = t.Name
	}

	// 布局：layouts/**/*.html
	layoutsRoot := path.Join(root, "layouts")
	err = fs.WalkDir(fsys, layoutsRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".html") {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, layoutsRoot), "/")
		name := strings.TrimSuffix(rel, path.Ext(rel))
		t.Layouts[name] = string(b)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("读取 layouts 失败: %w", err)
	}
	if _, ok := t.Layouts["base"]; !ok {
		return nil, fmt.Errorf("主题 %s 缺少 layouts/base.html", t.Name)
	}
	if _, ok := t.Layouts["index"]; !ok {
		return nil, fmt.Errorf("主题 %s 缺少 layouts/index.html", t.Name)
	}

	// 静态资源
	assetsRoot := path.Join(root, "assets")
	_ = fs.WalkDir(fsys, assetsRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, assetsRoot), "/")
		if b, err := fs.ReadFile(fsys, p); err == nil {
			sum := sha256.Sum256(b)
			t.AssetHash[rel] = hex.EncodeToString(sum[:])[:8]
			t.AssetList = append(t.AssetList, rel)
		}
		return nil
	})
	sort.Strings(t.AssetList)

	t.Hash = t.fingerprint()
	return t, nil
}

func (t *Theme) fingerprint() string {
	h := sha256.New()
	keys := make([]string, 0, len(t.Layouts))
	for k := range t.Layouts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "%s\x00%s\x00", k, t.Layouts[k])
	}
	for _, k := range t.AssetList {
		fmt.Fprintf(h, "%s\x00%s\x00", k, t.AssetHash[k])
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// AssetURL 返回带指纹的静态资源地址。
func (t *Theme) AssetURL(rel string) string {
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	v := t.AssetHash[rel]
	if v == "" {
		return "/assets/" + rel
	}
	return "/assets/" + rel + "?v=" + v
}

// ReadAsset 读取主题静态资源（相对 assets/ 的路径）。
func (t *Theme) ReadAsset(rel string) ([]byte, error) {
	return fs.ReadFile(t.fsys, path.Join("assets", rel))
}

// ReadFile 读取主题目录内任意文件。
func (t *Theme) ReadFile(rel string) ([]byte, error) {
	return fs.ReadFile(t.fsys, rel)
}

// ManifestYAML 序列化主题元信息（写回用户项目时的 theme.yaml）。
func (t *Theme) ManifestYAML() ([]byte, error) {
	m := manifest{
		Name:        t.Name,
		DisplayName: t.DisplayName,
		Version:     t.Version,
		Author:      t.Author,
		Description: t.Description,
		License:     t.License,
		Homepage:    t.Homepage,
		Screenshot:  t.Screenshot,
		Config:      t.Config,
		MinVersion:  t.MinVersion,
	}
	return yaml.Marshal(m)
}

// manifest 是 theme.yaml 的写入模型（避免把运行时字段序列化进去）。
type manifest struct {
	Name        string  `yaml:"name"`
	DisplayName string  `yaml:"displayName"`
	Version     string  `yaml:"version"`
	Author      string  `yaml:"author"`
	Description string  `yaml:"description"`
	License     string  `yaml:"license"`
	Homepage    string  `yaml:"homepage"`
	Screenshot  string  `yaml:"screenshot"`
	Config      []Field `yaml:"config"`
	MinVersion  string  `yaml:"minVersion"`
}

// Defaults 返回主题参数的默认值（与用户配置合并时使用）。
func (t *Theme) Defaults() map[string]any {
	out := map[string]any{}
	for _, f := range t.Config {
		if f.Default != nil {
			out[f.Key] = f.Default
		}
	}
	return out
}

// ResolveLayout 依据页面类型选择布局文件，遵循与 Hugo 类似的回退顺序。
//
// 返回空字符串表示该主题没有可用布局：调用方必须报错，而不是继续渲染。
// 之前这里兜底返回 "index"，结果是缺 post.html 的主题会把文章页渲染成
// 一张分页列表——页面不 404、构建不报错，只是内容全错。
func (t *Theme) ResolveLayout(kind string, custom string) string {
	var candidates []string
	switch kind {
	case "home":
		candidates = []string{"index", "list"}
	case "post":
		if custom != "" {
			candidates = append(candidates, custom)
		}
		candidates = append(candidates, "post", "single")
	case "page":
		if custom != "" {
			candidates = append(candidates, custom)
		}
		candidates = append(candidates, "page", "single")
	case "archive":
		candidates = []string{"archive", "list"}
	case "taxonomy":
		candidates = []string{"taxonomy", "list"}
	case "404":
		candidates = []string{"404"}
	default:
		candidates = []string{"index"}
	}
	for _, c := range candidates {
		if _, ok := t.Layouts[c]; ok {
			return c
		}
	}
	return ""
}

// RequireLayouts 返回给定页面类型缺失的布局提示，供构建前统一报错。
func (t *Theme) RequireLayouts(kinds ...string) error {
	var missing []string
	for _, k := range kinds {
		if t.ResolveLayout(k, "") == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("主题 %q 缺少布局：%s（需要 layouts/<kind>.html）", t.Name, strings.Join(missing, "、"))
}
