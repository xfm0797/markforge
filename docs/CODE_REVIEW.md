# MarkForge 代码评审报告

> 评审对象：`/workspace/markforge`（Go 10,000 行 + React/TS 前端）
> 评审时间：2026-11-15
> 方法：逐文件静态阅读 → `go vet` → `go test -race` → `pprof` 热点分析 → 端到端 CLI/HTTP 验证 → 修复后复测

## 一、结论摘要

基线本身是"能跑通"的（`vet` 干净、7 个包测试全绿），但隐藏着 **6 处并发缺陷、8 处正确性缺陷、1 处安全开关失效**。全部已修复并补了回归测试；测试数从 24 增至 36，`-race` 从 3 处告警降到 0。

复评审又追出 **1 处测试隔离缺陷 + 1 处端口回读缺陷**（跨包共用 `examples/blog` 导致的随机失败），见第六节。

第二轮迭代聚焦"跑起来之后的体验"，补齐了 **2 处 HTTP 语义缺陷 + 8 处部署可靠性/性能缺陷**（缓存失效、白传流量、无重试、串行上传、O(n²) 查找、重复请求），见第八节。测试数 36 → **53**。

第三轮迭代补齐主题系统：新增内置主题 minimal、主题校验器与脚手架命令，追出 **3 处"构建成功但结果不对"的主题缺陷**（参数快照时序、CSS 变量覆盖顺序、缺布局静默渲染），见第九节。测试数 53 → **58**。

第四轮迭代聚焦编辑工作流：给保存加上乐观锁（多窗口/外部编辑器改动不再被静默覆盖）、给上传加上魔数校验与同名去重，并追出 **2 处前端编辑器交互缺陷**（工具栏插入错位、富文本模式打字回退），见第十节。测试数 58 → **63**。

| 级别 | 数量 | 处理 |
| --- | --- | --- |
| P0 并发 / 崩溃 | 6 | 全部修复 + 回归测试 |
| P1 正确性 / 安全 | 11 | 全部修复 + 回归测试 |
| P2 性能 | 7 | 全部优化，构建耗时 -34%，搜索 -94% |
| 已知限制 | 5 | 记录在案，附原因与后续方案 |

最关键的一条结论：**`Options.Unsafe` 是一个失效的安全开关**——代码无条件启用 `html.WithUnsafe()`，而短代码和 KaTeX 又依赖这个"错误行为"才能工作。修正开关后立刻暴露出占位符机制与 raw HTML 转义的耦合，最终两处一起改（见 P1-1、P1-2）。

---

## 二、P0：并发与崩溃

| # | 位置 | 问题 | 影响 |
| --- | --- | --- | --- |
| 1 | `server/server.go` `Start` / `Stop` | `s.httpSrv` 在锁外赋值，`Stop` 在另一 goroutine 读取 | `-race` 在 `TestDraftToggle` 稳定复现；极端情况关停丢失或 nil 解引用 |
| 2 | `server/hub.go` `Broadcast` | 多 goroutine 并发 `WriteMessage` 同一连接 | gorilla/websocket 规定写必须串行，否则 **panic 直接杀掉整个桌面进程**（构建事件与部署日志来自不同 goroutine） |
| 3 | `server/watch.go` `Run` | `time.AfterFunc(flush)` 在独立 goroutine 读写事件循环的 `pending` 切片 | 数据竞争 + 事件丢失（去抖窗口内的变更可能不被构建） |
| 4 | `plugin/plugin.go` `Registry` | `cfg` 字段 `SetConfig` 写 / `Enabled` 读均无锁；`Options` 无锁遍历 `items` | GUI 保存配置与构建并发时竞争 |
| 5 | `rpc/rpc.go` `Handler` | 没有任何 panic 恢复；请求体无大小上限 | 任一 App 方法 panic（如插件返回异常数据）会让整个应用退出；超大请求体可打爆内存 |
| 6 | `deploy/deploy_test.go` | 测试在 handler goroutine 里自增共享计数器 | `-race` 直接判失败，掩盖真实问题 |

**修复要点**

