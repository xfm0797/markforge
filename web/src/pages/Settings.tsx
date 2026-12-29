import { useEffect, useState } from 'react'
import { api, onEvent, type LicenseStatus, type SiteConfig } from '../api'
import { useApp } from '../App'

export default function Settings() {
  const { toast, refreshPreview, routeParams } = useApp()
  const [cfg, setCfg] = useState<SiteConfig | null>(null)
  const [raw, setRaw] = useState('')
  const [tab, setTab] = useState<'form' | 'raw' | 'license'>(() => (routeParams.tab === 'license' ? 'license' : 'form'))
  const [saving, setSaving] = useState(false)
  const [license, setLicense] = useState<LicenseStatus | null>(null)
  const [licenseKey, setLicenseKey] = useState('')
  const [activating, setActivating] = useState(false)
  const [checking, setChecking] = useState(false)

  useEffect(() => {
    // 后台定时校验可能吊销授权，收到事件后立即刷新界面状态
    return onEvent((type, payload) => {
      if (type === 'license.changed') setLicense(payload as LicenseStatus)
    })
  }, [])

  useEffect(() => {
    api.configGet().then(setCfg).catch((e) => toast((e as Error).message, 'error'))
    api.configRawGet().then((r) => setRaw(r.raw)).catch(() => {})
    api.licenseStatus().then(setLicense).catch(() => {})
  }, [toast])

  // 从部署页「前往激活」跳转过来时直接落到授权页签。
  useEffect(() => {
    if (routeParams.tab === 'license') setTab('license')
  }, [routeParams.tab])

  const saveForm = async () => {
    if (!cfg) return
    setSaving(true)
    try {
      await api.configSave(cfg)
      toast('配置已保存，预览将自动重建')
      refreshPreview()
      const r = await api.configRawGet()
      setRaw(r.raw)
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setSaving(false)
    }
  }

  const saveRaw = async () => {
    setSaving(true)
    try {
      await api.configRawSave(raw)
      const c = await api.configGet()
      setCfg(c)
      toast('config.yaml 已保存（GUI 表单已同步）')
      refreshPreview()
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setSaving(false)
    }
  }

  const activate = async () => {
    setActivating(true)
    try {
      const st = await api.licenseActivate(licenseKey.trim())
      setLicense(st)
      setLicenseKey('')
      toast('授权已激活，部署发布已解锁')
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setActivating(false)
    }
  }

  const refreshLicense = async () => {
    setChecking(true)
    try {
      const st = await api.licenseRefresh()
      setLicense(st)
      if (st.revoked) toast('该授权已被吊销，已回落为试用版', 'error')
      else if (st.offline) toast('服务端不可达，暂沿用本地授权状态', 'error')
      else toast('授权校验通过')
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setChecking(false)
    }
  }

  const copyFingerprint = async (fp: string) => {
    try {
      await navigator.clipboard.writeText(fp)
      toast('设备指纹已复制，可发给服务商绑定授权')
    } catch {
      toast('复制失败，请手动选中复制', 'error')
    }
  }

  const deactivate = async () => {
    try {
      await api.licenseDeactivate()
      setLicense(await api.licenseStatus())
      toast('已停用本机授权')
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  if (!cfg) return <div className="p-6 text-sm text-ink-500">加载中…</div>

  const upd = (patch: Partial<SiteConfig>) => setCfg({ ...cfg, ...patch })

  return (
    <div className="h-full overflow-y-auto p-6">
      <div className="flex items-center justify-between">
        <h1 className="text-lg font-semibold tracking-tight">设置</h1>
        <div className="flex items-center gap-1 rounded-lg border border-ink-700 p-0.5">
          {([['form', '表单'], ['raw', 'config.yaml 原文'], ['license', '授权']] as Array<['form' | 'raw' | 'license', string]>).map(([k, label]) => (
            <button
              key={k}
              className={`rounded-md px-3 py-1 text-xs transition ${tab === k ? 'bg-ink-700 text-ink-100' : 'text-ink-400'}`}
              onClick={() => setTab(k)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      <p className="mt-1 text-xs text-ink-500">config.yaml 是唯一事实来源：表单修改会写回文件，手工编辑文件也会同步到表单。</p>

      {tab === 'form' ? (
        <div className="mt-5 max-w-3xl space-y-4">
          <section className="card p-5">
            <h2 className="text-sm font-semibold">站点信息</h2>
            <div className="mt-4 grid gap-3 md:grid-cols-2">
              <Field label="站点标题" value={cfg.site.title as string} onChange={(v) => upd({ site: { ...cfg.site, title: v } })} />
              <Field label="副标题" value={cfg.site.subtitle as string} onChange={(v) => upd({ site: { ...cfg.site, subtitle: v } })} />
              <Field label="站点地址 (baseURL)" value={cfg.site.baseURL as string} onChange={(v) => upd({ site: { ...cfg.site, baseURL: v } })} />
              <Field label="作者" value={cfg.site.author as string} onChange={(v) => upd({ site: { ...cfg.site, author: v } })} />
              <Field label="语言" value={cfg.site.language as string} onChange={(v) => upd({ site: { ...cfg.site, language: v } })} />
              <Field label="页脚文字" value={cfg.site.footer as string} onChange={(v) => upd({ site: { ...cfg.site, footer: v } })} />
              <div className="md:col-span-2">
                <span className="label">站点描述</span>
                <textarea className="input" rows={2} value={cfg.site.description as string} onChange={(e) => upd({ site: { ...cfg.site, description: e.target.value } })} />
              </div>
            </div>
          </section>

          <section className="card p-5">
            <h2 className="text-sm font-semibold">构建</h2>
            <div className="mt-4 grid gap-3 md:grid-cols-2">
              <Field label="文章链接模式 (permalink)" value={cfg.build.permalink} onChange={(v) => upd({ build: { ...cfg.build, permalink: v } })} help="支持 :year/:month/:slug 等" />
              <Field label="每页文章数" type="number" value={String(cfg.build.paginate)} onChange={(v) => upd({ build: { ...cfg.build, paginate: Number(v) || 10 } })} />
              <Field label="输出目录" value={cfg.build.outputDir} onChange={(v) => upd({ build: { ...cfg.build, outputDir: v } })} />
              <Field label="代码高亮风格" value={cfg.build.highlightStyle} onChange={(v) => upd({ build: { ...cfg.build, highlightStyle: v } })} help="github / monokai / dracula…" />
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" className="accent-blue-500" checked={cfg.build.highlight} onChange={(e) => upd({ build: { ...cfg.build, highlight: e.target.checked } })} />
                构建期语法高亮
              </label>
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" className="accent-blue-500" checked={cfg.build.incremental} onChange={(e) => upd({ build: { ...cfg.build, incremental: e.target.checked } })} />
                增量构建
              </label>
            </div>
          </section>

          <section className="card p-5">
            <h2 className="text-sm font-semibold">本地预览</h2>
            <div className="mt-4 grid gap-3 md:grid-cols-3">
              <Field label="端口" type="number" value={String(cfg.server.port)} onChange={(v) => upd({ server: { ...cfg.server, port: Number(v) || 4000 } })} />
              <label className="flex items-center gap-2 text-sm md:mt-6">
                <input type="checkbox" className="accent-blue-500" checked={cfg.server.liveReload} onChange={(e) => upd({ server: { ...cfg.server, liveReload: e.target.checked } })} />
                浏览器热重载
              </label>
              <label className="flex items-center gap-2 text-sm md:mt-6">
                <input type="checkbox" className="accent-blue-500" checked={cfg.server.draftMode} onChange={(e) => upd({ server: { ...cfg.server, draftMode: e.target.checked } })} />
                默认草稿模式
              </label>
            </div>
          </section>

          <section className="card p-5">
            <h2 className="text-sm font-semibold">导航菜单</h2>
            <div className="mt-4 space-y-2">
              {cfg.menus.map((m, i) => (
                <div key={i} className="flex gap-2">
                  <input className="input max-w-40" value={m.name} onChange={(e) => {
                    const menus = [...cfg.menus]; menus[i] = { ...m, name: e.target.value }; upd({ menus })
                  }} />
                  <input className="input flex-1" value={m.url} onChange={(e) => {
                    const menus = [...cfg.menus]; menus[i] = { ...m, url: e.target.value }; upd({ menus })
                  }} />
                  <button className="btn-danger !px-2" onClick={() => upd({ menus: cfg.menus.filter((_, j) => j !== i) })}>×</button>
                </div>
              ))}
              <button className="btn-outline !text-xs" onClick={() => upd({ menus: [...cfg.menus, { name: '新菜单', url: '/', weight: cfg.menus.length + 1 }] })}>
                ＋ 添加菜单项
              </button>
            </div>
          </section>

          <button className="btn-primary" onClick={saveForm} disabled={saving}>
            {saving ? '保存中…' : '保存全部设置'}
          </button>
        </div>
      ) : tab === 'raw' ? (
        <div className="mt-5 max-w-4xl">
          <textarea
            className="input font-mono !text-[12.5px] leading-relaxed"
            rows={26}
            spellCheck={false}
            value={raw}
            onChange={(e) => setRaw(e.target.value)}
          />
          <div className="mt-3 flex items-center gap-2">
            <button className="btn-primary" onClick={saveRaw} disabled={saving}>
              {saving ? '保存中…' : '保存 config.yaml'}
            </button>
            <span className="text-xs text-ink-500">保存前会做完整校验，失败不会写盘。</span>
          </div>
        </div>
      ) : (
        <div className="mt-5 max-w-3xl space-y-4">
          <section className="card p-5">
            <div className="flex items-center justify-between">
              <h2 className="text-sm font-semibold">授权状态</h2>
              <span className={`rounded-md px-2 py-0.5 text-xs font-medium ${
                license?.revoked
                  ? 'bg-red-500/15 text-red-300'
                  : license?.licensed ? 'bg-emerald-500/15 text-emerald-300' : 'bg-amber-500/15 text-amber-300'
              }`}>
                {license?.revoked ? '已吊销' : license?.licensed ? (license.edition || 'pro').toUpperCase() : '试用版'}
              </span>
            </div>
            <p className="mt-2 text-xs text-ink-500">
              {license?.licensed ? '已激活，可部署发布。' : (license?.reason || '尚未激活授权，当前为试用版。')}
            </p>
            {license?.server && (
              <p className="mt-1 flex flex-wrap items-center gap-2 text-xs text-ink-500">
                <span>
                  在线校验：{license.checkedAt ? new Date(license.checkedAt).toLocaleString() : '尚未校验'}
                  {license.offline ? '（服务端不可达，暂沿用本地授权）' : ''}
                </span>
                <button className="btn-outline !px-2 !py-0.5 !text-[11px]" onClick={refreshLicense} disabled={checking}>
                  {checking ? '校验中…' : '立即校验'}
                </button>
              </p>
            )}
            {license && (
              <dl className="mt-4 grid gap-3 text-xs md:grid-cols-2">
                <div>
                  <dt className="text-ink-500">授权给</dt>
                  <dd className="mt-0.5">{license.issuedTo || '—'}</dd>
                </div>
                <div>
                  <dt className="text-ink-500">绑定设备</dt>
                  <dd className="mt-0.5" title={license.machine || ''}>
                    {license.machine ? license.machine.slice(0, 8) + '…' : '未绑定'}
                  </dd>
                </div>
                <div>
                  <dt className="text-ink-500">版本</dt>
                  <dd className="mt-0.5">{license.edition}</dd>
                </div>
                <div>
                  <dt className="text-ink-500">功能</dt>
                  <dd className="mt-0.5">{license.features.length ? license.features.join('、') : '仅本地构建与预览'}</dd>
                </div>
                <div>
                  <dt className="text-ink-500">有效期</dt>
                  <dd className="mt-0.5">
                    {license.expiresAt ? new Date(license.expiresAt).toLocaleDateString() : (license.licensed ? '永久' : '—')}
                  </dd>
                </div>
              </dl>
            )}
            {license?.fingerprint && (
              <div className="mt-4 flex flex-wrap items-center gap-2 text-xs">
                <span className="text-ink-500">本机设备指纹</span>
                <code className="rounded bg-ink-800 px-2 py-0.5 font-mono text-[11px] text-ink-200">{license.fingerprint}</code>
                <button className="btn-outline !px-2 !py-1 !text-[11px]" onClick={() => copyFingerprint(license.fingerprint)}>
                  复制
                </button>
                <span className="text-ink-500">需要绑定设备时，把指纹提供给服务商</span>
              </div>
            )}
          </section>

          <section className="card p-5">
            <h2 className="text-sm font-semibold">{license?.licensed ? '更换授权' : '激活授权'}</h2>
            <textarea
              className="input mt-3 font-mono !text-[12px]"
              rows={4}
              spellCheck={false}
              placeholder="粘贴授权码（以 MF1. 开头）"
              value={licenseKey}
              onChange={(e) => setLicenseKey(e.target.value)}
            />
            <div className="mt-3 flex items-center gap-2">
              <button className="btn-primary" disabled={activating || !licenseKey.trim()} onClick={activate}>
                {activating ? '校验中…' : '激活'}
              </button>
              {license?.licensed && (
                <button className="btn-outline" onClick={deactivate}>停用本机授权</button>
              )}
            </div>
            <p className="mt-2 text-xs text-ink-500">
              授权码在本地用内置公钥验签，激活后无需联网。试用版可本地构建与预览，部署发布需要授权。
            </p>
          </section>
        </div>
      )}
    </div>
  )
}

function Field({ label, value, onChange, type = 'text', help }: {
  label: string; value: string; onChange: (v: string) => void; type?: string; help?: string
}) {
  return (
    <div>
      <span className="label">{label}</span>
      <input className="input" type={type} value={value} onChange={(e) => onChange(e.target.value)} />
      {help && <p className="mt-1 text-[11px] text-ink-500">{help}</p>}
    </div>
  )
}
