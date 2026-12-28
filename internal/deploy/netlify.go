package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Netlify
// ---------------------------------------------------------------------------

type NetlifyDeployer struct{}

func (d *NetlifyDeployer) Name() string  { return "netlify" }
func (d *NetlifyDeployer) Label() string { return "Netlify" }
func (d *NetlifyDeployer) Description() string {
	return "通过 Netlify API 创建部署并上传文件，支持预览部署与自定义域名。"
}

func (d *NetlifyDeployer) RequiredFields() []Field {
	return []Field{
		{Key: "siteId", Label: "Site ID", Type: "text", Required: true, Help: "站点设置 → General → Site information"},
	}
}

const netlifyAPI = "https://api.netlify.com/api/v1"

type nlDeploy struct {
	ID       string   `json:"id"`
	State    string   `json:"state"`
	URL      string   `json:"url"`
	SSLURL   string   `json:"ssl_url"`
	AdminURL string   `json:"admin_url"`
	Required []string `json:"required"`
}

func (d *NetlifyDeployer) Deploy(ctx context.Context, req *Request) (*Result, error) {
	start := time.Now()
	log := &logger{fn: req.Log}
	res := &Result{}
	t := req.Cfg.Deploy.Netlify
	if t.SiteID == "" {
		return nil, fmt.Errorf("请先填写 Netlify Site ID")
	}
	if req.Token == "" {
		return nil, fmt.Errorf("缺少 Netlify Token（需要 sites:write）")
	}
	api := strings.TrimSuffix(t.APIBase, "/")
	if api == "" {
		api = netlifyAPI
	}
	client := httpClient(req)

	// do 每次调用都重建请求，因为重试需要可重放的 body。
	do := func(method, url string, body []byte, ct string) (*http.Response, []byte, error) {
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
			if ct == "" {
				ct = "application/json"
			}
			r.Header.Set("Content-Type", ct)
			return r, nil
		}, log)
	}

	files, total, err := CollectFiles(req.DistDir, HashFlags{SHA1: true})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("dist 目录为空，请先构建")
	}
	res.Files = len(files)
	res.Bytes = total
	log.infof("准备上传 %d 个文件（%.1f KB）", len(files), float64(total)/1024)

	// 1. 创建部署：文件清单 {path: sha1}
	// 同时建立按路径/按哈希的索引：原先服务端返回 required 后逐个线性查找，
	// 上千文件时是 O(n²)。
	manifest := make(map[string]string, len(files))
	bySHA := make(map[string]*File, len(files))
	for _, f := range files {
		manifest[f.Path] = f.SHA1
		if _, ok := bySHA[f.SHA1]; !ok {
			bySHA[f.SHA1] = f
		}
	}
	body, _ := json.Marshal(map[string]any{"files": manifest})
	resp, data, err := do("POST", api+"/sites/"+t.SiteID+"/deploys", body, "")
	if err != nil {
		if resp != nil && resp.StatusCode == 404 {
			return nil, fmt.Errorf("Site ID 不存在或 Token 无权访问")
		}
		return nil, err
	}
	var dep nlDeploy
	if err := json.Unmarshal(data, &dep); err != nil {
		return nil, fmt.Errorf("解析部署响应失败: %w", err)
	}
	res.DeploymentID = dep.ID
	log.infof("部署 %s 已创建，需要上传 %d 个文件", dep.ID, len(dep.Required))

	// 2. 并发上传缺失文件；同内容的多路径只需上传一次
	uniq := make([]*File, 0, len(dep.Required))
	seen := make(map[string]bool, len(dep.Required))
	for _, sha := range dep.Required {
		if seen[sha] {
			continue
		}
		seen[sha] = true
		f, ok := bySHA[sha]
		if !ok {
			log.warnf("服务端要求上传未知哈希 %s，已跳过", short(sha))
			continue
		}
		uniq = append(uniq, f)
	}
	pg := newProgress(len(uniq), log)
	if err := each(ctx, len(uniq), defaultUploadWorkers, func(ctx context.Context, i int) error {
		f := uniq[i]
		data, err := f.Load()
		if err != nil {
			return fmt.Errorf("读取 %s 失败: %w", f.Path, err)
		}
		if _, _, err := do("PUT", api+"/deploys/"+dep.ID+"/files"+f.Path, data, f.CT); err != nil {
			return fmt.Errorf("上传 %s 失败: %w", f.Path, err)
		}
		pg.add()
		return nil
	}); err != nil {
		return nil, err
	}
	log.infof("文件上传完成（共 %d 个）", len(uniq))

	// 3. 轮询状态。超时不视为失败：部署已在 Netlify 侧继续，用户稍后能看到结果。
	var lastState string
	err = poll(ctx, 2*time.Second, 120*time.Second, func() (bool, error) {
		_, data, err := do("GET", api+"/sites/"+t.SiteID+"/deploys/"+dep.ID, nil, "")
		if err != nil {
			log.warnf("查询部署状态失败: %v", err)
			return false, nil
		}
		var cur nlDeploy
		if json.Unmarshal(data, &cur) != nil {
			return false, nil
		}
		if cur.State != lastState {
			log.infof("状态: %s", cur.State)
			lastState = cur.State
		}
		switch cur.State {
		case "ready":
			res.URL = cur.SSLURL
			if res.URL == "" {
				res.URL = "https://" + cur.URL
			}
			return true, nil
		case "error":
			return false, fmt.Errorf("Netlify 部署失败，请到 %s 查看日志", cur.AdminURL)
		}
		return false, nil
	})
	switch {
	case errors.Is(err, errPollTimeout):
		log.warnf("部署仍在进行，可稍后在 Netlify 控制台查看结果")
	case err != nil:
		return nil, err
	}
	if res.URL == "" {
		res.URL = "https://" + dep.URL
	}
	res.Duration = time.Since(start)
	log.infof("部署完成：%s（耗时 %s）", res.URL, res.Duration.Round(time.Millisecond))
	res.Logs = log.logs
	return res, nil
}
