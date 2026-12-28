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
// Vercel
// ---------------------------------------------------------------------------

type VercelDeployer struct{}

func (d *VercelDeployer) Name() string  { return "vercel" }
func (d *VercelDeployer) Label() string { return "Vercel" }
func (d *VercelDeployer) Description() string {
	return "创建 Vercel 部署并上传缺失文件，返回生产/预览地址。"
}

func (d *VercelDeployer) RequiredFields() []Field {
	return []Field{
		{Key: "project", Label: "项目名", Type: "text", Required: true},
		{Key: "teamId", Label: "Team ID", Type: "text", Help: "个人账户可留空"},
	}
}

const vercelAPI = "https://api.vercel.com"

type vcDeployment struct {
	ID         string   `json:"id"`
	URL        string   `json:"url"`
	ReadyState string   `json:"readyState"`
	Missing    []string `json:"missing"`
}

func (d *VercelDeployer) Deploy(ctx context.Context, req *Request) (*Result, error) {
	start := time.Now()
	log := &logger{fn: req.Log}
	res := &Result{}
	t := req.Cfg.Deploy.Vercel
	if t.Project == "" {
		return nil, fmt.Errorf("请先填写 Vercel 项目名")
	}
	if req.Token == "" {
		return nil, fmt.Errorf("缺少 Vercel Token")
	}
	api := strings.TrimSuffix(t.APIBase, "/")
	if api == "" {
		api = vercelAPI
	}
	client := httpClient(req)
	team := ""
	if t.TeamID != "" {
		team = "?teamId=" + t.TeamID
	}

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

	// 1. 创建部署
	type vcFile struct {
		File string `json:"file"`
		SHA  string `json:"sha"`
		Size int64  `json:"size"`
	}
	vfiles := make([]vcFile, 0, len(files))
	bySHA := make(map[string]*File, len(files))
	for _, f := range files {
		vfiles = append(vfiles, vcFile{File: strings.TrimPrefix(f.Path, "/"), SHA: f.SHA1, Size: f.Size})
		if _, ok := bySHA[f.SHA1]; !ok {
			bySHA[f.SHA1] = f
		}
	}
	body, _ := json.Marshal(map[string]any{
		"name":            t.Project,
		"files":           vfiles,
		"target":          "production",
		"projectSettings": map[string]any{"framework": nil},
	})
	resp, data, err := do("POST", api+"/v13/deployments"+team, body, "")
	if err != nil {
		if resp != nil && resp.StatusCode == 404 {
			return nil, fmt.Errorf("项目不存在：将在 Vercel 控制台创建项目 %s 后重试", t.Project)
		}
		return nil, err
	}
	var dep vcDeployment
	if err := json.Unmarshal(data, &dep); err != nil {
		return nil, fmt.Errorf("解析部署响应失败: %w", err)
	}
	res.DeploymentID = dep.ID
	log.infof("部署 %s 已创建（状态 %s）", dep.ID, dep.ReadyState)

	// 2. 并发上传缺失文件
	toUpload := dep.Missing
	if len(toUpload) == 0 && dep.ReadyState != "READY" && dep.ReadyState != "ERROR" {
		// 某些 API 版本不返回 missing，兜底全量上传（重复上传服务端会去重）
		for _, f := range files {
			toUpload = append(toUpload, f.SHA1)
		}
	}
	uniq := make([]*File, 0, len(toUpload))
	seen := make(map[string]bool, len(toUpload))
	for _, sha := range toUpload {
		if seen[sha] {
			continue
		}
		seen[sha] = true
		if f, ok := bySHA[sha]; ok {
			uniq = append(uniq, f)
		}
	}
	pg := newProgress(len(uniq), log)
	if err := each(ctx, len(uniq), defaultUploadWorkers, func(ctx context.Context, i int) error {
		f := uniq[i]
		data, err := f.Load()
		if err != nil {
			return fmt.Errorf("读取 %s 失败: %w", f.Path, err)
		}
		_, _, err = doRequest(ctx, client, "上传 "+f.Path, func() (*http.Request, error) {
			r, err := http.NewRequestWithContext(ctx, "POST", api+"/v2/files"+team, bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			r.Header.Set("Authorization", "Bearer "+req.Token)
			r.Header.Set("x-vercel-digest", f.SHA1)
			r.Header.Set("Content-Type", f.CT)
			r.ContentLength = f.Size
			return r, nil
		}, log)
		if err != nil {
			return fmt.Errorf("上传 %s 失败: %w", f.Path, err)
		}
		pg.add()
		return nil
	}); err != nil {
		return nil, err
	}
	if len(uniq) > 0 {
		log.infof("已上传 %d 个缺失文件", len(uniq))
	}

	// 3. 轮询直到 READY
	var lastState string
	err = poll(ctx, 2*time.Second, 180*time.Second, func() (bool, error) {
		_, data, err := do("GET", api+"/v13/deployments/"+dep.ID+team, nil, "")
		if err != nil {
			log.warnf("查询部署状态失败: %v", err)
			return false, nil
		}
		var cur vcDeployment
		if json.Unmarshal(data, &cur) != nil {
			return false, nil
		}
		if cur.ReadyState != lastState {
			log.infof("状态: %s", cur.ReadyState)
			lastState = cur.ReadyState
		}
		dep.ReadyState = cur.ReadyState
		if cur.URL != "" {
			dep.URL = cur.URL
		}
		switch cur.ReadyState {
		case "READY":
			return true, nil
		case "ERROR", "CANCELED":
			return false, fmt.Errorf("Vercel 部署状态 %s，请到控制台查看日志", cur.ReadyState)
		}
		return false, nil
	})
	switch {
	case errors.Is(err, errPollTimeout):
		log.warnf("部署仍在进行，稍后可在 Vercel 控制台查看")
	case err != nil:
		return nil, err
	}
	res.URL = "https://" + dep.URL
	res.Duration = time.Since(start)
	log.infof("部署完成：%s（耗时 %s）", res.URL, res.Duration.Round(time.Millisecond))
	res.Logs = log.logs
	return res, nil
}
