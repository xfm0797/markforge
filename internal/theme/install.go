package theme

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
)

var themeNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// Install 把主题 src 复制为 destDir 下的一个新主题，并改写 theme.yaml 的
// name / displayName。
//
// 用途：主题开发不该从空白目录开始猜目录结构，也不该直接改内置主题
// （下次升级会被覆盖）。"复制一份再改"是 Hexo/Hugo 用户最熟悉的路径。
func (l *Loader) Install(src, destDir, newName string) error {
	if src == "" {
		src = "paper"
	}
	if !themeNameRe.MatchString(newName) {
		return fmt.Errorf("主题名 %q 不合法：只允许小写字母、数字、- 和 _（不超过 32 字符）", newName)
	}
	th, err := l.Load(src)
	if err != nil {
		return fmt.Errorf("主题 %q 不存在: %w", src, err)
	}
	if _, err := os.Stat(destDir); err == nil {
		return fmt.Errorf("目标目录已存在：%s", destDir)
	}

	// 从主题的文件系统根（内置为 embed FS，项目主题为磁盘目录）整体复制。
	err = fs.WalkDir(th.fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(destDir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(th.fsys, p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		// 半成品目录比没有目录更糟：清掉再返回错误。
		_ = os.RemoveAll(destDir)
		return fmt.Errorf("复制主题文件失败: %w", err)
	}

	// 改写标识：名称重复会让 Loader 按目录名覆盖，用户会分不清哪个是哪份。
	th.Name = newName
	th.DisplayName = newName
	data, err := th.ManifestYAML()
	if err != nil {
		return fmt.Errorf("生成 theme.yaml 失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(destDir, "theme.yaml"), data, 0o644); err != nil {
		return err
	}
	return nil
}

// Origin 返回主题来源（内置 / 项目），用于 CLI 与界面展示。
func (t *Theme) Origin() string {
	if t.Builtin {
		return "内置"
	}
	return "项目"
}

// DisplayPath 返回主题的可读位置（内置主题没有磁盘路径）。
func (t *Theme) DisplayPath() string {
	if t.Dir != "" {
		return t.Dir
	}
	return "embedded://themes/" + path.Base(t.Name)
}
