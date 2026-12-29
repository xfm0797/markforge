// RPC 客户端与事件订阅（桌面 WebView 与浏览器模式共用同一协议）。

let cachedToken: string | null = null

/** 会话 token。
 *
 *  首次从 URL 读取后转存 sessionStorage，并把地址栏里的 token 抹掉：
 *  带凭据的 URL 会留在浏览历史、书签和用户截图里，而页面内任何内容
 *  （例如预览里的 HTML）只要读到它就能调用全部 RPC。
 */
export function token(): string {
  if (cachedToken !== null) return cachedToken
  const m = window.location.search.match(/[?&]token=([^&]+)/)
  if (m) {
    cachedToken = decodeURIComponent(m[1])
    try { sessionStorage.setItem('mf-token', cachedToken) } catch { /* 隐私模式 */ }
    try {
      // 保留 hash，前端路由不依赖 query。
      window.history.replaceState(null, '', window.location.pathname + window.location.hash)
    } catch { /* 忽略 */ }
    return cachedToken
  }
  try {
    cachedToken = sessionStorage.getItem('mf-token') ?? ''
  } catch {
    cachedToken = ''
  }
  return cachedToken
}

export class RPCError extends Error {
  /** 结构化错误码（如 save-conflict），来自响应的 code 字段 */
  code: string
  /** 服务器附带的上下文数据（如冲突时的当前版本） */
  data?: unknown
  constructor(message: string, code = '', data?: unknown) {
    super(message)
    this.code = code
    this.data = data
  }
}

export async function call<T = unknown>(method: string, params?: unknown): Promise<T> {
  const res = await fetch('/api/rpc', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-MF-Token': token(),
    },
    body: JSON.stringify({ method, params: params ?? {} }),
  })
  if (res.status === 401) {
    throw new RPCError('会话已失效，请重新打开应用')
  }
  const body = await res.json()
  if (!body.ok) {
    throw new RPCError(body.error || '未知错误', body.code ?? '', body.data)
  }
  return body.data as T
}

type Listener = (type: string, payload: unknown) => void

let socket: WebSocket | null = null
let reconnectTimer: number | null = null
const listeners = new Set<Listener>()

function connectWS(): void {
  if (socket) return
  const proto = window.location.protocol === 'https:' ? 'wss://' : 'ws://'
  try {
    socket = new WebSocket(proto + window.location.host + '/api/events?token=' + encodeURIComponent(token()))
  } catch {
    scheduleReconnect()
    return
  }
  socket.onmessage = (ev) => {
    try {
      const msg = JSON.parse(ev.data)
      listeners.forEach((l) => l(msg.event, msg.payload))
    } catch { /* ignore */ }
  }
  socket.onclose = () => {
    socket = null
    scheduleReconnect()
  }
  socket.onerror = () => {
    try { socket?.close() } catch { /* ignore */ }
  }
}

function scheduleReconnect(): void {
  if (reconnectTimer != null) return
  reconnectTimer = window.setTimeout(() => {
    reconnectTimer = null
    connectWS()
  }, 2000)
}

export function onEvent(l: Listener): () => void {
  listeners.add(l)
  connectWS()
  return () => listeners.delete(l)
}

// ---------------------------------------------------------------------------
// 类型
// ---------------------------------------------------------------------------

export interface SiteConfig {
  site: Record<string, unknown>
  build: {
    contentDir: string; staticDir: string; outputDir: string
    permalink: string; paginate: number; drafts: boolean; future: boolean
    highlight: boolean; highlightStyle: string; cleanOutput: boolean; incremental: boolean
  }
  server: { host: string; port: number; liveReload: boolean; openBrowser: boolean; draftMode: boolean }
  theme: { name: string; params: Record<string, unknown> }
  plugins: Array<{ name: string; enabled: boolean | null; options: Record<string, unknown> }>
  deploy: {
    target: string
    github: { owner: string; repo: string; branch: string; domain: string }
    cloudflare: { accountId: string; projectName: string; branch: string }
    netlify: { siteId: string }
    vercel: { project: string; teamId: string }
  }
  menus: Array<{ name: string; url: string; weight: number }>
  params: Record<string, unknown>
}

export interface PostSummary {
  sourcePath: string
  title: string
  date: string
  tags: string[]
  categories: string[]
  draft: boolean
  wordCount: number
  kind: string
  cover: string
}

export interface ThemeField {
  key: string; label: string; type: string
  default: unknown; help?: string
  options?: Array<{ label: string; value: string }>
}

export interface ThemeInfo {
  name: string; displayName: string; version: string
  author: string; description: string; license: string
  config: ThemeField[]
  builtin: boolean
  assetList: string[]
}

export interface PluginOption {
  key: string; label: string; type: string; default: unknown; help?: string
}