- 1：`httpSrv` 与 `running/port/ln` 一起在锁内发布；goroutine 用局部变量 `srv`。
- 2：引入 `client{conn, mu}`，每条连接一把写锁；`Close` 改为锁外关闭，避免慢连接阻塞广播。
- 3：定时器改为 `time.Timer` + `timerC` 回到同一个 `select`，去抖逻辑单 goroutine 化。
- 4：抽出 `enabledLocked()`（调用方持锁），`Enabled/Options/active` 统一 `RLock`，杜绝 `RWMutex` 重入死锁。
- 5：`defer recover()` 转成 `{ok:false,error}` 响应；`http.MaxBytesReader(16MB)`。
- 6：断言变量加 `sync.Mutex`。

新增回归测试：`TestHubConcurrentBroadcast`（6 goroutine × 40 条并发广播）、`TestRegistryConcurrentAccess`（配置热切换 + 并发读）。

---

## 三、P1：正确性与安全

| # | 位置 | 问题 | 修复 |
| --- | --- | --- | --- |
| 1 | `markdown/markdown.go` `New` | `goldmark.WithRendererOptions(html.NewRenderer(html.WithUnsafe()))` 无条件生效，随后又追加一次 `WithUnsafe()`；**`Unsafe:false` 完全不生效**，同时重复的 `WithRendererOptions` 是后者整体覆盖前者 | 按 `opts.Unsafe` 只构造一次 renderer |
| 2 | `markdown/shortcode.go` / `math.go` | 短代码与块级公式用 **HTML 注释** 占位；关闭 raw HTML 后 goldmark 输出 `<!-- raw HTML omitted -->`，回填失效 → **短代码与公式静默消失** | 改用纯文本占位符 `MFPHSB<n>X` / `MFPHMB<n>X`，不受转义策略影响 |
| 3 | `markdown/markdown.go` `renderFragment` | 短代码可把含自身的内容再交给 `RenderMarkdown`，无深度上限 | `maxShortcodeDepth = 8`，超限返回可读错误 |
| 4 | `app/app.go` `CreatePost` | `fmt.Sprintf("title: %s", title)` 手拼 YAML | 改用 `yaml.Marshal` 走结构化序列化 |
| 5 | `server/server.go` `handleStatic` | 只用 `path.Clean`，Windows 下 `\` 同样是分隔符 → `/..\..\windows\win.ini` 可读出输出目录外文件 | 新增 `safeJoin`：反斜杠归一化 → `path.Clean` → `filepath.Rel` 前缀校验 |
| 6 | `webui/server.go` `authorized` | `t == c.token` 非常量时间比较 | `subtle.ConstantTimeCompare` |
| 7 | `webui/server.go` `handleIndex` | `"web/dist/" + r.URL.Path` 直接拼接 | `path.Clean` + 显式拒绝 `..` |
| 8 | `app/app.go` `RunDeploy` | 复用 `dist` 目录部署：与开发服务器重建交叉写盘，可能上传半成品；预览在草稿模式时存在误传风险 | 独立构建到 `.markforge/deploy-dist`（强制 `drafts=false`、`cleanOutput=true`）后再上传 |
| 9 | `build/builder.go` `selectContent` | 未来文章判定写成 `now.Add(24h)` → **明天发布的文章今天就会出现在首页** | 改为与 `now` 比较 |
| 10 | `build/builder.go` `renderSite` | `perPage` 为 0 时 `(n+p-1)/p` 除零 panic（`config` 归一化兜不住手工改坏的 YAML） | `perPage <= 0` 兜底为 10 |
| 11 | `build/builder.go` `redirectHTML` | front-matter 的 `alias` 未转义直接拼入 HTML | `html.EscapeString` |

补充修复（同属 P1）：

- `app.SavePost` 用固定的 `<file>.md.tmp` 做临时文件，并发保存同一篇会互相覆盖；改为 `os.CreateTemp`（同目录保证 Rename 原子）+ 失败路径清理。
- `server/watch.go` `shouldIgnore` 用 `HasSuffix(rel, p)` 判断忽略目录，会误伤 `xxxnode_modules` 这类名字；同时没有忽略保存流程产生的临时文件（每次保存多触发一轮重建）。改为前缀匹配 + 显式忽略 `.tmp` / `~` / `.mf-save-*`。

回归测试：`TestRenderSafeModeKeepsShortcodeAndMath`、`TestRenderShortcodeRecursionGuard`、`TestCreatePostWithYAMLTrickyTitle`（`Redis 入门: 从零开始`、`标题带 # 井号`、引号开头等 5 组）、`TestSafeJoin` / `TestSafeJoinRejectsEscape`、`TestFuturePostExcluded`。

