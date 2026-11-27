# 使用说明

## 1. 安装与启动

### 从源码构建

```bash
# 前端（一次）
cd web
pnpm install
pnpm build
cd ..

# 二进制
go build -o markforge ./cmd/markforge          # 当前平台
# 交叉编译 Windows（外壳使用纯 Go 的 WebView2 绑定，无需 CGO）
GOOS=windows GOARCH=amd64 go build -o markforge.exe ./cmd/markforge
```

直接运行 `./markforge`（无参数）进入桌面应用：

- Windows：打开 WebView2 原生窗口；
- macOS / Linux：自动打开系统浏览器（同一 UI 与通信协议，可用 `--browser` 强制）。

## 2. 图形界面

| 页面 | 功能 |
| --- | --- |
| 概览 | 站点统计、一键构建、预览启停（含草稿模式）、最近文章、上次构建详情 |
| 文章 | 列表 / 全文搜索 / 草稿过滤 / 新建文章与页面 / 删除 |
| 编辑器 | 分屏实时预览（编辑/预览/分屏/富文本四种模式）、Markdown 工具栏、图片粘贴上传、Ctrl+S 保存、草稿切换 |
| 主题 | 主题卡片切换、`theme.yaml` 配置项自动生成表单（颜色/开关/下拉） |
| 插件 | 启用/禁用、参数编辑；内置插件与进程外插件统一展示 |
| 部署 | 四平台配置表单、Token 授权（系统凭据库）、部署日志实时滚动、结果链接 |
| 设置 | 站点信息/构建/预览/菜单表单，或直接编辑 `config.yaml` 原文（双向同步） |

## 3. CLI

| 命令 | 说明 |
| --- | --- |
| `markforge init [目录]` | 初始化站点（写入 config.yaml、落地默认主题、生成示例文章） |
| `markforge build [--drafts]` | 生产构建到 `dist/`（`--drafts` 仅用于本地检查） |
| `markforge serve [--drafts] [--port N]` | 启动预览服务器 + 热重载 |
| `markforge new <标题> [--page] [--draft]` | 新建文章 |
| `markforge deploy [--target x]` | 构建并部署；Token 可用环境变量 `MARKFORGE_DEPLOY_TOKEN` 注入（CI 场景） |
| `markforge theme list` | 列出可用主题（内置 + 项目），并显示校验警告 |
| `markforge theme new <名称> [--from paper]` | 复制一份主题到项目 `themes/<名称>`，作为可修改的起点 |
| `markforge import --from hexo\|hugo <源目录> [--dry-run]` | 迁移已有站点的 Markdown 与静态资源（同名跳过，不覆盖） |
| `markforge projects` | 列出最近打开的项目 |
| `markforge version` | 版本 |

项目定位顺序：`--project` 参数 → 环境变量 `MARKFORGE_PROJECT` → 当前目录向上查找 `config.yaml` → 最近打开的项目 → 默认新建 `~/.markforge/site`。

## 4. 内容组织

```
my-blog/
├── config.yaml          # 站点配置（唯一事实来源）
├── content/
│   ├── posts/           # 文章（支持 2024-01-02-标题.md 日期前缀）
│   └── pages/           # 独立页面（about.md → /about/）
├── static/              # 原样复制到 dist 根目录（uploads/ 由图片上传写入）
├── themes/              # 主题
├── plugins/             # 进程外插件
└── dist/                # 构建产物
```

### Front-matter

```yaml
---
title: 文章标题            # 缺省取第一个一级标题，再缺省取文件名
date: 2026-01-02 10:00:00 # 缺省取文件名日期前缀，再缺省取文件修改时间
updated: 2026-01-03
tags: [Go, 教程]          # 也支持 "Go, 教程" 逗号写法
categories: [工程]
draft: false              # true 时仅本地草稿预览可见
slug: my-slug             # 缺省由文件名/标题生成
description: 摘要描述
cover: /uploads/cover.png
toc: true                 # 交由 toc 插件处理层级
aliases: [/old-url/]      # 生成 302 重定向占位页
weight: 10                # 置顶排序权重
---
```

### 正文约定

- `<!--more-->` 之前的内容作为列表摘要
- 行内公式 `$E=mc^2$`、块级公式 `$$ ... $$`（KaTeX，需 `params.math: true`）
- 短代码：`{{< notice type="tip" title="提示" >}}…{{< /notice >}}`、`{{< figure src="..." caption="..." >}}`、`{{< youtube id="..." >}}`、`{{< badge text="NEW" >}}`；代码块内的短代码不会被解析

## 5. 预览与热重载

- `markforge serve` 后修改 `content/`、`themes/`、`static/`、`plugins/` 会自动触发**增量构建**并广播刷新；已打开的页面自动重载
- 修改 `config.yaml` 会重载配置并全量重建（GUI 中保存配置效果相同）
- 构建失败时页面底部出现错误浮层，站点保持上一次可用状态；修复后自动恢复
- 切换「草稿模式」只影响本地预览；点「部署」时始终执行生产构建

## 6. 部署

在「部署」页：

1. 填写平台参数（GitHub: owner/repo/branch；Cloudflare: accountId/projectName；Netlify: siteId；Vercel: project）；
2. 粘贴 API Token（GitHub 需 repo 权限；Cloudflare 需 Cloudflare Pages: Edit；Netlify 需 sites:write；Vercel 需 deployments 权限）——保存进系统凭据库；
3. 点「部署到 xxx」：自动生产构建 → 上传 → 日志滚动 → 返回预览链接。

CI 中使用：

```bash
export MARKFORGE_DEPLOY_TOKEN=xxx
markforge deploy --target vercel
```

## 7. 常见问题

- **端口被占用**：预览服务器自动向后尝试 10 个端口，实际地址以「概览」页显示为准
- **主题改了没生效**：确认主题目录在 `themes/<name>` 且含 `theme.yaml`；编辑器保存模板后自动重载
- **Windows 首次打开 WebView2 报错**：安装 [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)（Win11 自带）；或用 `--browser` 浏览器模式
- **Linux 无 Secret Service（无桌面）**：凭据自动降级为 `~/.markforge/secrets.json` 加密文件
