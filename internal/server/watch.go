package server

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/markforge/markforge/internal/config"
)

// Watcher 基于 fsnotify 递归监听站点目录，并在文件稳定后合并事件回调。
type Watcher struct {
	root string
	fn   func(paths []string)

	mu      sync.Mutex
	cfg     *config.Config
	fsw     *fsnotify.Watcher
	watched map[string]bool
	stop    chan struct{}
	stopped sync.Once
}

// debounceWindow 内的多个事件合并为一次构建。
const debounceWindow = 150 * time.Millisecond

// NewWatcher 创建并开始监听（调用 Run 启动事件循环）。
func NewWatcher(root string, cfg *config.Config, fn func(paths []string)) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &Watcher{
		root:    root,
		cfg:     cfg.Clone(),
		fn:      fn,
		fsw:     fsw,
		watched: map[string]bool{},
		stop:    make(chan struct{}),
	}
	w.addTree(cfg.Abs(root, cfg.Build.ContentDir))
	w.addTree(cfg.Abs(root, cfg.Build.StaticDir))
	w.addTree(filepath.Join(root, "themes"))
	w.addTree(filepath.Join(root, "plugins"))
	w.addFile(filepath.Join(root, config.FileName))
	return w, nil
}

// UpdateConfig 在配置变化后重算监听范围。
func (w *Watcher) UpdateConfig(cfg *config.Config) {
	w.mu.Lock()
	w.cfg = cfg.Clone()
	w.mu.Unlock()
	// 重新扫描（addDir 幂等）
	cfg2 := w.currentConfig()
	w.addTree(cfg2.Abs(w.root, cfg2.Build.ContentDir))
	w.addTree(cfg2.Abs(w.root, cfg2.Build.StaticDir))
}

func (w *Watcher) currentConfig() *config.Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// Run 进入事件循环，直到 ctx 取消或 Close。
//
// 去抖实现要点：定时器到期事件通过 channel 回到同一个 select 循环里处理，
// 而不是用 time.AfterFunc 起新 goroutine —— 后者会与事件循环并发读写
// pending 切片，构成数据竞争。
func (w *Watcher) Run(ctx context.Context) {
	var (
		timer   *time.Timer
		timerC  <-chan time.Time
		pending []string
	)
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer, timerC = nil, nil
		}
	}
	flush := func() {
		if len(pending) == 0 {
			return
		}
		paths := pending
		pending = nil
		if w.fn != nil {
			w.fn(paths)
		}
	}
	defer stopTimer()

	for {
		select {
		case <-ctx.Done():
			w.Close()
			return
		case <-w.stop:
			return
		case <-timerC:
			stopTimer()
			flush()
		case ev, ok := <-w.fsw.Events:
			if !ok {
				return
			}
			if w.shouldIgnore(ev.Name) {
				continue
			}
			// 新目录加入监听（内容/主题目录可能动态创建）
			if info, err := os.Stat(ev.Name); err == nil && info.IsDir() && ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Rename) != 0 {
				w.addTree(ev.Name)
				continue
			}
			pending = append(pending, ev.Name)
			if timer == nil {
				timer = time.NewTimer(debounceWindow)
				timerC = timer.C
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(debounceWindow)
			}
		case err, ok := <-w.fsw.Errors:
			if !ok {
				return
			}
			_ = err
		}
	}
}

// Close 停止监听。
func (w *Watcher) Close() error {
	var err error
	w.stopped.Do(func() {
		close(w.stop)
		err = w.fsw.Close()
	})
	return err
}

func (w *Watcher) shouldIgnore(name string) bool {
	rel, err := filepath.Rel(w.root, name)
	if err != nil {
		return true
	}
	rel = filepath.ToSlash(rel)
	cfg := w.currentConfig()
	if strings.HasPrefix(rel, cfg.Build.OutputDir+"/") || rel == cfg.Build.OutputDir {
		return true
	}
	for _, p := range []string{".git", ".markforge", "node_modules"} {
		if rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	base := path.Base(rel)
	// 编辑器/保存流程产生的临时文件：不参与构建，否则每次保存会多触发一轮重建。
	if base == ".DS_Store" || strings.HasSuffix(rel, ".tmp") || strings.HasSuffix(rel, "~") ||
		strings.HasPrefix(base, ".mf-save-") || strings.HasPrefix(base, ".#") {
		return true
	}
	return false
}

// addTree 递归添加目录监听（幂等）。
func (w *Watcher) addTree(dir string) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			w.addDir(p)
		}
		return nil
	})
}

func (w *Watcher) addDir(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.watched[dir] {
		return
	}
	if err := w.fsw.Add(dir); err != nil {
		return
	}
	w.watched[dir] = true
}

func (w *Watcher) addFile(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.watched[path] {
		return
	}
	if err := w.fsw.Add(path); err != nil {
		return
	}
	w.watched[path] = true
}
