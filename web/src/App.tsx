import { createContext, useCallback, useContext, useEffect, useState } from 'react'
import { api, onEvent, type BuildResult, type LicenseStatus, type ServerStatus } from './api'
import Dashboard from './pages/Dashboard'
import Posts from './pages/Posts'
import Editor from './pages/Editor'
import Themes from './pages/Themes'
import Plugins from './pages/Plugins'
import Deploy from './pages/Deploy'
import Settings from './pages/Settings'

export type Route = 'dashboard' | 'posts' | 'editor' | 'themes' | 'plugins' | 'deploy' | 'settings'

// ---- 全局上下文：构建状态 / 预览状态 / 路由 ----

interface AppContextValue {
  navigate: (r: Route, params?: Record<string, string>) => void
  route: Route
  routeParams: Record<string, string>
  preview: ServerStatus | null
  lastBuild: BuildResult | null
  building: boolean
  toast: (msg: string, kind?: 'ok' | 'error') => void
  refreshPreview: () => void
}

const AppContext = createContext<AppContextValue>(null!)
export const useApp = () => useContext(AppContext)

export default function App() {
  const [route, setRoute] = useState<Route>('dashboard')
  const [routeParams, setRouteParams] = useState<Record<string, string>>({})
  const [preview, setPreview] = useState<ServerStatus | null>(null)
  const [lastBuild, setLastBuild] = useState<BuildResult | null>(null)
  const [building, setBuilding] = useState(false)
  const [license, setLicense] = useState<LicenseStatus | null>(null)
  const [toastMsg, setToastMsg] = useState<{ msg: string; kind: 'ok' | 'error' } | null>(null)

  const toast = useCallback((msg: string, kind: 'ok' | 'error' = 'ok') => {
    setToastMsg({ msg, kind })
    window.setTimeout(() => setToastMsg(null), 2600)
  }, [])

  const refreshPreview = useCallback(() => {
    api.serverStatus().then(setPreview).catch(() => setPreview(null))
  }, [])

  useEffect(() => {
    refreshPreview()
    api.licenseStatus().then(setLicense).catch(() => {})
    const off = onEvent((type, payload) => {
      switch (type) {
        case 'server.status':
          setPreview(payload as ServerStatus)
          break
        case 'license.changed':
          setLicense(payload as LicenseStatus)
          break
        case 'build.done':
          setBuilding(false)
          setLastBuild(payload as BuildResult)
          break
        case 'build.error':
          setBuilding(false)
          break
        case 'build.progress':
          setBuilding(true)
          break
        case 'posts.changed':
          window.dispatchEvent(new Event('mf-posts-changed'))
          break
      }
    })
    return off
  }, [refreshPreview])

  // hash 路由：#/editor?path=content/posts/xx.md
  const applyHash = useCallback(() => {
    const h = window.location.hash.replace(/^#\/?/, '')
    const [name, qs] = h.split('?')
    const valid: Route[] = ['dashboard', 'posts', 'editor', 'themes', 'plugins', 'deploy', 'settings']
    if (valid.includes(name as Route)) setRoute(name as Route)
    const params: Record<string, string> = {}
    if (qs) new URLSearchParams(qs).forEach((v, k) => { params[k] = v })
    setRouteParams(params)
  }, [])

  useEffect(() => {
    applyHash()
    window.addEventListener('hashchange', applyHash)
    return () => window.removeEventListener('hashchange', applyHash)
  }, [applyHash])

  const navigate = useCallback((r: Route, params?: Record<string, string>) => {
    const qs = params && Object.keys(params).length > 0 ? '?' + new URLSearchParams(params).toString() : ''
    window.location.hash = '#/' + r + qs
    setRoute(r)
    setRouteParams(params ?? {})
  }, [])

  const runBuild = useCallback(async () => {
    setBuilding(true)
    try {
      const res = await api.buildRun()
      setLastBuild(res)
      toast(`构建完成：${res.files} 个文件，${res.duration}ms`)
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setBuilding(false)
    }
  }, [toast])

  const nav: Array<{ key: Route; label: string; icon: string }> = [
    { key: 'dashboard', label: '概览', icon: 'M3 12l9-8 9 8M5 10v10h14V10' },
    { key: 'posts', label: '文章', icon: 'M4 5h16M4 10h16M4 15h10M4 20h7' },
    { key: 'themes', label: '主题', icon: 'M4 4h16v13H8l-4 4V4z' },
    { key: 'plugins', label: '插件', icon: 'M9 3h6v4h4v6h-4v8H9v-8H5V7h4V3z' },
    { key: 'deploy', label: '部署', icon: 'M12 3v14m0 0l-5-5m5 5l5-5M4 21h16' },
    { key: 'settings', label: '设置', icon: 'M12 8a4 4 0 100 8 4 4 0 000-8zm8 4l2-1-1-3-2 .5a6 6 0 00-2-2L17 4h-3l-.5 2a6 6 0 00-2 .8L9.5 6 8 9l1.5 1.5a6 6 0 000 3L8 15l1.5 3 2-.8c.6.4 1.3.7 2 .8L14 20h3l.5-2a6 6 0 002-2l2 .5 1-3-2-1z' },
  ]

  return (
    <AppContext.Provider value={{ navigate, route, routeParams, preview, lastBuild, building, toast, refreshPreview }}>
      <div className="flex h-screen overflow-hidden">
        {/* 侧栏 */}
        <aside className="flex w-16 flex-col items-center border-r border-ink-800 bg-ink-900 py-4 max-md:w-14">
          <div className="mb-6 flex h-9 w-9 items-center justify-center rounded-xl bg-gradient-to-br from-blue-500 to-violet-600 text-lg font-bold text-white shadow-lg shadow-blue-950" title="MarkForge">
            M
          </div>
          <nav className="flex flex-1 flex-col gap-1">
            {nav.map((n) => (
              <button
                key={n.key}
                onClick={() => navigate(n.key)}
                title={n.label}
                className={`group relative flex h-10 w-10 items-center justify-center rounded-xl transition ${
                  route === n.key ? 'bg-ink-800 text-blue-400' : 'text-ink-400 hover:bg-ink-800/60 hover:text-ink-100'
                }`}
              >
                <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round">
                  <path d={n.icon} />
                </svg>
                <span className="pointer-events-none absolute left-12 hidden whitespace-nowrap rounded-md bg-ink-800 px-2 py-1 text-xs text-ink-200 shadow group-hover:block">
                  {n.label}
                </span>
              </button>
            ))}
          </nav>
          <div className="flex flex-col items-center gap-1.5">
            {license && !license.licensed && (
              <button
                onClick={() => navigate('settings')}
                title={license.reason || '当前为试用版，点击激活'}
                className="rounded-md bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-medium text-amber-300 hover:bg-amber-500/25"
              >
                试用版
              </button>
            )}
            <div className="text-[10px] text-ink-500">v0.1.0</div>
          </div>
        </aside>

        {/* 主区域 */}
        <main className="flex-1 overflow-hidden bg-ink-950">
          {route === 'dashboard' && <Dashboard runBuild={runBuild} />}
          {route === 'posts' && <Posts />}
          {route === 'editor' && <Editor />}
          {route === 'themes' && <Themes />}
          {route === 'plugins' && <Plugins />}
          {route === 'deploy' && <Deploy />}
          {route === 'settings' && <Settings />}
        </main>
      </div>

      {toastMsg && (
        <div className={`toast ${toastMsg.kind === 'error' ? 'border-red-800 text-red-200' : ''}`}>
          {toastMsg.msg}
        </div>
      )}
    </AppContext.Provider>
  )
}
