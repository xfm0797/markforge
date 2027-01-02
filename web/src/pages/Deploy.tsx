import { useEffect, useRef, useState } from 'react'
import { api, onEvent, type DeployTarget, type LicenseStatus } from '../api'
import { useApp } from '../App'

export default function Deploy() {
  const { toast, building, navigate } = useApp()
  const [license, setLicense] = useState<LicenseStatus | null>(null)
  const [targets, setTargets] = useState<DeployTarget[]>([])
  const [values, setValues] = useState<Record<string, Record<string, unknown>>>({})
  const [tokens, setTokens] = useState<Record<string, string>>({})
  const [showToken, setShowToken] = useState<Record<string, boolean>>({})
  const [running, setRunning] = useState<string | null>(null)
  const [logs, setLogs] = useState<string[]>([])
  const [lastURL, setLastURL] = useState('')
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
  useEffect(() => {
    api.licenseStatus().then(setLicense).catch(() => {})
  }, [])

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
        toast('部署完成 🎉')
      }
      if (type === 'deploy.error') {
        setRunning(null)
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
    }
  }

  // runBuild 的静默版本：不弹 toast，由 deploy 流程统一提示
  const runBuildSilently = async () => {
    await api.buildRun()
  }

  return (
    <div className="h-full overflow-y-auto p-6">
      <h1 className="text-lg font-semibold tracking-tight">部署</h1>
      <p className="mt-1 text-xs text-ink-500">
        部署 = 生产构建（自动排除草稿）→ 上传平台 → 返回预览链接。Token 保存在系统凭据库，不写入配置文件。
      </p>

      {license && !license.licensed && (
        <div className="mt-4 flex items-center gap-2 rounded-lg border border-amber-800/60 bg-amber-500/10 px-3 py-2 text-xs text-amber-200">
          <span className="font-medium">试用版</span>
          <span className="text-amber-200/80">{license.reason || '尚未激活授权'}。部署发布需要授权码。</span>
          <button className="ml-auto text-blue-300 hover:text-blue-200" onClick={() => navigate('settings', { tab: 'license' })}>
            前往激活 →
          </button>
        </div>
      )}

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
                disabled={running != null || building}
              >
                {running === t.name ? '部署中…' : `部署到 ${t.label}`}
              </button>
              {t.name === 'github' && !t.tokenSet && (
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
    </div>
  )
}