---

## 四、P2：性能

测量环境：AMD EPYC 9K65 / 32 核 / Linux，`go test -bench`（含真实磁盘读写）。

| 场景 | 优化前 | 优化后 | 手段 |
| --- | --- | --- | --- |
| 500 篇站点重新构建 | 238 ms | **157 ms** | 并行渲染 + 预解析 partial |
| 300 篇站点重新构建 | — | **81 ms** | 同上 + prune 取代全量清空 |
| 全文搜索（500 篇） | 18.1 ms | **2.6 ms** | 指纹缓存 + 预计算检索串 |
| 全文搜索（200 篇） | — | **1.0 ms** | 同上 |

具体做法：

1. **`cleanOutput` 语义改造（收益最大）**：原先每轮构建前 `cleanDir(dist)` 再全量重写 700 个文件，增量写入完全失效。改为构建成功后 `prune` 掉本次未产出的文件（自底向上删空目录）。语义等价、写盘量降为"只写变化的文件"。`prune` 特意放在 `afterBuild` **之前**，避免误删进程外插件直写输出目录的文件。
2. **模板渲染并行化**：`renderSite` 改为"先收集任务再 worker pool 执行"。`html/template` 执行期只读，每个任务独立 Buffer，天然并发安全。238 → 193 ms。
3. **`partial` 热路径**：`pprof` 显示 `funcMap.func1`（即 `partial`）占 **28.7% CPU**——每次调用都走 `ExecuteTemplate`，它要加锁查模板名字表。改为解析期把 partial 预解析成 `map[string]*template.Template`，执行期直接 `Execute`。193 → 157 ms。
4. **写盘比较**：`sha256.Sum256(old) == sha256.Sum256(data)` 对一个 30KB 文件算两遍哈希，改为 `bytes.Equal`。
5. **列表与搜索**：`Posts()` 原先每次击键都重新读盘、解析 500 份 front-matter 并重建小写 haystack。改为 `(相对路径, mtime, size)` 指纹缓存 + 加载时预计算检索串；保存/新建/删除时主动失效。18.1 → 2.6 ms。
6. **静态托管**：`strings.NewReader(string(data))` 会把整个文件复制一遍，改 `bytes.NewReader`。
7. **构建进度事件被丢弃**：`server.buildNow` 里 `WithProgress(func(p build.Progress){})` 是空实现，UI 永远收不到进度。改为广播 `build.progress`（与 app 层事件名对齐，前端已监听该事件）。

附带：全仓库 `gofmt -w`（原先 19 个文件未格式化）、删除 `markdown.Render` 中恒为假的分支、删除 `min2` 之类的手写 `min`、删除 `liveReloadScript` 里引用不存在对象的死代码。

---

## 五、已知限制（本次未改，但需要知情）

1. **加密文件凭据后端只是混淆**。系统凭据库不可用时降级为 AES-256-GCM 文件，但密钥 `.key` 与密文 `secrets.json` 放在同一目录，能防"顺手翻看文件"，防不住本机同用户的攻击。真正的修复需要 DPAPI（Windows）/ Keychain（macOS）绑定当前用户——即已实现的 `keyring` 路径，因此该后端应视为兜底。
2. **模板层始终全量重渲染**。首页分页、归档、标签页依赖全站数据，做页面级增量需要依赖图分析。500 篇以内代价可接受（157 ms）；上万篇站点需要引入依赖追踪。
3. **富文本模式往返精度**受 turndown 限制（表格、自定义容器会降级），分屏 Markdown 模式无此问题。
4. **`config.Clone()` 走 YAML 往返**（每次 RPC 约 50 µs），换了值拷贝就得为"切片/映射共享底层数组"建立约束，暂不改。
5. **进程外插件绕过 `ctx.WriteFile` 直写的文件**不会被 `prune` 纳入管理，需要插件自行清理。

---

## 六、复评审补充：测试隔离与端口回读

第一轮修完后 `go test ./...` 全绿，但 `go test -race -count=1 ./internal/...` 偶发失败：

```
--- FAIL: TestBuildExampleSite
    builder_test.go:48: 读取 examples/blog/dist/sitemap.xml 失败: no such file or directory
```

单包运行必然通过、全量跑才失败 —— 典型的多包测试互相污染。根因有三条：

