// Package rpc 把 App 的能力以 JSON-RPC 方式暴露给前端。
//
// 传输协议：POST /api/rpc，请求体 {"method":"posts.list","params":{...}}
// 响应体 {"ok":true,"data":...} 或 {"ok":false,"error":"..."}。
// 事件通过 /api/events WebSocket 推送（见 webui）。
package rpc

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/markforge/markforge/internal/app"
	"github.com/markforge/markforge/internal/config"
)

// Server 是 RPC 路由器。
type Server struct {
	app     *app.App
	methods map[string]func(json.RawMessage) (any, error)
}

// New 创建并注册全部方法。
func New(a *app.App) *Server {
	s := &Server{app: a, methods: map[string]func(json.RawMessage) (any, error){}}
	s.register()
	return s
}

func (s *Server) reg(name string, fn func(json.RawMessage) (any, error)) {
	s.methods[name] = fn
}

type envelope struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type response struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
	// Code 标记结构化错误类别（如 save-conflict），前端据此分支处理。
	Code string `json:"code,omitempty"`
}

// maxBodyBytes 限制单次 RPC 请求体大小。
// 上传图片走 dataURL（base64 后体积约为原图 1.33 倍），16MB 足够覆盖常见截图。
const maxBodyBytes = 16 << 20

// Handler 返回 HTTP 处理器。
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 兜底：任何方法里的 panic 都不应该让整个桌面应用退出。
		defer func() {
			if rec := recover(); rec != nil {
				writeJSON(w, response{OK: false, Error: fmt.Sprintf("内部错误: %v", rec)})
			}
		}()
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		var env envelope
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			writeJSON(w, response{OK: false, Error: "请求体不是合法 JSON: " + err.Error()})
			return
		}
		fn, ok := s.methods[env.Method]
		if !ok {
			writeJSON(w, response{OK: false, Error: "未知方法: " + env.Method})
			return
		}
		params := env.Params
		if params == nil {
			params = json.RawMessage("{}")
		}
		data, err := fn(params)
		if err != nil {
			resp := response{OK: false, Error: err.Error()}
			// 带结构化码的错误（乐观锁冲突等）附上 code 与上下文数据
			var coder interface{ Code() string }
			if errors.As(err, &coder) {
				resp.Code = coder.Code()
				var ce *app.ConflictError
				if errors.As(err, &ce) {
					resp.Data = ce
				}
			}
			writeJSON(w, resp)
			return
		}
		writeJSON(w, response{OK: true, Data: data})
	})
}

