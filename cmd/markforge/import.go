package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/importer"
)

// cmdImport 把 Hexo / Hugo 站点的内容迁移进当前 MarkForge 项目。
func cmdImport(args []string) {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	from := fs.String("from", "auto", "源站点类型：auto|hexo|hugo")
	dry := fs.Bool("dry-run", false, "只扫描校验，不写入文件")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "用法: markforge import --from hexo|hugo|auto <源目录> [--dry-run]")
		os.Exit(2)
	}
	src := fs.Arg(0)
	root := findProjectRoot("")
	if root == "" {
		fmt.Fprintln(os.Stderr, "未找到 MarkForge 项目（请先 markforge init 或进入项目目录）")
		os.Exit(1)
	}
	cfg, err := config.Load(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取配置失败:", err)
		os.Exit(1)
	}
	rep, err := importer.Run(importer.Options{
		Source:     src,
		Root:       root,
		ContentDir: cfg.Build.ContentDir,
		StaticDir:  cfg.Build.StaticDir,
		Kind:       *from,
		DryRun:     *dry,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "导入失败:", err)
		os.Exit(1)
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(b))
	prefix := ""
	if *dry {
		prefix = "（预演，未写入）"
	}
	fmt.Printf("%s导入完成：文章 %d，资源 %d，跳过 %d\n", prefix, rep.Imported, rep.Assets, rep.Skipped)
}
