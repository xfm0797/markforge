package app

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/markforge/markforge/internal/deploy"
)

func TestDeployHistoryRecording(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	if got := a.DeployHistory(); len(got) != 0 {
		t.Fatalf("初始历史应为空，实际 %d", len(got))
	}

	a.recordDeploy("github", &deploy.Result{URL: "https://example.com", Files: 12, Bytes: 4096}, nil, 1500*time.Millisecond)
	a.recordDeploy("cloudflare", nil, errors.New("token 无效"), 300*time.Millisecond)

	hist := a.DeployHistory()
	if len(hist) != 2 {
		t.Fatalf("应有 2 条历史，实际 %d", len(hist))
	}
	// 最新在前
	if hist[0].Target != "cloudflare" || hist[0].Success {
		t.Errorf("最新一条应为失败的 cloudflare 记录，实际 %+v", hist[0])
	}
	if hist[1].Target != "github" || !hist[1].Success || hist[1].URL != "https://example.com" {
		t.Errorf("较早一条记录异常：%+v", hist[1])
	}
	if hist[1].Files != 12 || hist[1].Bytes != 4096 || hist[1].Duration != 1500 {
		t.Errorf("部署结果未写入历史：%+v", hist[1])
	}

	// 超过上限后只保留最近 20 条。
	for i := 0; i < 25; i++ {
		a.recordDeploy("github", &deploy.Result{URL: "https://example.com"}, nil, time.Millisecond)
	}
	if got := len(a.DeployHistory()); got != deployHistoryLimit {
		t.Errorf("历史应截断到 %d 条，实际 %d", deployHistoryLimit, got)
	}
}