export interface PluginInfo {
  name: string; displayName: string; version: string
  description: string; author: string; builtin: boolean
  enabled: boolean
  options: PluginOption[]
  values: Record<string, unknown>
  command?: string[]
}

export interface DeployField {
  key: string; label: string; type: string; required: boolean; help?: string
}

export interface DeployTarget {
  name: string; label: string; description: string
  fields: DeployField[]
  values: Record<string, unknown>
  tokenSet: boolean
  tokenMasked: string
  active: boolean
}

export interface BuildResult {
  posts: number; pages: number; files: number
  duration: number; cacheHits: number
  warnings: string[]; outputDir: string; themeName: string
  finishedAt: string
}

export interface ServerStatus {
  running: boolean; url: string; port: number; drafts: boolean
  lastBuild: BuildResult | null; lastError: string
  startedAt: string; reloadCount: number
}

export interface AppInfo {
  root: string; version: string
  stats: Record<string, unknown>
  logs: string[]
}

export interface LicenseStatus {
  licensed: boolean
  trial: boolean
  edition: string
  features: string[]
  issuedTo: string
  issuedAt: string | null
  expiresAt: string | null
  reason: string
  /** 本机设备指纹（32 位十六进制），用于绑定授权 */
  fingerprint: string
  /** 授权绑定的设备指纹；为空表示未绑定 */
  machine?: string
  /** 服务端已吊销 */
  revoked: boolean
  /** 授权服务端地址 */
  server?: string
  /** 最近一次在线校验时间 */
  checkedAt: string | null
  /** 最近一次在线校验失败（网络不可用） */
  offline: boolean
}

// ---------------------------------------------------------------------------
// API 封装
// ---------------------------------------------------------------------------

export const api = {
  info: () => call<AppInfo>('app.info'),
  logs: () => call<string[]>('app.logs'),

  configGet: () => call<SiteConfig>('config.get'),
  configSave: (config: SiteConfig) => call('config.save', { config }),
  configRawGet: () => call<{ raw: string }>('config.raw.get'),
  configRawSave: (raw: string) => call('config.raw.save', { raw }),

  postsList: (query = '', drafts = true) => call<PostSummary[]>('posts.list', { query, drafts }),
  postsGet: (path: string) => call<{ path: string; raw: string; version: string }>('posts.get', { path }),
  postsCreate: (title: string, kind: string, draft: boolean) =>
    call<{ path: string }>('posts.create', { title, kind, draft }),
  /** version 是打开文章时的指纹（乐观锁）；传空字符串表示强制覆盖。返回落盘后的新版本指纹 */
  postsSave: (path: string, raw: string, version: string) =>
    call<string>('posts.save', { path, raw, version }),
  postsDelete: (path: string) => call('posts.delete', { path }),

  uploadMedia: (dataURL: string, filename: string) =>
    call<{ url: string }>('media.upload', { dataURL, filename }),
  renderPreview: (raw: string) =>
    call<{ html: string; themeName: string; math: boolean }>('preview.render', { raw }),
  themeAssetURL: (rel: string) => '/api/theme/' + rel + '?token=' + encodeURIComponent(token()),

  buildRun: () => call<BuildResult>('build.run'),
  serverStart: (drafts: boolean) => call<ServerStatus>('server.start', { drafts }),
  serverStop: () => call('server.stop'),
  serverStatus: () => call<ServerStatus | null>('server.status'),

  themesList: () => call<ThemeInfo[]>('themes.list'),
  themesApply: (name: string) => call('themes.apply', { name }),
  themesInstall: (source: string, name: string) => call('themes.install', { source, name }),
  themeParamsGet: () => call<Record<string, unknown>>('themes.params.get'),
  themeParamsSave: (params: Record<string, unknown>) => call('themes.params.save', { params }),

  pluginsList: () => call<PluginInfo[]>('plugins.list'),
  pluginsToggle: (name: string, enabled: boolean) => call('plugins.toggle', { name, enabled }),
  pluginsSaveOptions: (name: string, options: Record<string, unknown>) =>
    call('plugins.options.save', { name, options }),

  deployTargets: () => call<DeployTarget[]>('deploy.targets'),
  deploySaveConfig: (target: string, values: Record<string, unknown>) =>
    call('deploy.config.save', { target, values }),
  deployAuthSet: (target: string, token: string) => call('deploy.auth.set', { target, token }),
  deployAuthRemove: (target: string) => call('deploy.auth.remove', { target }),
  deployRun: (target: string) => call<{ url: string; duration: number; logs: string[] }>('deploy.run', { target }),

  licenseStatus: () => call<LicenseStatus>('license.status'),
  licenseActivate: (key: string) => call<LicenseStatus>('license.activate', { key }),
  licenseDeactivate: () => call<LicenseStatus | null>('license.deactivate'),
  /** 立即向授权服务端确认吊销状态 */
  licenseRefresh: () => call<LicenseStatus>('license.refresh'),
}