| # | 问题 | 说明 |
| --- | --- | --- |
| 1 | `build` 与 `server` 两个包的测试**共用仓库内 `examples/blog`** | `go test` 默认按 `-p=NumCPU` 并行执行包。build 测试 `RemoveAll(dist)` 后重建，server 测试同时在同一个 dist 里构建、`prune`，于是 sitemap 被对方删掉 |
| 2 | `server` 测试**直接改写 `content/posts/hello-markforge.md`** 来触发热重载 | 测试若在恢复文件前失败，仓库内容被永久污染；并行时还会干扰 build 测试的正文断言 |
| 3 | `server` 测试把端口写死成 `4399` | 本机正好跑着 `markforge serve`，或并行跑两轮测试，直接 `address already in use` |

顺带暴露一个真实产品缺陷：`listen()` 在 `port = 0` 时返回的是**请求值 0 而非内核分配的真实端口**，`URL()` / `Status()` 因此永远是 `http://127.0.0.1:0`。这个能力此前没有任何调用方，测试一用就露馅。

**修复**

- 新增 `internal/testsupport`：`RepoRoot()` 用 `runtime.Caller` 定位仓库根，`ExampleSite()` 把 `examples/blog` 复制到 `t.TempDir()` 并跳过 `dist` / `.markforge`。build、server 两个包的测试全部改为在副本上操作，仓库不再残留构建产物。
- `newTestServer` 端口改为 `0`，由内核分配；`TestServeAndHotReload` 通过 `s.URL()` 拿到真实端口。
- `listen()` 改为 `net.JoinHostPort` + 回读 `ln.Addr().(*net.TCPAddr).Port`，同时修掉 IPv6 host 拼接问题（`::1:4000` 是非法地址，必须写成 `[::1]:4000`）。
- 删除 `builder_test.go` 里重复的 `copyTree`（逻辑收归 `testsupport.CopyTree`）。

**验证**：`go test -race -count=3 ./internal/...` 连续三轮全绿；`go test ./...` 后 `examples/blog` 下无 `dist`、无 `.markforge`。

教训：**"测试全绿"只在单包维度成立时不算全绿**。凡是会写盘的测试，就不能指向仓库内的真实目录；凡是会监听端口的测试，就不能写死端口。

---

## 七、验证方式

```bash
cd /workspace/markforge

# 静态检查 + 单元测试 + 竞态检测（应为 0 告警）
go vet ./...
go test -race ./internal/...

# 性能基准
go test ./internal/build/ -run XXX -bench BenchmarkBuild300 -benchtime 5x
go test ./internal/app/   -run XXX -bench BenchmarkPostsSearch -benchtime 50x

# 端到端
go build -o markforge ./cmd/markforge
./markforge init /tmp/demo && cd /tmp/demo
./markforge build          # 产物 + 陈旧文件清理
./markforge serve --drafts # 热重载预览
```

修复后实测：`go vet` 无输出；`go test -race ./internal/...` 9 个包全绿、无 `DATA RACE`；36 个测试通过（`-count=3` 连跑三轮仍全绿）。

---

## 八、第二轮迭代：预览链路的缓存语义与部署可靠性

第一轮解决的是"能不能跑对"，第二轮盯的是"跑起来之后体验如何"。仍然以实测缺陷为驱动，不做事先设想的重构。

### 8.1 预览服务器：缓存完全失效 + 白传流量

`handleStatic` 对非 HTML 文件调用 `http.ServeContent(w, r, name, time.Now(), ...)`。第三个参数是 **modtime**，传 `time.Now()` 意味着每次请求的 `Last-Modified` 都不一样：

- 浏览器的 `If-Modified-Since` 永远对不上 → **304 永远不会发生**，每次刷新都全量重传 CSS/JS；
- 响应语义本身就是错的（文件明明没变，却宣称"刚刚修改过"）；
- 没有任何压缩，17KB 的主题 CSS 原样发送。

修复（`server/static.go`）：

| 项 | 做法 |
| --- | --- |
| 校验值 | `ETag = W/"<mtimeNano>-<size>[-gz]"`，`Last-Modified` 取 `info.ModTime()` |
| 304 | 先比 `If-None-Match`（支持 `*`、列表、弱比较），没有再退化到 `If-Modified-Since` |
| 缓存策略 | `Cache-Control: no-cache`——允许存但每次回源校验，改完立即生效，没改只花一个 304 |
| 压缩 | 文本类且 >1KB 才 gzip；压缩表示用带 `-gz` 后缀的独立 ETag，避免两种表示串缓存；`Vary: Accept-Encoding` |
| Range | 二进制与小文件交回 `http.ServeContent`，保留 `Range`/`If-Range`（预览视频可拖动）；只有 HTML 与可压缩文本走自定义输出 |
| 路径解析 | `/posts/x`、`/posts/x/` 统一回退 `index.html`；`HEAD` 只回头不回体 |

