package deploy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Cloudflare Pages（Direct Upload，5 步协议，与 wrangler 一致）
//
//  1. GET  /accounts/{id}/pages/projects/{p}/upload-token   → 短期上传 JWT
//  2. POST /pages/assets/check-missing                      → 已存在哈希列表
//  3. POST /pages/assets/upload                             → 分批上传缺失文件
//  4. POST /pages/assets/upsert-hashes                      → 声明本次资产集合
//  5. POST /accounts/{id}/pages/projects/{p}/deployments    → manifest 创建部署
// ---------------------------------------------------------------------------

type CloudflareDeployer struct{}

func (d *CloudflareDeployer) Name() string  { return "cloudflare" }
func (d *CloudflareDeployer) Label() string { return "Cloudflare Pages" }
func (d *CloudflareDeployer) Description() string {
	return "Direct Upload 协议上传构建产物，全球 CDN 边缘网络分发。"
}

func (d *CloudflareDeployer) RequiredFields() []Field {
	return []Field{
		{Key: "accountId", Label: "Account ID", Type: "text", Required: true},
		{Key: "projectName", Label: "Pages 项目名", Type: "text", Required: true},
		{Key: "branch", Label: "分支", Type: "text", Help: "默认 main，非生产分支为预览部署"},
	}
}

const cfAPI = "https://api.cloudflare.com/client/v4"