// Methods 返回已注册的方法名（供前端校验）。
func (s *Server) Methods() []string {
	out := make([]string, 0, len(s.methods))
	for k := range s.methods {
		out = append(out, k)
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

// decode 是严格的参数解析辅助。
func decode(params json.RawMessage, v any) error {
	if err := json.Unmarshal(params, v); err != nil {
		return fmt.Errorf("参数解析失败: %w", err)
	}
	return nil
}

func (s *Server) register() {
	a := s.app

	// ---- 应用 ----
	s.reg("app.info", func(_ json.RawMessage) (any, error) {
		return map[string]any{
			"root":    a.Root(),
			"stats":   a.Stats(),
			"version": app.Version,
			"logs":    a.Logs(),
		}, nil
	})
	s.reg("app.logs", func(_ json.RawMessage) (any, error) { return a.Logs(), nil })

	// ---- 配置 ----
	s.reg("config.get", func(_ json.RawMessage) (any, error) { return a.Config(), nil })
	s.reg("config.save", func(p json.RawMessage) (any, error) {
		var v struct {
			Config json.RawMessage `json:"config"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		// JSON 是 YAML 的子集，直接交给 config.Parse，保证与文件加载同一套校验
		newCfg, err := config.Parse(v.Config)
		if err != nil {
			return nil, err
		}
		return nil, a.SaveConfig(newCfg)
	})
	s.reg("config.raw.get", func(_ json.RawMessage) (any, error) {
		cfg := a.Config()
		data, err := cfg.Marshal()
		if err != nil {
			return nil, err
		}
		return map[string]string{"raw": string(data)}, nil
	})
	s.reg("config.raw.save", func(p json.RawMessage) (any, error) {
		var v struct {
			Raw string `json:"raw"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		cfg, err := parseConfig([]byte(v.Raw))
		if err != nil {
			return nil, err
		}
		return nil, a.SaveConfig(cfg)
	})

	// ---- 文章 ----
	s.reg("posts.list", func(p json.RawMessage) (any, error) {
		var v struct {
			Query  string `json:"query"`
			Drafts bool   `json:"drafts"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.Posts(v.Query, v.Drafts)
	})
	s.reg("posts.get", func(p json.RawMessage) (any, error) {
		var v struct {
			Path string `json:"path"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.GetPost(v.Path)
	})
	s.reg("posts.create", func(p json.RawMessage) (any, error) {
		var v struct {
			Title    string `json:"title"`
			Kind     string `json:"kind"`
			Draft    bool   `json:"draft"`
			Template string `json:"template"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.CreatePostWithTemplate(v.Title, v.Kind, v.Draft, v.Template)
	})
	s.reg("posts.save", func(p json.RawMessage) (any, error) {
		var v struct {
			Path    string `json:"path"`
			Raw     string `json:"raw"`
			Version string `json:"version"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.SavePost(v.Path, v.Raw, v.Version)
	})
	s.reg("posts.delete", func(p json.RawMessage) (any, error) {
		var v struct {
			Path string `json:"path"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.DeletePost(v.Path)
	})
	// ---- 文章模板 ----
	s.reg("posts.templates", func(_ json.RawMessage) (any, error) { return a.PostTemplates(), nil })
	s.reg("posts.template.get", func(p json.RawMessage) (any, error) {
		var v struct {
			Name string `json:"name"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.GetPostTemplate(v.Name)
	})
	s.reg("posts.template.save", func(p json.RawMessage) (any, error) {
		var v struct {
			Name    string `json:"name"`
			Content string `json:"content"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.SavePostTemplate(v.Name, v.Content)
	})
	s.reg("posts.template.delete", func(p json.RawMessage) (any, error) {
		var v struct {
			Name string `json:"name"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.DeletePostTemplate(v.Name)
	})

	// ---- 回收站 ----
	s.reg("posts.trash.list", func(_ json.RawMessage) (any, error) { return a.Trash(), nil })
	s.reg("posts.trash.restore", func(p json.RawMessage) (any, error) {
		var v struct {
			ID string `json:"id"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.RestoreTrash(v.ID)
	})
	s.reg("posts.trash.delete", func(p json.RawMessage) (any, error) {
		var v struct {
			ID string `json:"id"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.DeleteTrash(v.ID)
	})
	s.reg("posts.trash.empty", func(_ json.RawMessage) (any, error) { return a.EmptyTrash() })

	// ---- 历史版本 ----
	s.reg("posts.history.list", func(p json.RawMessage) (any, error) {
		var v struct {
			Path string `json:"path"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.PostHistory(v.Path)
	})
	s.reg("posts.history.get", func(p json.RawMessage) (any, error) {
		var v struct {
			Path string `json:"path"`
			ID   string `json:"id"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.ReadPostHistory(v.Path, v.ID)
	})
	s.reg("posts.history.restore", func(p json.RawMessage) (any, error) {
		var v struct {
			Path string `json:"path"`
			ID   string `json:"id"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.RestorePostHistory(v.Path, v.ID)
	})
	s.reg("media.upload", func(p json.RawMessage) (any, error) {
		var v struct {
			DataURL  string `json:"dataURL"`
			Filename string `json:"filename"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		url, err := a.UploadMedia(v.DataURL, v.Filename)
		if err != nil {
			return nil, err
		}
		return map[string]string{"url": url}, nil
	})

	s.reg("preview.render", func(p json.RawMessage) (any, error) {
		var v struct {
			Raw string `json:"raw"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		html, err := a.RenderPreview(v.Raw)
		if err != nil {
			return nil, err
		}
		cfg := a.Config()
		return map[string]any{
			"html":      html,
			"themeName": cfg.Theme.Name,
			"math":      cfg.Params["math"],
		}, nil
	})

	// ---- 构建 / 预览 ----
	s.reg("build.run", func(_ json.RawMessage) (any, error) { return a.Build() })
	s.reg("site.audit", func(_ json.RawMessage) (any, error) { return a.SiteAudit() })
	s.reg("server.start", func(p json.RawMessage) (any, error) {
		var v struct {
			Drafts bool `json:"drafts"`
		}
		_ = decode(p, &v)
		return a.StartPreview(v.Drafts)
	})
	s.reg("server.stop", func(_ json.RawMessage) (any, error) {
		a.StopPreview()
		return nil, nil
	})
	s.reg("server.status", func(_ json.RawMessage) (any, error) { return a.PreviewStatus(), nil })

	// ---- 主题 ----
	s.reg("themes.list", func(_ json.RawMessage) (any, error) { return a.Themes(), nil })
	s.reg("themes.apply", func(p json.RawMessage) (any, error) {
		var v struct {
			Name string `json:"name"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.ApplyTheme(v.Name)
	})
	s.reg("themes.params.get", func(_ json.RawMessage) (any, error) { return a.ThemeParams(), nil })
	// 复制主题为项目内的可编辑副本
	s.reg("themes.install", func(p json.RawMessage) (any, error) {
		var v struct {
			Source string `json:"source"`
			Name   string `json:"name"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.InstallTheme(v.Source, v.Name)
	})
	s.reg("themes.params.save", func(p json.RawMessage) (any, error) {
		var v struct {
			Params map[string]any `json:"params"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.SaveThemeParams(v.Params)
	})
	// ---- 主题文件（布局编辑） ----
	s.reg("themes.files", func(p json.RawMessage) (any, error) {
		var v struct {
			Name string `json:"name"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.ThemeFiles(v.Name)
	})
	s.reg("themes.file.get", func(p json.RawMessage) (any, error) {
		var v struct {
			Name string `json:"name"`
			Path string `json:"path"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return a.ReadThemeFile(v.Name, v.Path)
	})
	s.reg("themes.file.save", func(p json.RawMessage) (any, error) {
		var v struct {
			Name    string `json:"name"`
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.SaveThemeFile(v.Name, v.Path, v.Content)
	})

	// ---- 插件 ----
	s.reg("plugins.list", func(_ json.RawMessage) (any, error) { return a.Plugins(), nil })
	s.reg("plugins.toggle", func(p json.RawMessage) (any, error) {
		var v struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.SetPluginEnabled(v.Name, v.Enabled)
	})
	s.reg("plugins.options.save", func(p json.RawMessage) (any, error) {
		var v struct {
			Name    string         `json:"name"`
			Options map[string]any `json:"options"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.SavePluginOptions(v.Name, v.Options)
	})

	// ---- 部署 ----
	s.reg("deploy.targets", func(_ json.RawMessage) (any, error) { return a.DeployTargets(), nil })
	s.reg("deploy.config.save", func(p json.RawMessage) (any, error) {
		var v struct {
			Target string         `json:"target"`
			Values map[string]any `json:"values"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.SaveDeployConfig(v.Target, v.Values)
	})
	s.reg("deploy.auth.set", func(p json.RawMessage) (any, error) {
		var v struct {
			Target string `json:"target"`
			Token  string `json:"token"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.SetDeployToken(v.Target, v.Token)
	})
	s.reg("deploy.auth.remove", func(p json.RawMessage) (any, error) {
		var v struct {
			Target string `json:"target"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		return nil, a.RemoveDeployToken(v.Target)
	})
	s.reg("deploy.history", func(_ json.RawMessage) (any, error) { return a.DeployHistory(), nil })
	s.reg("deploy.run", func(p json.RawMessage) (any, error) {
		var v struct {
			Target string `json:"target"`
		}
		if err := decode(p, &v); err != nil {
			return nil, err
		}
		if strings.TrimSpace(v.Target) == "" {
			return nil, fmt.Errorf("缺少部署平台")
		}
		return a.RunDeploy(v.Target)
	})
}

// parseConfig 解析用户手工编辑的配置文本。
func parseConfig(data []byte) (*config.Config, error) { return config.Parse(data) }
