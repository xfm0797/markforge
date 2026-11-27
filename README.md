# MarkForge

**Markdown → 静态站点的桌面图形化工具**：一个「Hexo / Hugo 的桌面版」——保留 CLI 级构建性能，提供可视化写作、主题/插件管理与一键部署。

核心引擎用 Go 实现（单文件可执行、编译快、跨平台），桌面外壳用 WebView2 / 系统浏览器承载 React 前端，Go ↔ JS 通过本地回环 RPC + WebSocket 事件流通信。

| 层级 | 选型 |
| --- | --- |
| 核心引擎 | Go 1.21+（并行渲染、增量构建） |
| 桌面外壳 | WebView2（Windows 纯 Go 绑定）/ 浏览器模式，非 Electron |
| 前端 UI | React 18 + TypeScript + TailwindCSS（构建产物 embed 进二进制） |
| 进程通信 | 控制服务器 `127.0.0.1:<随机端口>` + JSON-RPC（`/api/rpc`）与事件 WebSocket（`/api/events`），带一次性 token 鉴权 |

---

## 功能总览

- **Markdown 写作**：CommonMark + GFM（表格 / 任务列表 / 删除线 / 脚注）、front-matter 规范化解析、代码高亮（chroma，构建期内联样式）、KaTeX 数学公式、图片粘贴上传（魔数校验、同名自动去重、文件名清理）、草稿/发布状态、全文搜索、**分屏实时预览**（与正式构建同一渲染管线）与**富文本（WYSIWYG）模式**；保存带乐观锁（外部改动检测 + 冲突裁决）、3 秒自动保存、删除进回收站（可恢复）、每次覆盖前的版本快照（可回滚）
- **主题系统**：主题即模板文件夹（`theme.yaml` + `layouts/` + `assets/`），`theme.yaml` 声明的配置项自动生成 GUI 表单，支持热加载、校验与内容指纹缓存；内置 `paper`（卡片式/深色切换/目录）与 `minimal`（零 JS/单栏文字排版）两个主题
- **插件系统**：内置 Go 插件（toc / reading-time / sitemap / rss / external-links / shortcodes）+ **进程外插件**（JSON-RPC over stdio，任意语言、可热重载、崩溃隔离），支持 `beforeBuild` / `transformHTML` / `afterBuild` 钩子与自定义短代码
- **一键部署**：GitHub Pages（Git Data API）、Cloudflare Pages（Direct Upload 5 步协议）、Netlify（Deploy API）、Vercel（Deployments API）；Token 存入系统凭据库（Windows Credential Manager / macOS Keychain / Secret Service），不可用时降级为 AES-256-GCM 加密文件；部署日志实时可见
- **本地开发**：net/http 静态服务 + fsnotify 递归监听 + 增量构建 + WebSocket 热重载（构建失败以浮层提示、保留上次可用产物）、草稿模式（草稿仅本地可见，生产构建自动排除）
- **配置**：`config.yaml` 是唯一事实来源，GUI 表单 / YAML 原文编辑双向同步，修改即触发增量重建
- **迁移与多项目**：Hexo / Hugo 内容一键导入（Markdown + 静态资源，同名跳过、不覆盖）；最近项目持久化，无参数启动优先回到上次的站点

---

## 快速开始

### 从源码运行

```bash
# 构建前端（一次）
cd web && pnpm install && pnpm build && cd ..

# 编译单文件二进制
go build -o markforge ./cmd/markforge

# Windows 下默认打开 WebView2 原生窗口；其他平台为浏览器模式
./markforge                  # 无参数 → 桌面应用
./markforge init my-blog     # 初始化站点（含默认主题与示例文章）
cd my-blog
./markforge serve --drafts   # 本地预览 + 热重载
./markforge build            # 生产构建 → dist/
./markforge deploy --target vercel
```

### 目录结构

```
markforge/
├── cmd/markforge/          # 入口：桌面应用 + CLI（init/build/serve/new/deploy）
├── internal/
│   ├── config/             # config.yaml 模型、默认值、校验、原子回写
│   ├── content/            # 文章领域模型、front-matter 解析、目录扫描
│   ├── markdown/           # goldmark 渲染器：GFM/脚注/高亮/公式/短代码
│   ├── theme/              # 主题发现、指纹、加载器（磁盘优先、内嵌兜底）
│   ├── tpl/                # html/template 引擎与 40+ 模板函数
│   ├── site/               # 站点数据模型（分页、分类法）
│   ├── build/              # 构建管线：并行渲染 + 三层缓存 + 原子写盘
│   ├── server/             # 开发服务器：静态托管、fsnotify、WebSocket 热重载
│   ├── plugin/             # 插件注册表、内置插件、进程外插件客户端
│   ├── deploy/             # 平台适配器（github/cloudflare/netlify/vercel）
│   ├── credentials/        # 系统凭据库 + 加密文件兜底
│   ├── app/                # 应用装配层（项目、RPC 方法、事件）
│   ├── rpc/                # JSON-RPC 路由
│   └── webui/              # 控制服务器（UI 托管 + 事件广播 + 主题资源）
├── pkg/desktop/            # WebView2 窗口外壳（Windows）/ 浏览器模式
├── pkg/slug/               # URL slug
├── themes/                 # 内置主题 paper 与 minimal（见 docs/ARCHITECTURE.md）
├── web/                    # React + TS + Tailwind 前端源码
├── examples/blog/          # 示例站点（含 Python 插件示例）
└── docs/                   # 架构、使用说明、插件协议
```

