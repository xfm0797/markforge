package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/config"
)

// PluginPreset 是一份可复用的插件快照：启用状态 + 各插件参数。
//
// 预设保存在项目内 .markforge/plugin-presets.json，不写入 config.yaml，
// 避免把「备选方案」混进唯一事实来源。
type PluginPreset struct {
	Name    string                `json:"name"`
	SavedAt int64                 `json:"savedAt"`
	Plugins []config.PluginConfig `json:"plugins"`
}

func pluginPresetFile(root string) string {
	return filepath.Join(root, ".markforge", "plugin-presets.json")
}

// PluginPresets 返回已保存的插件预设（按保存时间倒序）。
func (a *App) PluginPresets() ([]PluginPreset, error) {
	return a.loadPluginPresets()
}

// SavePluginPreset 把当前插件状态保存为命名预设；同名覆盖。
func (a *App) SavePluginPreset(name string) ([]PluginPreset, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("预设名称不能为空")
	}
	if len([]rune(name)) > 40 {
		return nil, fmt.Errorf("预设名称过长（最多 40 字）")
	}
	list, err := a.loadPluginPresets()
	if err != nil {
		return nil, err
	}
	cfg := a.Config()
	next := []PluginPreset{{
		Name:    name,
		SavedAt: time.Now().Unix(),
		Plugins: clonePlugins(cfg.Plugins),
	}}
	for _, p := range list {
		if p.Name != name {
			next = append(next, p)
		}
	}
	if err := a.savePluginPresets(next); err != nil {
		return nil, err
	}
	return a.loadPluginPresets()
}

// ApplyPluginPreset 用预设覆盖当前插件配置。
func (a *App) ApplyPluginPreset(name string) ([]PluginPreset, error) {
	list, err := a.loadPluginPresets()
	if err != nil {
		return nil, err
	}
	var found *PluginPreset
	for i := range list {
		if list[i].Name == name {
			found = &list[i]
			break
		}
	}
	if found == nil {
		return nil, fmt.Errorf("插件预设 %q 不存在", name)
	}
	cfg := a.Config()
	cfg.Plugins = clonePlugins(found.Plugins)
	if err := a.SaveConfig(cfg); err != nil {
		return nil, err
	}
	return a.loadPluginPresets()
}

// DeletePluginPreset 删除命名预设。
func (a *App) DeletePluginPreset(name string) ([]PluginPreset, error) {
	list, err := a.loadPluginPresets()
	if err != nil {
		return nil, err
	}
	next := make([]PluginPreset, 0, len(list))
	for _, p := range list {
		if p.Name != name {
			next = append(next, p)
		}
	}
	if err := a.savePluginPresets(next); err != nil {
		return nil, err
	}
	return a.loadPluginPresets()
}

func (a *App) loadPluginPresets() ([]PluginPreset, error) {
	data, err := os.ReadFile(pluginPresetFile(a.root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []PluginPreset
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("解析插件预设失败: %w", err)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].SavedAt > list[j].SavedAt })
	return list, nil
}

func (a *App) savePluginPresets(list []PluginPreset) error {
	path := pluginPresetFile(a.root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
