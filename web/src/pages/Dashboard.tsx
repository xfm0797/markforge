import { useEffect, useState } from 'react'
import { api, type AppInfo, type PostSummary, type SiteAuditResult } from '../api'
import { useApp } from '../App'

export default function Dashboard({ runBuild }: { runBuild: () => void }) {
  const { navigate, preview, lastBuild, building, toast, refreshPreview } = useApp()
  const [info, setInfo] = useState<AppInfo | null>(null)
  const [posts, setPosts] = useState<PostSummary[]>([])
  const [busy, setBusy] = useState(false)
  const [audit, setAudit] = useState<SiteAuditResult | null>(null)
  const [auditBusy, setAuditBusy] = useState(false)

  const load = () => {
    api.info().then(setInfo).catch(() => {})
    api.postsList('', true).then(setPosts).catch(() => {})
  }
  useEffect(load, [])

  const runAudit = async () => {
    setAuditBusy(true)
    try {
      setAudit(await api.siteAudit())
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setAuditBusy(false)
    }
  }
  useEffect(() => { runAudit() }, [])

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
        <button className="btn-primary" onClick={runBuild} disabled={building}>
          {building ? '构建中…' : '▶ 构建站点'}
        </button>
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

      {/* 站点体检 */}
      <section className="card mt-5 p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold">站点体检</h2>
            <p className="mt-1 text-xs text-ink-400">
              检查标题、描述、固定链接、站内链接与图片引用。
              {audit ? ` 上次检查 ${new Date(audit.checkedAt).toLocaleTimeString()}` : ' 正在检查…'}
            </p>
          </div>
          <div className="flex items-center gap-3">
            {audit && <AuditScore score={audit.score} />}
            <button className="btn-outline" onClick={runAudit} disabled={auditBusy}>
              {auditBusy ? '检查中…' : '重新体检'}
            </button>
          </div>
        </div>

        {audit && (
          <>
            <div className="mt-4 grid grid-cols-3 gap-3 max-sm:grid-cols-1">
              <AuditStat label="错误" value={audit.stats.errors} tone="text-red-400" />
              <AuditStat label="警告" value={audit.stats.warnings} tone="text-amber-400" />
              <AuditStat label="提示" value={audit.stats.infos} tone="text-ink-300" />
            </div>
            <ul className="mt-4 space-y-1">
              {audit.issues.slice(0, 6).map((is, i) => (
                <li key={i} className="flex items-start gap-2 rounded-lg px-2 py-1.5 text-xs hover:bg-ink-800/60">
                  <span className={`badge shrink-0 ${issueBadge(is.level)}`}>{issueLabel(is.level)}</span>
                  <span className="min-w-0 flex-1 text-ink-200">{is.message}</span>
                  {is.path && <span className="shrink-0 font-mono text-[11px] text-ink-500">{is.path}</span>}
                </li>
              ))}
              {audit.issues.length === 0 && (
                <li className="px-2 py-2 text-sm text-emerald-400">一切正常，没有发现问题。</li>
              )}
              {audit.issues.length > 6 && (
                <li className="px-2 pt-1 text-[11px] text-ink-500">还有 {audit.issues.length - 6} 条问题…</li>
              )}
            </ul>
          </>
        )}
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

function AuditScore({ score }: { score: number }) {
  const tone = score >= 90
    ? 'border-emerald-500/40 text-emerald-400'
    : score >= 70
      ? 'border-amber-500/40 text-amber-400'
      : 'border-red-500/40 text-red-400'
  return (
    <div className={`flex h-14 w-14 flex-col items-center justify-center rounded-full border-2 ${tone}`} title="站点质量分">
      <span className="text-lg font-semibold leading-none">{score}</span>
      <span className="text-[10px] text-ink-500">分</span>
    </div>
  )
}

function AuditStat({ label, value, tone }: { label: string; value: number; tone: string }) {
  return (
    <div className="rounded-lg border border-ink-800 bg-ink-950/40 px-3 py-2">
      <div className="text-[11px] text-ink-500">{label}</div>
      <div className={`mt-0.5 text-lg font-semibold ${value > 0 ? tone : 'text-ink-400'}`}>{value}</div>
    </div>
  )
}

function issueLabel(level: string): string {
  return level === 'error' ? '错误' : level === 'warning' ? '警告' : '提示'
}

function issueBadge(level: string): string {
  return level === 'error'
    ? 'bg-red-500/15 text-red-400'
    : level === 'warning'
      ? 'bg-amber-500/15 text-amber-400'
      : 'bg-ink-800 text-ink-400'
}
