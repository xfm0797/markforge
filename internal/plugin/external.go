package plugin

import (
	"bufio"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/markforge/markforge/internal/content"
	"github.com/markforge/markforge/internal/markdown"
)

// Manifest 是进程外插件的清单文件（plugins/<name>/plugin.yaml）。
type Manifest struct {
	Name              string   `yaml:"name"`
	DisplayName       string   `yaml:"displayName"`
	Version           string   `yaml:"version"`
	Description       string   `yaml:"description"`
	Author            string   `yaml:"author"`
	Command           []string `yaml:"command"`
	Options           []Option `yaml:"options"`
	Shortcodes        []string `yaml:"shortcodes"`
	Priority          int      `yaml:"priority"`
	DisabledByDefault bool     `yaml:"disabledByDefault"`
}

// RPC 报文
type rpcRequest struct {
	ID      int    `json:"id"`
	Hook    string `json:"hook"`
	Payload any    `json:"payload"`
}

type rpcResponse struct {
	ID      int             `json:"id"`
	OK      bool            `json:"ok"`
	Payload json.RawMessage `json:"payload"`
	Error   string          `json:"error"`
}

// process 是一个插件子进程的 JSON-RPC 客户端（按行分隔的 JSON）。
type process struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
	mu    sync.Mutex
	seq   int
	dead  bool
}

func startProcess(dir string, command []string, root string) (*process, error) {
	if len(command) == 0 {
		return nil, fmt.Errorf("插件未配置 command")
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"MARKFORGE_PLUGIN_DIR="+dir,
		"MARKFORGE_PROJECT_ROOT="+root,
		"MARKFORGE_PLUGIN_PROTOCOL=1",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动插件进程失败: %w", err)
	}
	return &process{cmd: cmd, stdin: stdin, out: bufio.NewReaderSize(stdout, 1<<20)}, nil
}

// call 发送一次请求并等待响应（15 秒超时，超时即杀掉进程，避免卡死 UI）。
func (p *process) call(hook string, payload any) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dead {
		return nil, fmt.Errorf("插件进程已退出")
	}
	p.seq++
	data, err := json.Marshal(rpcRequest{ID: p.seq, Hook: hook, Payload: payload})
	if err != nil {
		return nil, err
	}
	if _, err := p.stdin.Write(append(data, '\n')); err != nil {
		p.dead = true
		return nil, fmt.Errorf("写入插件失败: %w", err)
	}

	type result struct {
		line []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := p.out.ReadBytes('\n')
		ch <- result{line: line, err: err}
	}()
	select {
	case <-time.After(15 * time.Second):
		p.kill()
		return nil, fmt.Errorf("插件响应超时（15s）")
	case r := <-ch:
		if r.err != nil {
			p.dead = true
			return nil, fmt.Errorf("读取插件输出失败: %w", r.err)
		}
		var resp rpcResponse
		if err := json.Unmarshal(r.line, &resp); err != nil {
			p.dead = true
			return nil, fmt.Errorf("插件返回非法 JSON: %w", err)
		}
		if !resp.OK {
			return nil, fmt.Errorf("%s", resp.Error)
		}
		return resp.Payload, nil
	}
}

func (p *process) kill() {
	p.dead = true
	_ = p.stdin.Close()
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_, _ = p.cmd.Process.Wait()
	}
}

// Close 优雅关闭插件进程。
func (p *process) Close() {
	p.mu.Lock()
	if p.dead {
		p.mu.Unlock()
		return
	}
	p.seq++
	data, _ := json.Marshal(rpcRequest{ID: p.seq, Hook: "shutdown"})
	_, _ = p.stdin.Write(append(data, '\n'))
	p.mu.Unlock()

	done := make(chan struct{})
	go func() {
		_ = p.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		p.kill()
	}
	_ = p.stdin.Close()
}

// LoadExternal 扫描 plugins 目录，注册进程外插件。
// 单个插件损坏不应影响整站构建，因此返回警告列表而非致命错误。
func (r *Registry) LoadExternal(pluginsDir, projectRoot string) []string {
	var warnings []string
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if name == "" || name[0] == '.' || name[0] == '_' {
			continue
		}
		dir := filepath.Join(pluginsDir, name)
		data, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
		if err != nil {
			continue // 普通目录，跳过
		}
		var m Manifest
		if err := yaml.Unmarshal(data, &m); err != nil {
			warnings = append(warnings, fmt.Sprintf("插件 %s 清单解析失败: %v", name, err))
			continue
		}
		if m.Name == "" {
			m.Name = name
		}
		if len(m.Command) == 0 {
			warnings = append(warnings, fmt.Sprintf("插件 %s 未配置 command", m.Name))
			continue
		}
		r.Register(r.externalDescriptor(m, dir, projectRoot))
	}
	return warnings
}

