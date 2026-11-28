package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/markforge/markforge/internal/deploy"
)

// 部署历史落在 .markforge/ 下，与站点内容彻底隔离。
// 只保留最近 20 次，足够回答「上次发布成功了吗、多久之前」。
const (
	deployHistoryFile  = ".markforge/deploy-history.json"
	deployHistoryLimit = 20
)

// DeployHistoryEntry 是一次部署记录。
type DeployHistoryEntry struct {
	ID       string `json:"id"`
	Target   string `json:"target"`
	Time     string `json:"time"`
	Success  bool   `json:"success"`
	Duration int64  `json:"duration"` // 毫秒
	URL      string `json:"url"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Message  string `json:"message"`
}

func (a *App) deployHistoryPath() string {
	return filepath.Join(a.root, filepath.FromSlash(deployHistoryFile))
}

// DeployHistory 返回部署历史（最新在前）。
func (a *App) DeployHistory() []DeployHistoryEntry {
	out := []DeployHistoryEntry{}
	data, err := os.ReadFile(a.deployHistoryPath())
	if err != nil {
		return out
	}
	if err := json.Unmarshal(data, &out); err != nil || out == nil {
		return []DeployHistoryEntry{}
	}
	return out
}

// recordDeploy 追加一条部署记录；写入失败不影响部署本身的返回结果。
func (a *App) recordDeploy(target string, res *deploy.Result, deployErr error, elapsed time.Duration) {
	now := time.Now()
	entry := DeployHistoryEntry{
		ID:       now.Format(trashStampFmt),
		Target:   target,
		Time:     now.Format("2006-01-02 15:04:05"),
		Success:  deployErr == nil,
		Duration: elapsed.Milliseconds(),
	}
	if res != nil {
		entry.URL = res.URL
		entry.Files = res.Files
		entry.Bytes = res.Bytes
	}
	if deployErr != nil {
		entry.Message = deployErr.Error()
	} else {
		entry.Message = "部署成功"
	}
	hist := append([]DeployHistoryEntry{entry}, a.DeployHistory()...)
	if len(hist) > deployHistoryLimit {
		hist = hist[:deployHistoryLimit]
	}
	data, err := json.MarshalIndent(hist, "", "  ")
	if err != nil {
		return
	}
	if err := writeFileAtomic(a.deployHistoryPath(), data); err != nil {
		a.Logger("warn", "写入部署历史失败: "+err.Error())
		return
	}
	a.emit(Event{Type: "deploy.history.changed"})
}
