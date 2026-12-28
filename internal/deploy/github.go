package deploy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/config"
)

// ---------------------------------------------------------------------------
// GitHub Pages
// ---------------------------------------------------------------------------

// GitHubDeployer 通过 Git Data API 把 dist 提交到指定分支并确保 Pages 已启用。
// 选择 REST 而不是调用本地 git：无需用户安装/配置 git，凭据也不会落盘到仓库配置。
type GitHubDeployer struct{}

func (d *GitHubDeployer) Name() string  { return "github" }
func (d *GitHubDeployer) Label() string { return "GitHub Pages" }
func (d *GitHubDeployer) Description() string {
	return "提交构建产物到仓库分支并启用 Pages，适合个人与项目主页。"
}

func (d *GitHubDeployer) RequiredFields() []Field {
	return []Field{
		{Key: "owner", Label: "仓库所有者", Type: "text", Required: true},
		{Key: "repo", Label: "仓库名", Type: "text", Required: true},
		{Key: "branch", Label: "分支", Type: "text", Required: true, Help: "默认 gh-pages"},
		{Key: "domain", Label: "自定义域名", Type: "text", Help: "可选，写入 CNAME"},
	}
}

type ghRef struct {
	Ref    string `json:"ref"`
	Object struct {
		SHA string `json:"sha"`
	} `json:"object"`
}

type ghBlob struct {
	SHA string `json:"sha"`
}

type ghTreeItem struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha,omitempty"`
}

type ghTree struct {
	SHA string `json:"sha"`
}

type ghCommit struct {
	SHA string `json:"sha"`
}