实测（默认主题 style.css）：

```
未压缩 17968 B  →  gzip 5908 B（-67%）
二次请求（If-None-Match）→ 304，0 B
```

### 8.2 部署：一次抖动就要重头再来

四个适配器的 `do` 闭包都是"一次 `client.Do`，失败即返回"。这在桌面端特别伤：用户点"部署"，传了 300 个文件后第 301 个撞上 Cloudflare 的 502，整次作废，进度条归零。另外还有几处明显的浪费：

| # | 问题 | 修复 |
| --- | --- | --- |
| 1 | 无重试，偶发 429/5xx 直接失败 | `retry.go`：指数退避 + `Retry-After` + 抖动；429 全方法可重试，5xx 仅幂等方法 |
| 2 | 串行上传（Netlify/Vercel 逐文件） | `each()` 并发 4 路，任一失败立即取消其余 |
| 3 | `findFile` / `findBySHA` 在循环里线性查找 → O(n²) | 预建 `map[sha]*File` |
| 4 | `strings.NewReader(string(body))` 把二进制转成字符串再转回 | `bytes.NewReader`，省一次全量拷贝 |
| 5 | 轮询用 `time.Sleep`，取消后还要空转 | `poll()` + ticker + ctx，取消即退出 |
| 6 | Cloudflare 先调一次 upload-token 丢掉，再调一次解析 | 一次请求解析 `result`（裸字符串或 `{jwt}`） |
| 7 | Cloudflare 只按 50 个/批切分，50 张 5MB 图会拼出 330MB 请求体 | 数量 + 体积双阈值（50 个 / 8MB base64） |
| 8 | 上传日志每个文件一行，刷屏 | 每完成 10% 记一条进度 |

### 8.3 新增测试

| 文件 | 覆盖 |
| --- | --- |
| `server/static_test.go` | 条件 GET（ETag/If-Modified-Since 各 304）、gzip 往返与 `q=0`、图片不压缩、Range 206、`/about` 回退、HEAD、`Accept-Encoding` 解析 |
| `deploy/retry_test.go` | 429+Retry-After 成功、GET 5xx 重试、**POST 5xx 不重试**、404 不重试、重试耗尽、ctx 取消立即返回、Retry-After 解析 |
| `deploy/parallel_test.go` | 并发度不超限、失败即取消（不跑完全部任务）、空任务 |

测试数 36 → **53**，`go test -race -count=1 ./internal/...` 9 包全绿。

### 8.4 这轮学到的

- **"服务能返回 200" 不等于 "HTTP 语义正确"**。`ServeContent` 传错 modtime 不会报错、不会挂测试，只会让用户在每次刷新时多花几百 KB 流量。
- **重试必须区分方法幂等性**。给 `POST /deploys` 无条件重试，会在网络抖动时创建出两个部署、两份账单。
- **并发上传的错误处理要比并发本身更小心**：`each` 用 `sync.Once` 记录首个错误并取消 ctx，避免几十个 goroutine 同时写错误变量（第一轮 GitHub 那段手写并发就有这个隐患）。


---

## 九、第三轮迭代：主题系统——第二用户、校验与脚手架

主题是本产品"可扩展性"故事的核心，但此前只有一个内置主题：模板层的隐含假设
（一定有 post.html、asset 引用一定有效、参数一定按预期合并）从来没有第二个用户来
证伪。这轮给主题系统补上"第二用户 + 校验器 + 脚手架"。

### 9.1 修出的真缺陷（都是"构建成功但结果不对"）

