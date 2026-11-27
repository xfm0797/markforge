// markforge —— 跨平台静态站点生成器的桌面端。
//
// 无参数启动：桌面应用（Windows 打开 WebView2 窗口，其他平台打开浏览器）。
// 子命令模式：build / serve / init / new / deploy / version，供脚本与 CI 使用。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/markforge/markforge/internal/app"
	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/credentials"
	"github.com/markforge/markforge/internal/deploy"
	"github.com/markforge/markforge/internal/projects"
	"github.com/markforge/markforge/internal/server"
	"github.com/markforge/markforge/internal/theme"
	"github.com/markforge/markforge/internal/webui"
	mfdesktop "github.com/markforge/markforge/pkg/desktop"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		runApp(args)
		return
	}
	switch args[0] {
	case "init":
		cmdInit(args[1:])
	case "build":
		cmdBuild(args[1:])
	case "serve":
		cmdServe(args[1:])
	case "new":
		cmdNew(args[1:])
	case "deploy":
		cmdDeploy(args[1:])
	case "theme":
		cmdTheme(args[1:])
	case "version", "-v", "--version":
		fmt.Printf("MarkForge %s\n", app.Version)
	case "help", "-h", "--help":
		printHelp()
	default:
		if strings.HasPrefix(args[0], "-") {
			runApp(args) // 顶层 flag，按应用模式启动
			return
		}
		fmt.Fprintf(os.Stderr, "未知命令 %q\n\n", args[0])
		printHelp()
		os.Exit(2)
	}
}

func printHelp() {
	fmt.Print(`MarkForge —— Markdown → 静态站点 的桌面图形化工具

用法:
  markforge                     启动桌面应用（自动查找或创建项目）
  markforge init [目录]         初始化新站点
  markforge build [--drafts]    构建站点到 dist/
  markforge serve [--drafts]    启动本地预览（含热重载）
  markforge new <标题> [--page] [--template 教程] 新建文章
  markforge deploy [--target x] 构建并部署（github|cloudflare|netlify|vercel）
  markforge theme list          列出可用主题（含校验警告）
  markforge theme new <名称>     复制内置主题为可修改的副本（--from 指定起点）
  markforge version             版本信息

示例:
  markforge init my-blog && cd my-blog
  markforge serve --drafts
  markforge deploy --target vercel
`)
}

// ---------------------------------------------------------------------------
// 应用模式
// ---------------------------------------------------------------------------

func runApp(args []string) {
	fs := flag.NewFlagSet("app", flag.ExitOnError)
	project := fs.String("project", "", "站点目录（默认当前目录或最近项目）")
	headless := fs.Bool("browser", false, "强制浏览器模式（不打开原生窗口）")
	_ = fs.Parse(args)

	root := findProjectRoot(*project)
	if root == "" {
		// 回退到上一次打开的站点，仍找不到才在用户目录创建默认项目
		if last, ok := projects.MostRecent(); ok {
			root = last
			fmt.Printf("继续上次的站点：%s\n", last)
		}
	}
	if root == "" {
		// 交互缺省：在用户目录创建默认项目
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, ".markforge", "site")
		fmt.Printf("未找到项目，将在 %s 创建新站点…\n", root)
	}
	a, err := openOrCreate(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}

	// 记录最近项目（失败不影响启动）
	_ = projects.Touch(a.Root(), a.Config().Site.Title)

	token := app.RandomToken()
	control := newControl(a, token)
	defer control.CloseApp()
	if err := control.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "控制服务器启动失败:", err)
		os.Exit(1)
	}
	defer control.Stop()

	url := control.URL()
	fmt.Printf("MarkForge %s · 项目: %s\nUI: %s\n", app.Version, a.Root(), url)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	if !*headless {
		if err := mfdesktop.Run(url, "MarkForge"); err == nil {
			return
		}
	}
	if err := mfdesktop.OpenBrowser(url); err != nil {
		fmt.Println("无法自动打开浏览器，请手动访问上面的地址")
	}
	<-stop
	fmt.Println("\n已退出")
}

// newControl 组装控制服务器并接通事件通道。
func newControl(a *app.App, token string) *webui.Control {
	c := webui.New(a, token)
	a.SetEmitter(c.Emit)
	return c
}

func findProjectRoot(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if env := os.Getenv("MARKFORGE_PROJECT"); env != "" {
		return env
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	cur := wd
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(cur, config.FileName)); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

func openOrCreate(root string) (*app.App, error) {
	if _, err := os.Stat(filepath.Join(root, config.FileName)); err == nil {
		return app.Open(root, nil)
	}
	return app.Create(root, nil)
}

// ---------------------------------------------------------------------------
// init
// ---------------------------------------------------------------------------

func cmdInit(args []string) {
	dir := "."
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		dir = args[0]
	}
	if _, err := app.Create(dir, nil); err != nil {
		fmt.Fprintln(os.Stderr, "初始化失败:", err)
		os.Exit(1)
	}
	fmt.Printf("站点已创建于 %s\n", dir)
	fmt.Println("下一步: markforge serve  →  浏览器打开预览")
}

// ---------------------------------------------------------------------------
// build / serve / new / deploy
// ---------------------------------------------------------------------------

func mustOpen() *app.App {
	root := findProjectRoot("")
	if root == "" {
		fmt.Fprintln(os.Stderr, "当前目录不是 MarkForge 项目（缺少 config.yaml）。请先 markforge init")
		os.Exit(1)
	}
	a, err := app.Open(root, func(ev app.Event) {})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return a
}