func (d *GitHubDeployer) Deploy(ctx context.Context, req *Request) (*Result, error) {
	start := time.Now()
	log := &logger{fn: req.Log}
	res := &Result{}
	t := req.Cfg.Deploy.GitHub
	if t.Owner == "" || t.Repo == "" {
		return nil, fmt.Errorf("请先填写 GitHub 仓库所有者与名称")
	}
	if req.Token == "" {
		return nil, fmt.Errorf("缺少 GitHub Token（需要 repo 权限）")
	}
	branch := t.Branch
	if branch == "" {
		branch = "gh-pages"
	}
	api := strings.TrimSuffix(t.APIBase, "/")
	if api == "" {
		api = "https://api.github.com"
	}
	base := api + "/repos/" + t.Owner + "/" + t.Repo

	client := httpClient(req)
	h := func(method, url string, body []byte, ct string) (*http.Response, []byte, error) {
		return doRequest(ctx, client, url, func() (*http.Request, error) {
			var rd io.Reader
			if len(body) > 0 {
				rd = bytes.NewReader(body)
			}
			r, err := http.NewRequestWithContext(ctx, method, url, rd)
			if err != nil {
				return nil, err
			}
			r.Header.Set("Authorization", "Bearer "+req.Token)
			r.Header.Set("Accept", "application/vnd.github+json")
			if ct == "" {
				ct = "application/json"
			}
			r.Header.Set("Content-Type", ct)
			r.Header.Set("User-Agent", "MarkForge")
			return r, nil
		}, log)
	}

	// GitHub 的 blob 接口不需要客户端哈希，跳过 SHA1/BLAKE3 计算。
	files, total, err := CollectFiles(req.DistDir, HashFlags{})
	if err != nil {
		return nil, fmt.Errorf("收集 dist 失败: %w", err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("dist 目录为空，请先构建")
	}
	// 自定义域名写入 CNAME
	if t.Domain != "" {
		cname := []byte(t.Domain + "\n")
		files = append(files, &File{Path: "/CNAME", Size: int64(len(cname)), CT: "text/plain", content: cname})
	}
	res.Files = len(files)
	res.Bytes = total
	log.infof("准备上传 %d 个文件（%.1f KB）", len(files), float64(total)/1024)

	// 1. 已有分支 → 作为父提交（实现增量：跳过已有 blob 的重复上传可做优化，这里保证正确性优先）
	var parent string
	if code, data, err := h("GET", base+"/git/ref/heads/"+branch, nil, ""); err == nil {
		var ref ghRef
		if json.Unmarshal(data, &ref) == nil && ref.Object.SHA != "" {
			parent = ref.Object.SHA
			log.infof("分支 %s 已存在，基提交 %s", branch, short(parent))
		}
		_ = code
	} else if code != nil && (code.StatusCode == 404 || code.StatusCode == 409) {
		log.infof("分支 %s 不存在，将创建新分支", branch)
	}

	// 2. 并发创建 blobs（8 路）
	//
	// 每个文件一次请求，串行会让 500 个文件的站点等上几分钟；
	// 这里用 each 统一处理"任一个失败就整体取消"，避免传完 499 个才发现第 3 个失败。
	treeItems := make([]ghTreeItem, len(files))
	pg := newProgress(len(files), log)
	if err := each(ctx, len(files), 8, func(ctx context.Context, i int) error {
		f := files[i]
		content, err := f.Load()
		if err != nil {
			return fmt.Errorf("读取 %s: %w", f.Path, err)
		}
		payload := map[string]string{"content": base64.StdEncoding.EncodeToString(content), "encoding": "base64"}
		body, _ := json.Marshal(payload)
		_, data, err := h("POST", base+"/git/blobs", body, "")
		if err != nil {
			return fmt.Errorf("上传 %s: %w", f.Path, err)
		}
		var b ghBlob
		if err := json.Unmarshal(data, &b); err != nil || b.SHA == "" {
			return fmt.Errorf("解析 %s 的 blob 响应失败: %w", f.Path, err)
		}
		treeItems[i] = ghTreeItem{Path: strings.TrimPrefix(f.Path, "/"), Mode: "100644", Type: "blob", SHA: b.SHA}
		pg.add()
		return nil
	}); err != nil {
		return nil, err
	}

	// 3. 创建 tree
	{
		payload := map[string]any{"tree": treeItems}
		if parent != "" {
			payload["base_tree"] = nil
		}
		body, _ := json.Marshal(payload)
		_, data, err := h("POST", base+"/git/trees", body, "")
		if err != nil {
			return nil, fmt.Errorf("创建目录树失败: %w", err)
		}
		var tree ghTree
		if err := json.Unmarshal(data, &tree); err != nil || tree.SHA == "" {
			return nil, fmt.Errorf("解析 tree 响应失败")
		}
		// 4. commit
		msg := strings.ReplaceAll(t.CommitMessage, "{date}", time.Now().Format("2006-01-02 15:04"))
		cm := map[string]any{"message": msg, "tree": tree.SHA}
		if parent != "" {
			cm["parents"] = []string{parent}
		}
		body2, _ := json.Marshal(cm)
		_, data2, err := h("POST", base+"/git/commits", body2, "")
		if err != nil {
			return nil, fmt.Errorf("创建提交失败: %w", err)
		}
		var c ghCommit
		if err := json.Unmarshal(data2, &c); err != nil || c.SHA == "" {
			return nil, fmt.Errorf("解析 commit 响应失败")
		}
		// 5. 更新/创建引用
		if parent != "" {
			body3, _ := json.Marshal(map[string]any{"sha": c.SHA, "force": true})
			if _, _, err := h("PATCH", base+"/git/refs/heads/"+branch, body3, ""); err != nil {
				return nil, fmt.Errorf("更新分支失败: %w", err)
			}
		} else {
			body3, _ := json.Marshal(map[string]string{"ref": "refs/heads/" + branch, "sha": c.SHA})
			if _, _, err := h("POST", base+"/git/refs", body3, ""); err != nil {
				return nil, fmt.Errorf("创建分支失败: %w", err)
			}
		}
		log.infof("已提交 %s 到 %s", short(c.SHA), branch)
	}

	// 6. 确保 Pages 启用（已启用时 GitHub 返回 409，忽略）
	{
		body, _ := json.Marshal(map[string]any{
			"source": map[string]string{"branch": branch, "path": "/"},
		})
		resp, data, err := h("POST", base+"/pages", body, "")
		if err != nil {
			if resp == nil || (resp.StatusCode != 409 && resp.StatusCode != 422) {
				log.warnf("启用 Pages 失败（可能已在设置中配置过）: %v", err)
			}
		}
		_ = data
	}

	res.URL = fmt.Sprintf("https://%s.github.io/%s/", t.Owner, t.Repo)
	if t.Domain != "" {
		res.URL = "https://" + strings.TrimSuffix(t.Domain, "/")
	}
	res.DeploymentID = branch
	res.Duration = time.Since(start)
	log.infof("部署完成：%s（耗时 %s）", res.URL, res.Duration.Round(time.Millisecond))
	res.Logs = log.logs
	return res, nil
}

func short(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// EnsureGitHubPagesConfig 供设置页调用：校验 Token 对仓库的访问权限。
func EnsureGitHubPagesConfig(ctx context.Context, req *Request) error {
	t := req.Cfg.Deploy.GitHub
	if t.Owner == "" || t.Repo == "" {
		return fmt.Errorf("请先填写仓库信息")
	}
	api := strings.TrimSuffix(t.APIBase, "/")
	if api == "" {
		api = "https://api.github.com"
	}
	r, _ := http.NewRequestWithContext(ctx, "GET", api+"/repos/"+t.Owner+"/"+t.Repo, nil)
	r.Header.Set("Authorization", "Bearer "+req.Token)
	r.Header.Set("Accept", "application/vnd.github+json")
	resp, err := httpClient(req).Do(r)
	if err != nil {
		return err
	}
	data, _ := readBody(resp)
	if resp.StatusCode == 404 {
		return fmt.Errorf("仓库不存在或 Token 无权访问")
	}
	if resp.StatusCode >= 300 {
		return apiErr(resp, data, "校验仓库")
	}
	return nil
}

var _ = config.DeployConfig{}