---

## 分阶段实现（每阶段均为可运行 MVP）

| 阶段 | 内容 | MVP 验证方式 |
| --- | --- | --- |
| ① 核心引擎 | front-matter → goldmark 渲染 → 构建管线（并行 + 增量） | `markforge build`；`go test ./internal/markdown ./internal/build` |
| ② 主题与插件 | html/template 引擎、主题热加载、插件钩子/短代码/进程外协议 | `examples/blog` 含 notice/figure 等短代码与 Python 插件示例 |
| ③ 本地服务器 | fsnotify 监听 → 增量构建 → WebSocket 热重载、草稿模式 | `markforge serve --drafts`；`go test ./internal/server` |
| ④ 部署模块 | 四平台适配器 + 凭据安全存储 + 部署日志 | `go test ./internal/deploy ./internal/credentials`（httptest 全链路） |

更多细节：[架构文档](docs/ARCHITECTURE.md) · [使用说明](docs/USAGE.md) · [插件协议](docs/PLUGIN_API.md) · [增量构建设计](docs/INCREMENTAL_DESIGN.md)

---

## 界面预览

| 仪表盘 | 编辑器（分屏实时预览） |
| --- | --- |
| ![仪表盘](docs/images/app-dashboard.png) | ![编辑器](docs/images/app-editor.png) |
| **生成的站点（paper 主题）** | **部署中心** |
| ![站点首页](docs/images/theme-home.png) | ![部署](docs/images/app-deploy.png) |
| **生成的站点（minimal 主题）** | |
| ![minimal 主题](docs/images/theme-minimal.png) | |

---

## 扩展指南

**新增平台适配器**：实现 `deploy.Deployer` 接口（`Name/Label/RequiredFields/Deploy`）并加入 `deploy.All()`——前端部署页会根据 `RequiredFields` 自动生成表单，无需改 UI。适配器内部用 `doRequest` 发送请求即可白拿重试（429/5xx/网络错误指数退避），上传循环用 `each` 获得并发与"失败即取消"。

**新增主题**：`markforge theme new <名称> --from paper`（或界面「复制并编辑」）复制一份可修改的副本，改 `theme.yaml` 的 `config` 即可控制 GUI 表单；`markforge theme list` 会显示校验警告。模板函数见 `internal/tpl/funcs.go`。

**新增插件**：Go 内置插件实现 `Descriptor` 钩子；第三方插件参见 [docs/PLUGIN_API.md](docs/PLUGIN_API.md)（任意可执行文件，Python/Node/Shell 均可）。

---

## 性能参考

**万篇站点基准**（32 核 Linux，合成 1 万篇文章 + 11057 个输出文件，`go test ./internal/build -run TestBuildScalePhases -v`）：

| 场景 | 耗时 | 渲染页面 |
| --- | --- | --- |
| 全量构建 | 3.60 s（2780 篇/秒） | 11057 |
| 二次构建（无改动） | **0.39 s** | 1（复用 11052） |
| 改一篇标题 | **0.57 s** | 9 |
| 改一篇正文（字数变 → 首页聚合值变） | 0.90 s | 1008 |

无改动重建基准 `BenchmarkBuild10k` ≈ 480 ms/op；300 篇站点全量 ≈ 14 ms。

**示例站点**（12 篇）：

| 操作 | 耗时 |
| --- | --- |
| 全量构建（含分类/归档/RSS/Sitemap） | ≈ 20 ms |
| 二次构建（无改动） | ≈ 10 ms |
| 预览样式表（17.9 KB） | gzip 后 5.9 KB（-67%），未改动时 304 / 0 B |

增量策略分四层：内容层用源文件哈希复用 Markdown 渲染；页面层用"渲染输入指纹"跳过模板执行；写盘层比对内容避免无谓重写；清理层在页面集合只增不减时跳过全目录遍历。为什么这样设计、聚合值如何按布局判定、以及下一阶段的依赖图增量方案，见 [docs/INCREMENTAL_DESIGN.md](docs/INCREMENTAL_DESIGN.md)。

预览服务器的缓存与压缩策略见 `internal/server/static.go`；部署的重试/并发策略见 `internal/deploy/retry.go`、`parallel.go`。

---

## 工程约定

- Go Modules 管理依赖；`go vet` 干净；关键路径均有单元测试（渲染、内容解析、构建、服务器、部署、凭据、插件协议）
- 前端产物 `web/dist` 通过 `go:embed` 打进二进制，**单文件分发**
- `config.yaml` 由 GUI 与 CLI 共享，所有修改先校验后原子写盘
- Token 永不落盘到配置文件、永不进日志（UI 中仅显示掩码）

## License

MIT