func cmdBuild(args []string) {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	drafts := fs.Bool("drafts", false, "包含草稿")
	_ = fs.Parse(args)
	a := mustOpen()
	defer a.Close()
	a.SetEmitter(nil)
	if *drafts {
		cfg := a.Config()
		cfg.Build.Drafts = true
		_ = a.SaveConfig(cfg)
	}
	res, err := a.Build()
	if err != nil {
		fmt.Fprintln(os.Stderr, "构建失败:", err)
		os.Exit(1)
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println("构建完成:", string(b))
}

func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	drafts := fs.Bool("drafts", false, "草稿模式（草稿仅本地可见）")
	port := fs.Int("port", 0, "覆盖端口")
	noOpen := fs.Bool("no-browser", false, "不自动打开浏览器")
	_ = fs.Parse(args)
	a := mustOpen()
	defer a.Close()
	a.SetEmitter(nil)
	if *port > 0 {
		cfg := a.Config()
		cfg.Server.Port = *port
		_ = a.SaveConfig(cfg)
	}
	st, err := a.StartPreview(*drafts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
	fmt.Printf("本地预览: %s（草稿模式: %v）按 Ctrl+C 退出\n", st.URL, *drafts)
	if !*noOpen {
		_ = mfdesktop.OpenBrowser(st.URL)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
}

func cmdNew(args []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(os.Stderr, "用法: markforge new <标题> [--page] [--draft]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("new", flag.ExitOnError)
	page := fs.Bool("page", false, "创建独立页面")
	draft := fs.Bool("draft", false, "创建为草稿")
	template := fs.String("template", "", "文章模板名（内置 default/tutorial/note，或 .markforge/templates/posts 下的文件名）")
	_ = fs.Parse(args[1:])
	a := mustOpen()
	defer a.Close()
	kind := "post"
	if *page {
		kind = "page"
	}
	path, err := a.CreatePostWithTemplate(args[0], kind, *draft, *template)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("已创建:", path)
}

// cmdTheme 管理主题：list 查看可用主题与校验问题，new 复制一份可修改的副本。
func cmdTheme(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法: markforge theme <list|new>")
		os.Exit(2)
	}
	switch args[0] {
	case "list", "ls":
		cmdThemeList()
	case "new", "copy":
		cmdThemeNew(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "未知的 theme 子命令 %q（可用: list, new）\n", args[0])
		os.Exit(2)
	}
}

func cmdThemeList() {
	root := findProjectRoot("")
	dir := ""
	if root != "" {
		dir = filepath.Join(root, "themes")
	}
	l := &theme.Loader{Dir: dir, Builtin: app.BuiltinThemes}
	list := l.List()
	if len(list) == 0 {
		fmt.Println("没有可用主题。")
		return
	}
	fmt.Printf("%-12s %-16s %-10s %-6s %s\n", "名称", "显示名", "版本", "来源", "配置项")
	for _, t := range list {
		fmt.Printf("%-12s %-16s v%-9s %-6s %d\n", t.Name, t.DisplayName, t.Version, t.Origin(), len(t.Config))
		if t.Dir != "" {
			fmt.Printf("  └ %s\n", t.Dir)
		}
		for _, w := range t.Validate() {
			fmt.Printf("  ! %s\n", w)
		}
	}
}

func cmdThemeNew(args []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(os.Stderr, "用法: markforge theme new <名称> [--from paper]")
		os.Exit(2)
	}
	name := args[0]
	fs := flag.NewFlagSet("theme new", flag.ExitOnError)
	from := fs.String("from", "paper", "作为起点的主题名")
	_ = fs.Parse(args[1:])

	root := findProjectRoot("")
	if root == "" {
		fmt.Fprintln(os.Stderr, "当前目录不是 MarkForge 站点（未找到 config.yaml），请先运行 markforge init")
		os.Exit(1)
	}
	themesDir := filepath.Join(root, "themes")
	if err := os.MkdirAll(themesDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建 themes 目录失败:", err)
		os.Exit(1)
	}
	l := &theme.Loader{Dir: themesDir, Builtin: app.BuiltinThemes}
	dest := filepath.Join(themesDir, name)
	if err := l.Install(*from, dest, name); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("已创建主题 %s（基于 %s）\n  %s\n", name, *from, dest)
	fmt.Printf("启用方式：在应用「主题」页点应用，或把 config.yaml 的 theme.name 改为 %q\n", name)
}

func cmdDeploy(args []string) {
	fs := flag.NewFlagSet("deploy", flag.ExitOnError)
	target := fs.String("target", "", "部署平台: github|cloudflare|netlify|vercel")
	_ = fs.Parse(args)
	a := mustOpen()
	defer a.Close()
	a.SetEmitter(func(ev app.Event) {
		if ev.Type == "deploy.log" {
			if m, ok := ev.Payload.(map[string]string); ok {
				fmt.Println(m["message"])
			}
		}
	})
	t := *target
	if t == "" {
		t = a.Config().Deploy.Target
	}
	// CLI 模式允许通过环境变量传 Token（CI 友好）
	if env := os.Getenv("MARKFORGE_DEPLOY_TOKEN"); env != "" {
		_ = a.SetDeployToken(t, env)
	} else {
		store := credentials.New()
		if _, err := store.Get(credentials.KeyName(t)); err != nil {
			fmt.Fprintf(os.Stderr, "未配置 %s Token：在应用内完成授权，或设置环境变量 MARKFORGE_DEPLOY_TOKEN\n", t)
			os.Exit(1)
		}
	}
	res, err := a.RunDeploy(t)
	if err != nil {
		fmt.Fprintln(os.Stderr, "部署失败:", err)
		os.Exit(1)
	}
	fmt.Println("部署完成:", res.URL)
	_ = deploy.All
	_ = server.Status{}
}