| # | 缺陷 | 修复 |
| --- | --- | --- |
| 1 | **主题参数全部静默失效**：`funcMap` 在解析期捕获参数快照，而 `Reload` 是解析完才把参数写进引擎——模板拿到的永远是空表，GUI 里改主题色、开关目录全部无效 | 参数在解析前合并，`funcMap` 显式接收快照；回归测试锁定（改 accent 后断言产物包含该值） |
| 2 | **自定义变量被主题默认值覆盖**：paper 的 `<style>:root{--accent}` 排在 `<link rel="stylesheet">` 之前，同优先级下后出现的样式表声明胜出——即使参数传到了模板，用户的主题色也会被 CSS 里的默认值盖掉 | `<style>` 移到样式表之后；新增顺序断言测试 |
| 3 | **缺布局静默渲染错页**：主题缺 `post.html` 时 `ResolveLayout` 兜底返回 `index`，文章页被渲染成一张分页列表——不 404、不报错、内容全错 | 返回空字符串；文章/页面缺布局**构建失败**，归档/标签缺布局跳过并警告 |
| 4 | 主题缺陷（select 忘写 options、color 默认值非法、模板引用不存在的资源、key 重复……）全部无声 | `Validate()` 输出可读问题列表，构建时转为警告 |
| 5 | 并发上传让 deploy 测试自身的计数器变成共享变量（`uploads++`、切片 append），`-race` 偶发判失败 | 计数改 `atomic.Int32`，切片加锁——`-race` 抓到的这次是真问题，不是误报 |

### 9.2 新增能力

- **内置主题 `minimal`**：零 JavaScript、单栏文字排版、衬线/无衬线双字体（CSS 变量切换）、跟随系统的深色模式。作为主题机制的"第二用户"，它让假设变成约束
- **主题校验**：`theme.Validate()` 覆盖布局完整性、theme.yaml schema、资源引用三大类；内置主题本身必须零警告（测试锁定）
- **脚手架**：`markforge theme list`（含校验警告）与 `markforge theme new <名称> [--from paper]`；GUI 主题页新增「复制并编辑」（RPC `themes.install`）。内置主题在二进制里改不了，定制路径统一为"复制副本再改"，升级不覆盖用户改动
- **`Loader.Install`**：复制 + 改写 theme.yaml 标识 + 目标已存在拒绝覆盖 + 失败清理半成品目录

### 9.3 新增测试

| 文件 | 覆盖 |
| --- | --- |
| `theme/theme_test.go` | 校验器全类目（缺布局/坏 schema/坏资源引用）、两个内置主题零警告、严格布局解析（缺 post 返回空、single 回退）、Install（标识改写、拒绝覆盖、拒绝非法名） |
| `build/theme_test.go` | 同一内容分别用 paper/minimal 构建成功、主题参数进入产物（`--accent`、`data-dates`）、样式表先于自定义变量、主题资源被复制进 dist |

测试数 53 → **58**，`go test -race -count=1 ./internal/...` 9 个含测试的包全绿。

### 9.4 这轮学到的

- **抽象只有第二个用户出现后才是真的**。缺 post.html 兜底 index、参数快照时序、CSS 变量覆盖顺序——这三个 bug 在只有一个主题的世界里不可能被发现，因为 paper 的模板恰好"配合"了所有错误行为。
- **"构建成功"不是主题质量的信号**。主题问题的表现层在页面、配置层在表单，只有主动校验才能把问题从"用户怀疑框架"变成"日志里的一行警告"。

---

## 十、第四轮迭代：编辑工作流——静默覆盖、输入防御与前端偏移

前三轮都在"生成侧"（构建、服务、主题），这轮把镜头对准"输入侧"：用户每天在编辑器里做的事——保存、粘贴图片、新建文章。

### 10.1 修出的真缺陷