type cfResponse struct {
	Success bool            `json:"success"`
	Result  json.RawMessage `json:"result"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
}

func (r *cfResponse) errString() string {
	if len(r.Errors) > 0 {
		return r.Errors[0].Message
	}
	return "未知错误"
}

// cfUploadBatch 限制单次上传请求的规模。
// 接口按 base64 传内容（体积 ×4/3），只按个数切批会让"50 个 5MB 图片"
// 拼出 330MB 的请求体，直接被网关拒绝。
const (
	cfMaxBatchFiles = 50
	cfMaxBatchBytes = 8 << 20
)

func (d *CloudflareDeployer) Deploy(ctx context.Context, req *Request) (*Result, error) {
	start := time.Now()
	log := &logger{fn: req.Log}
	res := &Result{}
	t := req.Cfg.Deploy.Cloudflare
	if t.AccountID == "" || t.ProjectName == "" {
		return nil, fmt.Errorf("请先填写 Cloudflare Account ID 与项目名")
	}
	if req.Token == "" {
		return nil, fmt.Errorf("缺少 Cloudflare API Token（需要 Cloudflare Pages: Edit 权限）")
	}
	client := httpClient(req)

	call := func(method, url string, body []byte, ct string, auth string) (*cfResponse, []byte, error) {
		_, data, err := doRequest(ctx, client, url, func() (*http.Request, error) {
			var rd io.Reader
			if len(body) > 0 {
				rd = bytes.NewReader(body)
			}
			r, err := http.NewRequestWithContext(ctx, method, url, rd)
			if err != nil {
				return nil, err
			}
			if auth != "" {
				r.Header.Set("Authorization", "Bearer "+auth)
			}
			if ct == "" {
				ct = "application/json"
			}
			r.Header.Set("Content-Type", ct)
			return r, nil
		}, log)
		if err != nil {
			return nil, data, err
		}
		var cr cfResponse
		if err := json.Unmarshal(data, &cr); err != nil {
			return nil, data, fmt.Errorf("响应解析失败（HTTP 200 但非 JSON）: %s", truncateStr(string(data), 200))
		}
		if !cr.Success {
			return &cr, data, fmt.Errorf("%s", cr.errString())
		}
		return &cr, data, nil
	}

	api := strings.TrimSuffix(t.APIBase, "/")
	if api == "" {
		api = cfAPI
	}
	files, total, err := CollectFiles(req.DistDir, HashFlags{Blake3: true})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("dist 目录为空，请先构建")
	}
	res.Files = len(files)
	res.Bytes = total
	log.infof("准备上传 %d 个文件（%.1f KB）", len(files), float64(total)/1024)

	// 1. upload-token：一次请求拿 JWT。
	// 原实现先调一次丢掉响应、再调一次解析，白白多一次往返。
	cr, _, err := call("GET", api+"/accounts/"+t.AccountID+"/pages/projects/"+t.ProjectName+"/upload-token", nil, "", req.Token)
	if err != nil {
		return nil, fmt.Errorf("获取上传凭据失败: %w", err)
	}
	jwt, err := cfJWT(cr.Result)
	if err != nil {
		return nil, err
	}

	// 2. check-missing（哈希去重，减少请求体）
	hashes := make([]string, 0, len(files))
	seenHash := make(map[string]bool, len(files))
	for _, f := range files {
		if seenHash[f.Blake3] {
			continue
		}
		seenHash[f.Blake3] = true
		hashes = append(hashes, f.Blake3)
	}
	missing := map[string]bool{}
	{
		body, _ := json.Marshal(map[string]any{"hashes": hashes})
		cr, _, err := call("POST", api+"/pages/assets/check-missing", body, "", jwt)
		if err != nil {
			log.warnf("check-missing 失败，将上传全部文件: %v", err)
			for _, h := range hashes {
				missing[h] = true
			}
		} else {
			var list []string
			if json.Unmarshal(cr.Result, &list) == nil {
				for _, h := range list {
					missing[h] = true
				}
			}
		}
	}
	uploadCount := 0
	for _, f := range files {
		if missing[f.Blake3] {
			uploadCount++
		}
	}
	log.infof("其中 %d 个文件需要上传", uploadCount)

	// 3. 分批上传（数量与体积双阈值）
	if uploadCount > 0 {
		var batch []*File
		var batchBytes int64
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			payload := make([]map[string]any, 0, len(batch))
			for _, f := range batch {
				// 按批读取：整站内容常驻内存会让大站点的峰值内存翻几倍。
				data, err := f.Load()
				if err != nil {
					return fmt.Errorf("读取 %s 失败: %w", f.Path, err)
				}
				payload = append(payload, map[string]any{
					"key":      f.Blake3,
					"value":    base64.StdEncoding.EncodeToString(data),
					"metadata": map[string]string{"contentType": f.CT},
					"base64":   true,
				})
			}
			body, _ := json.Marshal(payload)
			if _, _, err := call("POST", api+"/pages/assets/upload", body, "", jwt); err != nil {
				return fmt.Errorf("上传资产失败（本批 %d 个）: %w", len(batch), err)
			}
			log.infof("已上传 %d 个文件（本批 %.1f MB）", len(batch), float64(batchBytes)/(1<<20))
			batch = batch[:0]
			batchBytes = 0
			return nil
		}
		for _, f := range files {
			if !missing[f.Blake3] {
				continue
			}
			encoded := f.Size * 4 / 3
			if len(batch) > 0 && (len(batch) >= cfMaxBatchFiles || batchBytes+encoded > cfMaxBatchBytes) {
				if err := flush(); err != nil {
					return nil, err
				}
			}
			batch = append(batch, f)
			batchBytes += encoded
		}
		if err := flush(); err != nil {
			return nil, err
		}

		// 4. upsert-hashes
		body, _ := json.Marshal(map[string]any{"hashes": hashes})
		if _, _, err := call("POST", api+"/pages/assets/upsert-hashes", body, "", jwt); err != nil {
			return nil, fmt.Errorf("登记资产哈希失败: %w", err)
		}
	}

	// 5. 创建部署（multipart manifest）
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	manifest := map[string]string{}
	for _, f := range files {
		manifest[f.Path] = f.Blake3
	}
	mb, _ := json.Marshal(manifest)
	_ = mw.WriteField("manifest", string(mb))
	if t.Branch != "" {
		_ = mw.WriteField("branch", t.Branch)
	}
	_ = mw.WriteField("commit_message", "MarkForge deploy "+time.Now().Format("2006-01-02 15:04"))
	_ = mw.Close()

	deployURL := api + "/accounts/" + t.AccountID + "/pages/projects/" + t.ProjectName + "/deployments"
	_, data, err := doRequest(ctx, client, "创建部署", func() (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, "POST", deployURL, bytes.NewReader(form.Bytes()))
		if err != nil {
			return nil, err
		}
		r.Header.Set("Authorization", "Bearer "+req.Token)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		return r, nil
	}, log)
	if err != nil {
		return nil, err
	}
	var depCr cfResponse
	if err := json.Unmarshal(data, &depCr); err != nil {
		return nil, err
	}
	if !depCr.Success {
		return nil, fmt.Errorf("创建部署失败: %s", depCr.errString())
	}
	var dep struct {
		ID      string   `json:"id"`
		URL     string   `json:"url"`
		Aliases []string `json:"aliases"`
	}
	_ = json.Unmarshal(depCr.Result, &dep)
	res.DeploymentID = dep.ID
	switch {
	case dep.URL != "":
		res.URL = "https://" + dep.URL
	case len(dep.Aliases) > 0:
		res.URL = "https://" + dep.Aliases[0]
	default:
		res.URL = fmt.Sprintf("https://%s.pages.dev", t.ProjectName)
	}
	res.Duration = time.Since(start)
	log.infof("部署完成：%s（耗时 %s）", res.URL, res.Duration.Round(time.Millisecond))
	res.Logs = log.logs
	return res, nil
}

// cfJWT 从 upload-token 响应里取出 JWT：result 可能是裸字符串，也可能是 {jwt}。
func cfJWT(raw json.RawMessage) (string, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return s, nil
	}
	var obj struct {
		JWT string `json:"jwt"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.JWT != "" {
		return obj.JWT, nil
	}
	return "", fmt.Errorf("upload-token 响应格式无法识别")
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
