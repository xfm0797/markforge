import { useEffect, useRef, useState } from 'react'
import { api, onEvent, type DeployTarget, type DeployHistoryEntry, type SiteAuditResult } from '../api'
import { useApp } from '../App'

export default function Deploy() {
  const { toast, building } = useApp()
  const [targets, setTargets] = useState<DeployTarget[]>([])
  const [values, setValues] = useState<Record<string, Record<string, unknown>>>({})
  const [tokens, setTokens] = useState<Record<string, string>>({})
  const [showToken, setShowToken] = useState<Record<string, boolean>>({})
  const [running, setRunning] = useState<string | null>(null)
  const [logs, setLogs] = useState<string[]>([])
  const [lastURL, setLastURL] = useState('')
  const [audit, setAudit] = useState<SiteAuditResult | null>(null)
  const [auditBusy, setAuditBusy] = useState(false)
  const [history, setHistory] = useState<DeployHistoryEntry[]>([])
  const logRef = useRef<HTMLDivElement>(null)

  const load = () => {
    api.deployTargets().then((list) => {
      setTargets(list)
      const v: Record<string, Record<string, unknown>> = {}
      list.forEach((t) => { v[t.name] = { ...t.values } })
      setValues(v)
    }).catch((e) => toast((e as Error).message, 'error'))
  }
  useEffect(load, [toast])

  const refreshAudit = async () => {
    setAuditBusy(true)
    try {
      setAudit(await api.siteAudit())
    } catch {
      // 体检失败不阻塞部署页本身
    } finally {
      setAuditBusy(false)
    }
  }
  const refreshHistory = () => {
    api.deployHistory().then(setHistory).catch(() => {})
  }
  useEffect(() => { refreshAudit(); refreshHistory() }, [])

  useEffect(() => {
    const off = onEvent((type, payload) => {
      if (type === 'deploy.log') {
        const m = payload as { level: string; message: string }
        setLogs((l) => [...l.slice(-300), `[${m.level}] ${m.message}`])
      }
      if (type === 'deploy.done') {
        setRunning(null)
        const r = payload as { url: string }
        setLastURL(r.url)
        refreshHistory()
        toast('部署完成 🎉')
      }
      if (type === 'deploy.error') {
        setRunning(null)
        refreshHistory()
        toast((payload as { error: string }).error, 'error')
      }
    })
    return off
  }, [toast])

  useEffect(() => {
    logRef.current?.scrollTo(0, logRef.current.scrollHeight)
  }, [logs])

  const saveConfig = async (t: DeployTarget) => {
    try {
      await api.deploySaveConfig(t.name, values[t.name] ?? {})
      toast(`${t.label} 配置已保存`)
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  const saveToken = async (t: DeployTarget) => {
    const tok = tokens[t.name]?.trim()
    if (!tok) return
    try {
      await api.deployAuthSet(t.name, tok)
      setTokens({ ...tokens, [t.name]: '' })
      toast('Token 已保存到系统凭据库')
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  const removeToken = async (t: DeployTarget) => {
    try {
      await api.deployAuthRemove(t.name)
      toast('Token 已移除')
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  const deploy = async (t: DeployTarget) => {
    setRunning(t.name)
    setLogs([])
    setLastURL('')
    try {
      await api.deploySaveConfig(t.name, values[t.name] ?? {})
      await runBuildSilently()
      const res = await api.deployRun(t.name)
      setLastURL(res.url)
      toast('部署完成 🎉')
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setRunning(null)
      refreshHistory()
    }
  }

  // runBuild 的静默版本：不弹 toast，由 deploy 流程统一提示
  const runBuildSilently = async () => {
    await api.buildRun()
  }

  const blocked = (audit?.stats.errors ?? 0) > 0
  const targetLabel = (name: string) => targets.find((t) => t.name === name)?.label ?? name

  return (
    <div className="h-full overflow-y-auto p-6">
      <h1 className="text-lg font-semibold tracking-tight">部署</h1>
      <p className="mt-1 text-xs text-ink-500">
        部署 = 生产构建（自动排除草稿）→ 上传平台 → 返回预览链接。Token 保存在系统凭据库，不写入配置文件。
      </p>

      {/* 发布前体检 */}
      <section className="card mt-5 p-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold">发布前体检</h2>
            <p className="mt-1 text-xs text-ink-400">
              {audit
                ? `质量分 ${audit.score} · 错误 ${audit.stats.errors} · 警告 ${audit.stats.warnings} · 检查 ${audit.stats.linksChecked} 个链接 / ${audit.stats.imagesChecked} 张图片`
                : '正在检查站点内容…'}
            </p>
          </div>
          <button className="btn-ghost !text-xs" onClick={refreshAudit} disabled={auditBusy}>
            {auditBusy ? '检查中…' : '重新体检'}
          </button>
        </div>

        {audit && blocked && (
          <div className="mt-3 rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2">
            <p className="text-xs text-red-300">存在 {audit.stats.errors} 个错误，修复后才能部署：</p>
            <ul className="mt-1 space-y-0.5">
              {audit.issues.filter((i) => i.level === 'error').slice(0, 3).map((is, i) => (
                <li key={i} className="truncate text-[11px] text-red-300/80">· {is.message}</li>
              ))}
            </ul>
          </div>
        )}
        {audit && !blocked && audit.issues.length > 0 && (
          <ul className="mt-3 space-y-0.5">
            {audit.issues.slice(0, 3).map((is, i) => (
              <li key={i} className="flex items-center gap-2 text-[11px]">
                <span className={`badge shrink-0 ${is.level === 'warning' ? 'bg-amber-500/15 text-amber-400' : 'bg-ink-800 text-ink-400'}`}>
                  {is.level === 'warning' ? '警告' : '提示'}
                </span>
                <span className="truncate text-ink-300">{is.message}</span>
              </li>
            ))}
            {audit.issues.length > 3 && <li className="text-[11px] text-ink-500">还有 {audit.issues.length - 3} 条…</li>}
          </ul>
        )}
        {audit && audit.issues.length === 0 && (
          <p className="mt-3 text-xs text-emerald-400">体检通过，可以部署。</p>
        )}
      </section>

      <div className="mt-5 grid gap-3 lg:grid-cols-2">
        {targets.map((t) => (
          <div key={t.name} className={`card p-5 ${t.active ? 'border-blue-600/60 ring-1 ring-blue-600/40' : ''}`}>
            <div className="flex items-start justify-between">
              <div>
                <h3 className="font-medium">{t.label}</h3>
                <p className="mt-1 max-w-md text-xs leading-relaxed text-ink-400">{t.description}</p>
              </div>
              {t.active && <span className="badge bg-blue-600/20 text-blue-400">默认</span>}
            </div>

            {/* 参数表单 */}
            <div className="mt-4 grid gap-3 sm:grid-cols-2">
              {t.fields.map((f) => (
                <div key={f.key}>
                  <span className="label">
                    {f.label}{f.required && <span className="text-red-400"> *</span>}
                  </span>
                  <input
                    className="input"
                    value={String(values[t.name]?.[f.key] ?? '')}
                    onChange={(e) => setValues({ ...values, [t.name]: { ...values[t.name], [f.key]: e.target.value } })}
                  />
                  {f.help && <p className="mt-1 text-[11px] text-ink-500">{f.help}</p>}
                </div>
              ))}
            </div>

            {/* Token 授权 */}
            <div className="mt-4 rounded-lg border border-ink-800 bg-ink-950/60 p-3">
              <div className="flex items-center justify-between">
                <span className="text-xs font-medium text-ink-300">访问凭据</span>
                {t.tokenSet
                  ? <span className="badge bg-emerald-500/15 text-emerald-400">已授权 {t.tokenMasked}</span>
                  : <span className="badge bg-ink-800 text-ink-400">未授权</span>}
              </div>
              <div className="mt-2 flex gap-2">
                <input
                  className="input !py-1.5 !text-xs"
                  type={showToken[t.name] ? 'text' : 'password'}
                  placeholder={t.tokenSet ? '输入新 Token 以更换' : `粘贴 ${t.label} 的 API Token`}
                  value={tokens[t.name] ?? ''}
                  onChange={(e) => setTokens({ ...tokens, [t.name]: e.target.value })}
                />
                <button className="btn-ghost !px-2" onClick={() => setShowToken({ ...showToken, [t.name]: !showToken[t.name] })} title="显示/隐藏">
                  👁
                </button>
                <button className="btn-outline !py-1.5 !text-xs" onClick={() => saveToken(t)} disabled={!tokens[t.name]?.trim()}>
                  保存
                </button>
                {t.tokenSet && (
                  <button className="btn-danger !py-1.5 !text-xs" onClick={() => removeToken(t)}>移除</button>
                )}
              </div>
            </div>

            <div className="mt-4 flex items-center gap-2">
              <button className="btn-outline !py-1.5 !text-xs" onClick={() => saveConfig(t)}>保存配置</button>
              <button
                className="btn-primary !py-1.5 !text-xs"
                onClick={() => deploy(t)}
                disabled={running != null || building || blocked}
                title={blocked ? '请先修复发布前体检中的错误' : undefined}
              >
                {running === t.name ? '部署中…' : `部署到 ${t.label}`}
              </button>
              {blocked && <span className="text-[11px] text-red-400">体检未通过</span>}
              {!blocked && t.name === 'github' && !t.tokenSet && (
                <span className="text-[11px] text-ink-500">需要 repo 权限的 Personal Access Token</span>
              )}
            </div>
          </div>
        ))}
      </div>

      {/* 部署日志 */}
      <section className="card mt-5 p-4">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">部署日志</h2>
          {lastURL && (
            <a className="text-xs text-blue-400 hover:text-blue-300" href={lastURL} target="_blank" rel="noreferrer">
              打开站点：{lastURL} ↗
            </a>
          )}
        </div>
        <div ref={logRef} className="mt-3 h-44 overflow-y-auto rounded-lg bg-ink-950 p-3 font-mono text-[12px] leading-relaxed text-ink-300">
          {logs.length === 0
            ? <span className="text-ink-600">暂无日志。点击上方「部署」按钮开始。</span>
            : logs.map((l, i) => (
              <div key={i} className={l.startsWith('[error]') ? 'text-red-400' : l.startsWith('[warn]') ? 'text-amber-400' : ''}>{l}</div>
            ))}
        </div>
      </section>

      {/* 部署历史 */}
      <section className="card mt-5 p-4">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">部署历史</h2>
          <span className="text-[11px] text-ink-500">最近 {history.length} 次</span>
        </div>
        {history.length === 0 ? (
          <p className="mt-3 text-xs text-ink-500">还没有部署记录。完成一次部署后会记录在这里。</p>
        ) : (
          <ul className="mt-2 divide-y divide-ink-800">
            {history.map((h) => (
              <li key={h.id} className="flex flex-wrap items-center gap-3 py-2 text-xs">
                <span className={`badge ${h.success ? 'bg-emerald-500/15 text-emerald-400' : 'bg-red-500/15 text-red-400'}`}>
                  {h.success ? '成功' : '失败'}
                </span>
                <span className="font-medium text-ink-200">{targetLabel(h.target)}</span>
                <span className="text-ink-500">{h.time}</span>
                <span className="text-ink-500">
                  {h.duration >= 1000 ? `${(h.duration / 1000).toFixed(1)} s` : `${h.duration} ms`}
                </span>
                {h.success && h.url ? (
                  <a className="ml-auto text-blue-400 hover:text-blue-300" href={h.url} target="_blank" rel="noreferrer">
                    打开 ↗
                  </a>
                ) : (
                  <span className="ml-auto max-w-[45%] truncate text-red-400/80" title={h.message}>{h.message}</span>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}
