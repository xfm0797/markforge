# 架构文档

## 1. 总体架构

```
┌─────────────────────────────────────────────────────────────────────┐
│                        桌面外壳 (pkg/desktop)                        │
│   Windows: WebView2 窗口（纯 Go 绑定，无 CGO）                        │
│   macOS/Linux: 系统浏览器模式（同一 UI、同一协议）                     │
└──────────────────────────────┬──────────────────────────────────────┘
                               │ http://127.0.0.1:<随机端口>/?token=...
┌──────────────────────────────▼──────────────────────────────────────┐
│                      控制服务器 (internal/webui)                     │
│  GET  /                → React UI（go:embed web/dist）               │
│  POST /api/rpc         → JSON-RPC（internal/rpc，token 鉴权）        │
│  GET  /api/events      → WebSocket 事件流（构建进度/部署日志/状态）   │
│  GET  /api/theme/<p>   → 当前主题静态资源（预览 iframe 使用）          │
└──────────────────────────────┬──────────────────────────────────────┘
                               │
┌──────────────────────────────▼──────────────────────────────────────┐
│                       应用装配层 (internal/app)                      │
│   项目生命周期 · 配置读写 · 文章 CRUD · 主题/插件管理                  │
│   构建 / 预览 / 部署 编排 · 事件 emit · 凭据                          │
└───┬──────────┬──────────┬──────────┬──────────┬──────────────┬──────┘
    ▼          ▼          ▼          ▼          ▼              ▼
 config     content    build      server      deploy      credentials
 配置模型   内容模型   构建管线   开发服务器   平台适配器    凭据存储
    │          │          │          │          │
    │          │          ▼          ▼          │
    │          │      markdown     Watcher     │
    │          │      (goldmark)   (fsnotify)  │
    │          │          │          │          │
    │          ▼          ▼          ▼          │
    │        theme ◄── tpl ◄── site ◄── plugin  │
    │      （主题 ⇄ 模板引擎 ⇄ 站点数据 ⇄ 插件）  │
    └───────────────────────────────────────────┘
```

### 通信模型（Go ↔ JS）

选择「本地回环 RPC」而非单向 binding 的理由：

1. 桌面模式（WebView2）与浏览器模式共享同一协议，前端零分支；
2. 事件推送（构建进度、部署日志）天然需要服务端 → 前端通道，WebSocket 一次性解决；
3. 一次性随机 token + 仅监听 127.0.0.1，本机其他用户不可达；
4. RPC 方法即 API：CLI 与 GUI 复用同一个 `internal/app`。

同时保留扩展点：WebView2 绑定（`webview.Bind`）可用于后续注册原生能力（文件对话框、系统通知）。

## 2. 构建管线（internal/build）

```
config.yaml ──► 主题加载（指纹）──► 内容扫描（content.LoadDir）
                                        │
                 ┌──────────────────────┤
                 │  过滤草稿/未来文章     │
                 └──────────────────────┤
                                        ▼
             Markdown 渲染（worker 池，min(NumCPU,16)）
             缓存键 = SHA256(源文件) + markdownKey + pluginKey
                                        │
                                        ▼
             插件 transformHTML（外链优化等）
                                        │
                                        ▼
             site.New（文章排序 / 分页 / 标签 / 分类）
                                        │
        插件 beforeBuild（toc 目录树 / 阅读时长）
                                        │
                                        ▼
             模板渲染（每页类型一个独立模板集合，防 define 冲突）
             首页分页 · 文章页(+prev/next+别名重定向) · 页面
             归档(按年) · 标签/分类 · 404 · .markforge-build.json
                                        │
                                        ▼
             写盘（内容一致则跳过，保留 mtime）
             主题 assets + static/ + content/ 附件
                                        │
                                        ▼
             插件 afterBuild（sitemap.xml / rss.xml / 自定义文件）
```

**三层缓存的取舍**

