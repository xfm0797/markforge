package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/markforge/markforge/internal/config"
)

func fakeDist(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func baseCfg() *config.Config {
	cfg := config.Default()
	cfg.Site.BaseURL = "https://example.com"
	return cfg
}

func TestGitHubDeploy(t *testing.T) {
	dist := fakeDist(t)
	// GitHub 的 blob 上传是并发的，断言变量必须加锁保护（否则 -race 报错）。
	var (
		mu            sync.Mutex
		commitCreated bool
		refUpdated    bool
		pagesEnabled  bool
		blobCount     int
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/git/ref/heads/gh-pages"):
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"message":"no ref"}`))
		case r.URL.Path == "/repos/a/b/git/blobs":
			mu.Lock()
			blobCount++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"sha":"blob-sha-x"}`))
		case r.URL.Path == "/repos/a/b/git/trees":
			var body struct {
				Tree []map[string]any `json:"tree"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			hasCNAME := false
			for _, it := range body.Tree {
				if it["path"] == "CNAME" {
					hasCNAME = true
				}
			}
			if !hasCNAME {
				t.Error("tree 缺少 CNAME 文件")
			}
			_, _ = w.Write([]byte(`{"sha":"tree-sha"}`))
		case r.URL.Path == "/repos/a/b/git/commits":
			var body struct {
				Message string   `json:"message"`
				Parents []string `json:"parents"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.Parents) != 0 {
				t.Errorf("新分支不应有父提交")
			}
			mu.Lock()
			commitCreated = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"sha":"commit-sha"}`))
		case r.URL.Path == "/repos/a/b/git/refs":
			mu.Lock()
			refUpdated = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ref":"refs/heads/gh-pages"}`))
		case r.URL.Path == "/repos/a/b/pages":
			mu.Lock()
			pagesEnabled = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("未预期的请求: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer ts.Close()

	cfg := baseCfg()
	cfg.Deploy.Target = "github"
	cfg.Deploy.GitHub = config.GitHubTarget{Owner: "a", Repo: "b", Branch: "gh-pages", Domain: "blog.example.com", APIBase: ts.URL}
	req := &Request{DistDir: dist, Cfg: cfg, Token: "tok", Log: func(level, msg string) {}}

	res, err := (&GitHubDeployer{}).Deploy(context.Background(), req)
	if err != nil {
		t.Fatalf("部署失败: %v", err)
	}
	mu.Lock()
	gotCommit, gotRef, gotPages, gotBlobs := commitCreated, refUpdated, pagesEnabled, blobCount
	mu.Unlock()
	if !gotCommit || !gotRef || !gotPages {
		t.Errorf("commit=%v ref=%v pages=%v", gotCommit, gotRef, gotPages)
	}
	if gotBlobs != 3 {
		t.Errorf("blob 数量应为 3，实际 %d", gotBlobs)
	}
	if res.URL != "https://blog.example.com" {
		t.Errorf("URL 错误: %s", res.URL)
	}
}