| # | 缺陷 | 修复 |
| --- | --- | --- |
| 1 | **保存无冲突检测**：两个窗口（或用户在外部编辑器里改过）先后保存同一篇，后写者静默覆盖前者的全部改动——丢失内容且无任何提示 | `SavePost` 加乐观锁：`GetPost` 返回内容指纹（sha256 前 16 hex），保存时带上；不匹配返回结构化 `code=save-conflict` + 服务器当前版本，前端给出「用我的版本覆盖 / 加载磁盘版本」两个明确选择。空版本 = 强制覆盖（脚本/CI 场景） |
| 2 | **上传同名图片静默覆盖**：粘贴两次 `screenshot.png`，旧图被换成新图——博客里的历史文章悄悄换图且无日志 | 同名自动加序号（`-2`、`-3`…），绝不覆盖 |
| 3 | **上传不校验图片魔数**：dataURL 的 mime 由客户端随意声明，`image/png` 名义下任意二进制（脚本、HTML）都能落进 static/ 并被原样部署上线 | `sniffImage` 校验 PNG/JPEG/GIF/WebP/AVIF/SVG 魔数，不符拒绝落盘 |
| 4 | **上传硬编码 `static` 目录**：config 里的 `build.staticDir` 被无视 | 跟随配置（保留绝对路径支持） |
| 5 | **文件名清理两个坑**：a) `!.&#+` 等 URL 敏感符号未过滤，Markdown 引用断裂；b) 超长名按 rune 数截断——116 个中文字 = 348 字节，越过 Linux 255 字节文件名上限后 Stat 全部报 ENAMETOOLONG，落进"同名文件过多"的错误分支 | 白名单（unicode 字母/数字/`-._`）+ 按**字节**截断到 120 |
| 6 | **编辑器工具栏插入错位 1 字符**：front-matter 后有空行时（默认模板就有！），surround/insertBlock 用"规范化后的 fm 长度"换算 textarea 偏移，而实际偏移差 1——加粗插在错的地方 | 直接对 raw 全文偏移操作（textarea 的 selection 本就是全文索引），顺带修好插入后光标归位 |
| 7 | **富文本模式打字回退**：输入 → `setRaw` → 同步 effect 发现 `mdSource !== raw` → 用**上一次的**预览 HTML 覆盖编辑区，刚打的字消失、光标丢失 | `onRichInput` 转换后立即同步 `mdSource`，打破竞态 |
| 8 | **CreatePost 并发覆盖**：两个窗口同时"新建文章"，同名文件后写者覆盖先写者 | `O_EXCL` 创建 + 序号重试 |
| 9 | **没有自动保存**：只有手动 Ctrl+S，浏览器/窗口崩了没保存的全丢 | 3 秒防抖静默自动保存；冲突时停下等用户裁决 |

### 10.2 设计取舍

- **乐观锁选内容指纹而非 mtime**：mtime 在 git 切分支、恢复备份时会误导；内容 hash 语义就是"你编辑的内容和磁盘上的一样吗"。
- **冲突不做自动合并**：YAML front-matter + Markdown 的行级合并对普通用户是伪功能；两个明确按钮（覆盖 / 放弃本地）比一个"可能错的自动合并"诚实。
- **RPC `code` 字段而非错误字符串前缀匹配**：错误文案会改，结构化码不会。

### 10.3 新增测试（5 个）

| 测试 | 覆盖 |
| --- | --- |
| `TestSavePostConflict` | 版本不匹配拒绝落盘且磁盘内容不变、ConflictError 携带当前版本、空版本强制覆盖、版本匹配成功 |
| `TestUploadMediaNoOverwrite` | 同名两次上传产生不同 URL 且文件都真实存在 |
| `TestUploadMediaSniff` | 假图片（脚本内容）拒绝、GIF/SVG/WebP 合法头放行 |
| `TestUploadMediaSanitizeName` | 空格/控制字符/`!` 清理、200 字符中文名按字节截断、落在 static/ 目录 |
| `TestCreatePostConcurrentSameName` | 并发创建同名文章：两篇都成功且内容互不覆盖 |

测试数 58 → **63**，`go test -race -count=1 ./internal/...` 全绿；端到端实测：旧版本保存返回 `code=save-conflict` + 当前版本，正确版本保存返回新指纹，同名上传产出 `-2` 序号文件，魔数不符被拒。

### 10.4 这轮学到的

- **"偏移错位"类 bug 的根源是同一事实有两份表示**。textarea 的 selection 本来就是全文索引，"拆出 front-matter 再换算"制造了一个多余的坐标系——每次规范化（`\r\n`→`\n`、去空行）都会让两个坐标系错开。直接用原文切片，两个坐标系合一，bug 类消失。
- **静默覆盖是最危险的失败模式**。构建失败会有人看到，覆盖没有声音——所以输入侧的每个写操作（保存、上传、新建）都值得问一句"如果两次会怎样"。

## 十一、第五轮迭代：万篇基准——模板层缓存与三个被规模顶出来的缺陷

前四轮都在"小站点语义正确"这条线上。这轮换一个问法：**把站点放大到 1 万篇，瓶颈到底在哪？** 先测，再改；改动本身又顶出了三个只在规模下才暴露的缺陷。完整数据与下一阶段设计见 [INCREMENTAL_DESIGN.md](INCREMENTAL_DESIGN.md)。