| 层 | 是否缓存 | 理由 |
| --- | --- | --- |
| Markdown 渲染 | ✅ 按内容哈希 | 渲染成本最高，且结果只依赖单文件 |
| 模板渲染 | ❌ 全量 | 输入是整个站点（分页/标签计数/上下篇），依赖图维护成本高于重渲染 |
| 写盘 | ✅ 哈希比对 | 保持文件 mtime 稳定，避免开发服务器无谓刷新与浏览器缓存失效 |

缓存失效条件显式化：Markdown 选项、插件开关/参数、构建器版本任一变化即整缓存作废（宁可多算，不出错页）。

## 3. 模板引擎（internal/tpl + internal/theme）

- 主题目录：`theme.yaml`（元信息 + 配置 schema）+ `layouts/` + `assets/`
- 布局继承：`base.html` 定义 `{{define "base"}}`（骨架），页面布局定义 `{{define "main"}}` 并以 `{{template "base" .}}` 结尾
- **每个页面布局编译为独立模板集合**（base + partials + 该布局），避免多个布局都定义 `main` 时相互覆盖；实现细节上布局文件统一注册为 `__layout__`，规避 Go text/template 「文件名与 define 同名导致 incomplete template」的坑
- 40+ 模板函数：`partial / asset / themeParam / themeBool / slug / dict / where / dateFormat / humanDate / relURL / absURL / safeHTML …`
- 资源引用 `{{ asset "css/style.css" }}` 自动附带内容指纹（`?v=hash8`），并拼接 baseURL 子路径（GitHub Pages 项目站点场景）
- 主题加载顺序：`<root>/themes/<name>` 磁盘优先 → 二进制内嵌主题兜底（`go:embed all:themes`），保证单文件分发可用
- **主题校验（`Validate()`）**：缺必需布局（post/page/archive/404）、theme.yaml 配置项 schema（key 重复、未知 type、select 无 options、color/number 默认值非法）、模板引用了不存在的资源——全部转成构建警告，不静默吞掉
- **布局解析严格化**：`ResolveLayout` 找不到布局时返回空而不是兜底 index；文章/页面缺失布局直接构建失败，归档/标签缺失则跳过并警告
- **主题参数在模板解析前合并**（默认值 + config.yaml 用户值）：funcMap 在解析期捕获参数快照，顺序错了所有可视化配置项都会静默失效
- **主题复制**：`markforge theme new` 与界面「复制并编辑」都走 `Loader.Install`——内置主题在二进制里改不了，定制路径是复制副本再改，升级不覆盖用户改动
- 内置主题两个：`paper`（卡片式、深色切换、目录）与 `minimal`（零 JS、单栏文字排版、跟随系统的深色）

## 4. 插件系统（internal/plugin）

两类插件、三个扩展点、四个钩子：

```
                ┌──────────────────────────────┐
   Go 内置插件   │  toc / reading-time /        │  直接操作 BuildContext
   （编译期）    │  sitemap / rss / external-   │  零序列化开销
                │  links / shortcodes          │
                └──────────────────────────────┘
                ┌──────────────────────────────┐
   进程外插件    │  plugins/<name>/plugin.yaml  │  任意语言
   （运行期）    │  command: [python3, main.py] │  JSON Lines over stdio
                └──────────────────────────────┘  15s 超时、崩溃隔离、可热重载
```

| 钩子 | 时机 | 典型用途 |
| --- | --- | --- |
| `beforeBuild` | 内容解析后、渲染前 | 预计算、校验、注入数据 |
| `transformHTML` | 每篇文章 HTML 渲染后 | 外链处理、注入组件、文本替换 |
| `afterBuild` | 全部写盘后 | 生成 sitemap/RSS/搜索索引（可写文件） |
| `shortcode` | Markdown 管线内 | `{{< notice >}}`、`{{< figure >}}` 等组件 |

安全默认：**进程外插件未在 config.yaml 显式启用时默认关闭**，避免 clone 项目后自动执行未知代码。

## 5. 开发服务器（internal/server）