func TestGitHubDeployExistingBranch(t *testing.T) {
	dist := fakeDist(t)
	var (
		mu         sync.Mutex
		parentSeen bool
		refUpdated bool
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/a/b/git/ref/heads/gh-pages":
			_, _ = w.Write([]byte(`{"object":{"sha":"parent-sha"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/a/b/git/blobs":
			_, _ = w.Write([]byte(`{"sha":"blob-sha"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/a/b/git/trees":
			_, _ = w.Write([]byte(`{"sha":"tree-sha"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/a/b/git/commits":
			var body struct {
				Parents []string `json:"parents"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			parentSeen = len(body.Parents) == 1 && body.Parents[0] == "parent-sha"
			mu.Unlock()
			_, _ = w.Write([]byte(`{"sha":"commit-sha"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/a/b/git/refs/heads/gh-pages":
			var body struct {
				SHA   string `json:"sha"`
				Force bool   `json:"force"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			refUpdated = body.SHA == "commit-sha" && body.Force
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/a/b/pages":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"already enabled"}`))
		default:
			t.Errorf("未预期的请求: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	cfg := baseCfg()
	cfg.Deploy.Target = "github"
	cfg.Deploy.GitHub = config.GitHubTarget{Owner: "a", Repo: "b", Branch: "gh-pages", APIBase: ts.URL}
	req := &Request{DistDir: dist, Cfg: cfg, Token: "tok", Log: func(level, msg string) {}}
	if _, err := (&GitHubDeployer{}).Deploy(context.Background(), req); err != nil {
		t.Fatalf("已有分支部署失败: %v", err)
	}
	mu.Lock()
	gotParent, gotRef := parentSeen, refUpdated
	mu.Unlock()
	if !gotParent {
		t.Error("已有分支的新 commit 应包含旧 ref 作为 parent")
	}
	if !gotRef {
		t.Error("已有分支应通过 PATCH 和布尔 force:true 更新 ref")
	}
}

func TestCloudflareDeploy(t *testing.T) {
	dist := fakeDist(t)
	files, _, err := CollectFiles(dist, HashFlags{Blake3: true})
	if err != nil {
		t.Fatal(err)
	}
	// 第一个文件标记为已存在（无需重传），第二个需要上传
	existing := files[0].Blake3
	var uploaded []string
	var manifestSeen bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/upload-token"):
			_, _ = w.Write([]byte(`{"success":true,"result":"upload-jwt"}`))
		case r.URL.Path == "/pages/assets/check-missing":
			_, _ = w.Write([]byte(`{"success":true,"result":["` + files[1].Blake3 + `"]}`))
		case r.URL.Path == "/pages/assets/upload":
			var payload []map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			for _, p := range payload {
				uploaded = append(uploaded, fmt.Sprint(p["key"]))
			}
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		case r.URL.Path == "/pages/assets/upsert-hashes":
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		case strings.HasSuffix(r.URL.Path, "/deployments"):
			manifestSeen = true
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"dep1","url":"paper-blog.pages.dev"}}`))
		default:
			t.Errorf("未预期的请求: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer ts.Close()

	cfg := baseCfg()
	cfg.Deploy.Target = "cloudflare"
	cfg.Deploy.Cloudflare = config.CloudflareTarget{AccountID: "acc", ProjectName: "paper", Branch: "main", APIBase: ts.URL}
	req := &Request{DistDir: dist, Cfg: cfg, Token: "tok", Log: func(level, msg string) {}}

	res, err := (&CloudflareDeployer{}).Deploy(context.Background(), req)
	if err != nil {
		t.Fatalf("部署失败: %v", err)
	}
	if len(uploaded) != 1 || uploaded[0] != files[1].Blake3 {
		t.Errorf("只应上传缺失文件，实际: %v", uploaded)
	}
	if !manifestSeen {
		t.Error("未创建部署")
	}
	if res.URL != "https://paper-blog.pages.dev" {
		t.Errorf("URL 错误: %s", res.URL)
	}
	if existing == "" {
		t.Error("blake3 哈希为空")
	}
}

func TestNetlifyDeploy(t *testing.T) {
	dist := fakeDist(t)
	files, _, err := CollectFiles(dist, HashFlags{SHA1: true})
	if err != nil {
		t.Fatal(err)
	}
	// 上传现在是并发的，计数必须原子化（曾经因此被 -race 抓过）
	var uploads atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/sites/site1/deploys" && r.Method == "POST":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"d1","state":"awaiting_upload","required":["` + files[0].SHA1 + `","` + files[1].SHA1 + `"]}`))
		case strings.HasPrefix(r.URL.Path, "/deploys/d1/files/") && r.Method == "PUT":
			uploads.Add(1)
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/sites/site1/deploys/d1" && r.Method == "GET":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"d1","state":"ready","ssl_url":"https://site1.netlify.app"}`))
		default:
			t.Errorf("未预期的请求: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer ts.Close()

	cfg := baseCfg()
	cfg.Deploy.Target = "netlify"
	cfg.Deploy.Netlify = config.NetlifyTarget{SiteID: "site1", APIBase: ts.URL}
	req := &Request{DistDir: dist, Cfg: cfg, Token: "tok", Log: func(level, msg string) {}}

	res, err := (&NetlifyDeployer{}).Deploy(context.Background(), req)
	if err != nil {
		t.Fatalf("部署失败: %v", err)
	}
	if uploads.Load() != 2 {
		t.Errorf("应上传 2 个文件，实际 %d", uploads.Load())
	}
	if res.URL != "https://site1.netlify.app" {
		t.Errorf("URL 错误: %s", res.URL)
	}
}

func TestVercelDeploy(t *testing.T) {
	dist := fakeDist(t)
	files, _, err := CollectFiles(dist, HashFlags{SHA1: true})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex // 上传是并发的，切片追加需要加锁
	var uploaded []string
	var polled bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v13/deployments" && r.Method == "POST":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"v1","url":"paper.vercel.app","readyState":"BUILDING","missing":["` + files[0].SHA1 + `"]}`))
		case r.URL.Path == "/v2/files" && r.Method == "POST":
			mu.Lock()
			uploaded = append(uploaded, r.Header.Get("x-vercel-digest"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"sha":"` + r.Header.Get("x-vercel-digest") + `"}`))
		case strings.HasPrefix(r.URL.Path, "/v13/deployments/v1") && r.Method == "GET":
			polled = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"v1","url":"paper.vercel.app","readyState":"READY"}`))
		default:
			t.Errorf("未预期的请求: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer ts.Close()

	cfg := baseCfg()
	cfg.Deploy.Target = "vercel"
	cfg.Deploy.Vercel = config.VercelTarget{Project: "paper", APIBase: ts.URL}
	req := &Request{DistDir: dist, Cfg: cfg, Token: "tok", Log: func(level, msg string) {}}

	res, err := (&VercelDeployer{}).Deploy(context.Background(), req)
	if err != nil {
		t.Fatalf("部署失败: %v", err)
	}
	if len(uploaded) != 1 || uploaded[0] != files[0].SHA1 {
		t.Errorf("应只上传缺失文件，实际 %v", uploaded)
	}
	if !polled {
		t.Error("未轮询部署状态")
	}
	if res.URL != "https://paper.vercel.app" {
		t.Errorf("URL 错误: %s", res.URL)
	}
}

func TestMissingTokenFails(t *testing.T) {
	dist := fakeDist(t)
	cfg := baseCfg()
	cfg.Deploy.Netlify = config.NetlifyTarget{SiteID: "x"}
	_, err := (&NetlifyDeployer{}).Deploy(context.Background(), &Request{DistDir: dist, Cfg: cfg})
	if err == nil || !strings.Contains(err.Error(), "Token") {
		t.Errorf("缺少 Token 应报错: %v", err)
	}
}