### 11.1 基准先说结论

| 场景 | 改前 | 改后 |
| --- | --- | --- |
| 全量构建（1 万篇 / 11057 文件） | 3.60 s | 3.60 s（指纹计算实测 +0 ms：冷缓存下每页都要渲染，多算几个哈希无感） |
| 二次构建（无改动） | ≈ 3.6 s（= 全量） | **0.39 s** |
| 改一篇正文 | ≈ 3.6 s（= 全量） | 0.90 s |
| 改一篇标题 | ≈ 3.6 s（= 全量） | **0.57 s**（只渲染 9 页） |

全量构建里模板层占 53%（1.96 s / 3.76 s）——这就是"改一个字等三秒"的全部原因：改前无论改几个字，模板层每次都要重跑 1.1 万次。

### 11.2 修出的真缺陷

| # | 缺陷 | 修复 |
| --- | --- | --- |
| 1 | **`b.written` 被两把锁保护**：`write()` 用 `b.mu`，`renderSite` 的"指纹命中"分支用渲染循环的局部 `mu` 直接写同一个 map。万篇规模并发下必崩：`fatal error: concurrent map writes` | 抽出 `markWritten()` 统一走 `b.mu`；`go test -race` 覆盖增量路径 |
| 2 | **站点聚合值未进页面指纹**：首页把 `{{ .Site.Stats.Words }}` 印在页头，改一篇文章后 `page/12` 仍显示旧总字数——缓存给了过期数据 | `statsFingerprint` + `statsExposure`：按布局扫描 `.Stats` 引用，首页/归档带聚合指纹；`base`/`partials` 引用则全站页面都带（宁退化不给错数据） |
| 3 | **prune 早退是假早退**：`rss.xml` 由 afterBuild 写出，判定时不在 `written` 里 → 每次都被判成"目录被外部污染" → 每次仍全量遍历 dist，固定 145 ms | afterBuild 产物记入 `renderCache.Extras`；漂移检查只看顶层条目（≈20 µs 而不是 11 万次 stat） |

第 2、3 条都不是"新写的代码有 bug"，而是**判定所用的数据不完整**。这类问题在单篇站点上永远不出现，只有把规模拉上去才现形。

### 11.3 设计取舍

- **不做符号级依赖分析，改用"输入全哈希"**：维护"某页面依赖哪些文章字段"的边表，必然被主题作者写漏；漏一条就是静默过期。改为把该页实际读到的数据全部折进指纹——多算几个字段只慢一点点。
- **列表指纹顺序敏感**：分页、归档、上下篇都对顺序敏感，用可交换哈希会让"两篇文章调换日期"不触发更新。
- **聚合值按布局判定，不一刀切**：全部页面都带聚合指纹时，"改一篇"会从 20 页退化成 1000+ 页重渲染。
- **先用等价性测试锁住正确性，再谈更激进的增量**：`TestIncrementalEquivalence` 逐字节比对"增量产物 vs 冷启动全量产物"，只跳过 `rss.xml`、构建元数据这类天生带时间戳的文件。

### 11.4 新增测试（3 个）

| 测试 | 覆盖 |
| --- | --- |
| `TestIncrementalEquivalence` | 改正文/标题/标签/日期 + 新增 + 删除后增量构建，与冷启动全量构建逐字节一致（185 个 HTML 全比对） |
| `TestBuildScalePhases` | 1 万篇站点的全量/二次/改一篇/只改标题四组耗时与阶段打点（`-short` 跳过） |
| `BenchmarkBuild10k` | 无改动重建基准，≈480 ms/op |

Go 测试数 62 → **65**，`go test ./...` 与 `go test -race ./internal/build` 全绿。

### 11.5 这轮学到的

- **"优化没生效"往往不是优化写错了，而是判定它的数据不全**。prune 早退的 145 ms 我一开始归咎于 GC（关掉 `GOGC` 后全量构建确实快了 0.85 s），插桩打点才看到它稳定出现在 prune 块内——是 `rss.xml` 让漂移判定永远为真。**先测量，别推理**，这句话在优化阶段比在调试阶段更适用。
- **缓存正确性必须由测试担保，不能由设计文档担保**。这一轮两次抓到"看起来对、其实过期"的页面，都是等价性测试直接指到具体文件的具体一行。没有这条断言，页面级缓存不敢上线。
