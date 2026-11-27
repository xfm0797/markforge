import { useEffect, useState } from 'react'
import { api, type AppInfo, type PostSummary } from '../api'
import { useApp } from '../App'

export default function Dashboard({ runBuild }: { runBuild: () => void }) {
  const { navigate, preview, lastBuild, building, toast, refreshPreview } = useApp()
  const [info, setInfo] = useState<AppInfo | null>(null)
  const [posts, setPosts] = useState<PostSummary[]>([])
  const [busy, setBusy] = useState(false)

  const load = () => {
    api.info().then(setInfo).catch(() => {})
    api.postsList('', true).then(setPosts).catch(() => {})
  }
  useEffect(load, [])

  const stats = info?.stats ?? {}
  const postsCount = Number(stats.posts ?? 0)
  const drafts = Number(stats.drafts ?? 0)
  const words = Number(stats.words ?? 0)
  const theme = String(stats.theme ?? '-')
  const deployTarget = String(stats.deployTarget ?? '-')

  const startPreview = async (draftsMode: boolean) => {
    setBusy(true)
    try {
      await api.serverStart(draftsMode)
      refreshPreview()
      toast(draftsMode ? '预览已启动（草稿模式）' : '预览已启动')
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setBusy(false)
    }
  }

  const stopPreview = async () => {
    setBusy(true)
    try {
      await api.serverStop()
      refreshPreview()
      toast('预览已停止')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="h-full overflow-y-auto p-6 max-lg:p-4">
      <header className="mb-6 flex items-center justify-between">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">概览</h1>
          <p className="mt-0.5 text-xs text-ink-500">{info?.root ?? ''}</p>
        </div>
        <div className="flex items-center gap-2">
          <button className="btn-outline" onClick={() => navigate('projects')}>
            站点管理
          </button>
          <button className="btn-primary" onClick={runBuild} disabled={building}>
            {building ? '构建中…' : '▶ 构建站点'}
          </button>
        </div>
      </header>

      {/* 统计卡片 */}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <StatCard label="文章" value={postsCount} sub={`草稿 ${drafts}`} onClick={() => navigate('posts')} />
        <StatCard label="总字数" value={words.toLocaleString()} sub="全站累计" />
        <StatCard label="当前主题" value={theme} sub="点击更换" onClick={() => navigate('themes')} />
        <StatCard label="部署平台" value={deployTarget} sub="点击配置" onClick={() => navigate('deploy')} />
      </div>

      {/* 预览控制 */}
      <section className="card mt-5 p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold">本地预览</h2>
            <p className="mt-1 text-xs text-ink-400">
              {preview?.running
                ? `运行中 · ${preview.url} · 已热重载 ${preview.reloadCount} 次`
                : '未启动。启动后修改文件会自动增量构建并刷新页面。'}
            </p>
            {preview?.lastError && <p className="mt-1 text-xs text-red-400">{preview.lastError}</p>}
          </div>
          <div className="flex gap-2">
            {preview?.running ? (
              <>
                <a className="btn-outline" href={preview.url} target="_blank" rel="noreferrer">
                  ↗ 在浏览器打开
                </a>
                <button className="btn-ghost" onClick={() => startPreview(true)} disabled={busy}>
                  切换草稿模式
                </button>
                <button className="btn-danger" onClick={stopPreview} disabled={busy}>
                  停止
                </button>
              </>
            ) : (
              <>
                <button className="btn-primary" onClick={() => startPreview(false)} disabled={busy}>
                  启动预览
                </button>
                <button className="btn-outline" onClick={() => startPreview(true)} disabled={busy}>
                  草稿模式
                </button>
              </>
            )}
          </div>
        </div>
      </section>

      {/* 最近文章 + 上次构建 */}
      <div className="mt-5 grid gap-4 lg:grid-cols-3">
        <section className="card p-5 lg:col-span-2">
          <div className="mb-3 flex items-center justify-between">
            <h2 className="text-sm font-semibold">最近文章</h2>
            <button className="text-xs text-blue-400 hover:text-blue-300" onClick={() => navigate('posts')}>
              查看全部 →
            </button>
          </div>
          <ul className="space-y-1">
            {posts.slice(0, 6).map((p) => (
              <li key={p.sourcePath}>
                <button
                  className="flex w-full items-center justify-between rounded-lg px-3 py-2 text-left text-sm hover:bg-ink-800"
                  onClick={() => navigate('editor', { path: p.sourcePath })}
                >
                  <span className="flex items-center gap-2 truncate">
                    {p.title}
                    {p.draft && <span className="badge bg-amber-500/15 text-amber-400">草稿</span>}
                  </span>
                  <span className="text-xs text-ink-500">{p.date}</span>
                </button>
              </li>
            ))}
            {posts.length === 0 && <li className="px-3 py-6 text-center text-sm text-ink-500">还没有文章</li>}
          </ul>
        </section>

        <section className="card p-5">
          <h2 className="mb-3 text-sm font-semibold">上次构建</h2>
          {lastBuild ? (
            <dl className="space-y-2 text-sm">
              <Row k="文件数" v={String(lastBuild.files)} />
              <Row k="文章 / 页面" v={`${lastBuild.posts} / ${lastBuild.pages}`} />
              <Row k="缓存命中" v={String(lastBuild.cacheHits)} />
              <Row k="耗时" v={`${lastBuild.duration} ms`} />
              <Row k="输出目录" v={lastBuild.outputDir} />
            </dl>
          ) : (
            <p className="text-sm text-ink-500">还没有构建记录。点击右上角「构建站点」生成静态页面。</p>
          )}
        </section>
      </div>
    </div>
  )
}

function StatCard({ label, value, sub, onClick }: { label: string; value: string | number; sub?: string; onClick?: () => void }) {
  return (
    <button className="card p-4 text-left transition hover:border-ink-600" onClick={onClick}>
      <div className="text-xs text-ink-400">{label}</div>
      <div className="mt-1.5 text-2xl font-semibold tracking-tight">{value}</div>
      {sub && <div className="mt-1 text-[11px] text-ink-500">{sub}</div>}
    </button>
  )
}

function Row({ k, v }: { k: string; v: string }) {
  return (
    <div className="flex items-center justify-between gap-4">
      <dt className="text-ink-400">{k}</dt>
      <dd className="truncate font-mono text-xs text-ink-200">{v}</dd>
    </div>
  )
}