- 静态托管 dist，HTML 响应注入热重载脚本（断线自动重连）
- **HTTP 缓存语义**：`Last-Modified` 取文件真实 mtime，`ETag` 由 `(mtime, size, 是否压缩)` 生成；命中 `If-None-Match` / `If-Modified-Since` 直接 304。`Cache-Control: no-cache` 表示"每次回源校验"——改完立刻生效，但没改的 CSS/JS 只花一个 304 往返
- **按需 gzip**：文本类（html/css/js/json/xml/svg）且 >1KB 才压缩，图片/字体/压缩包跳过；压缩表示带 `-gz` 后缀的独立 ETag，避免与未压缩表示串缓存
- **二进制走标准库**：图片/字体/视频交给 `http.ServeContent`，保留 `Range` 语义（预览里拖动视频进度条）；HTML 因需注入脚本走自定义输出
- `Watcher`：fsnotify 递归监听 content/themes/static/plugins/config.yaml；150ms 去抖合并；忽略 dist/.git/.markforge
- config.yaml 变化 → 从磁盘重载配置并全量重建（CLI 手工编辑与 GUI 编辑双向同步）
- 构建失败广播 `build-error`，页面浮层提示，且**保留上一次可用产物**（网站不白屏）
- 端口占用自动 +1 重试（最多 10 个）；`port=0` 时回读内核分配的真实端口
- 草稿模式：`build.drafts=true` 时草稿进入 dist，但**部署与手动构建恒为生产模式**（草稿绝不进线上）

## 6. 部署（internal/deploy）

| 平台 | 协议 | 关键点 |
| --- | --- | --- |
| GitHub Pages | REST Git Data API | blobs→tree→commit→ref（blob 8 路并发），无需本地 git；自动启用 Pages；自定义域名写 CNAME |
| Cloudflare Pages | Direct Upload 5 步协议 | upload-token(JWT)→check-missing→upload(blake3)→upsert-hashes→manifest 部署 |
| Netlify | Deploy API | {path: sha1} 清单 → 并发上传 required（4 路）→ 轮询 ready |
| Vercel | Deployments API | v13 创建 → v2/files 并发上传缺失（x-vercel-digest）→ 轮询 READY |

三处公共设施（`retry.go` / `parallel.go`）：

- **重试**：网络错误、408/425/429/5xx 触发指数退避（500ms 起，封顶 8s，±20% 抖动），优先遵循 `Retry-After`。非幂等方法（POST 建部署）不重试 5xx——服务端可能已经生效，重试会重复创建；429 例外，因为请求根本没被处理
- **并发**：`each(ctx, n, workers, fn)` 统一控制并发度，任一文件失败立即取消其余任务，不做"传完 499 个才发现第 3 个失败"的无用功
- **轮询**：`poll(ctx, interval, timeout, fn)` 用 ticker + ctx，用户取消时立刻退出，而不是 `time.Sleep` 傻等

适配器全部通过 `httptest` 假服务器做全链路单元测试（请求形状、增量上传、失败分支、重试与取消）。新增平台只需实现 `Deployer` 接口并注册。

## 7. 凭据（internal/credentials）

优先系统凭据库（zalando/go-keyring：Windows Credential Manager / macOS Keychain / Linux Secret Service），探测失败自动降级为 `~/.markforge/secrets.json`（AES-256-GCM，密钥文件 0600）。UI 仅展示掩码（`ghp_1••••abcd`）。

## 8. 前端（web/）

React 18 + TypeScript + TailwindCSS，Vite 构建，产物 embed 进二进制。页面：概览 / 文章 / 编辑器 / 主题 / 插件 / 部署 / 设置（表单 ⇄ YAML 双模式）。hash 路由支持深链（`#/editor?path=...`）。

编辑器实时预览走 `preview.render` RPC——与正式构建同一渲染器与插件管线，所见即所得。

## 9. 单文件分发

`go:embed` 打进二进制的资源：

- `web/dist`（React UI）
- `themes/paper`（默认主题）

因此交付物只有一个可执行文件（Windows 上 ≈ 22MB），`markforge init` 会把内置主题落地到用户项目（可直接魔改）。