func (r *Registry) externalDescriptor(m Manifest, dir, root string) *Descriptor {
	desc := &Descriptor{
		Name:            m.Name,
		DisplayName:     m.DisplayName,
		Version:         m.Version,
		Description:     m.Description,
		Author:          m.Author,
		Options:         m.Options,
		Priority:        m.Priority,
		Command:         m.Command,
		Dir:             dir,
		DefaultDisabled: true,
	}
	if desc.DisplayName == "" {
		desc.DisplayName = m.Name
	}

	// 插件参数：默认值 + config.yaml 覆盖，随每次调用下发
	opts := func() map[string]any { return r.Options(m.Name) }

	ensure := func() (*process, error) {
		desc.procMu.Lock()
		defer desc.procMu.Unlock()
		if desc.proc != nil && !desc.proc.dead {
			return desc.proc, nil
		}
		p, err := startProcess(dir, m.Command, root)
		if err != nil {
			return nil, err
		}
		desc.proc = p
		return p, nil
	}

	desc.BeforeBuild = func(ctx *BuildContext) error {
		p, err := ensure()
		if err != nil {
			return err
		}
		_, err = p.call(HookBeforeBuild, map[string]any{
			"site": map[string]any{
				"title":   ctx.Config.Site.Title,
				"baseURL": ctx.Config.Site.BaseURL,
			},
			"count":   len(ctx.Posts),
			"options": opts(),
		})
		return err
	}

	desc.TransformHTML = func(ctx *PageContext) error {
		p, err := ensure()
		if err != nil {
			return err
		}
		raw, err := p.call(HookTransformHTML, map[string]any{
			"post": map[string]any{
				"title": ctx.Post.Title,
				"url":   ctx.Post.URL,
				"path":  ctx.Post.RelPath,
				"tags":  ctx.Post.Tags,
			},
			"html": ctx.HTML,
		})
		if err != nil {
			return err
		}
		var out struct {
			HTML string `json:"html"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return fmt.Errorf("transformHTML 返回格式错误: %w", err)
		}
		if out.HTML != "" {
			ctx.HTML = out.HTML
		}
		return nil
	}

	desc.AfterBuild = func(ctx *BuildContext) error {
		p, err := ensure()
		if err != nil {
			return err
		}
		raw, err := p.call(HookAfterBuild, map[string]any{
			"outputDir": ctx.OutputDir,
			"baseURL":   ctx.Config.Site.BaseURL,
			"posts":     postSummaries(ctx.Posts),
		})
		if err != nil {
			return err
		}
		var out struct {
			Files map[string]string `json:"files"`
		}
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &out); err != nil {
				return fmt.Errorf("afterBuild 返回格式错误: %w", err)
			}
		}
		for name, content := range out.Files {
			if err := ctx.WriteFile(name, []byte(content)); err != nil {
				return err
			}
		}
		return nil
	}

	// 短代码：每个名称注册一个转发器
	for _, scName := range m.Shortcodes {
		name := scName
		if desc.Shortcodes == nil {
			desc.Shortcodes = map[string]markdown.ShortcodeFunc{}
		}
		desc.Shortcodes[name] = func(sctx *markdown.ShortcodeContext) (template.HTML, error) {
			p, err := ensure()
			if err != nil {
				return "", err
			}
			raw, err := p.call("shortcode", map[string]any{
				"name":    name,
				"params":  sctx.Params,
				"inner":   sctx.Inner,
				"options": opts(),
			})
			if err != nil {
				return "", err
			}
			var out struct {
				HTML string `json:"html"`
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				return "", fmt.Errorf("短代码 %s 返回格式错误: %w", name, err)
			}
			return template.HTML(out.HTML), nil
		}
	}
	return desc
}

func postSummaries(posts []*content.Post) []map[string]any {
	out := make([]map[string]any, 0, len(posts))
	for _, p := range posts {
		out = append(out, map[string]any{
			"title": p.Title,
			"url":   p.URL,
			"date":  p.DateParsed.Format("2006-01-02"),
			"tags":  p.Tags,
		})
	}
	return out
}
