import { useEffect, useState } from 'react'
import { api, type SiteConfig, type ImportReport } from '../api'
import { useApp } from '../App'

export default function Settings() {
  const { toast, refreshPreview } = useApp()
  const [cfg, setCfg] = useState<SiteConfig | null>(null)
  const [raw, setRaw] = useState('')
  const [tab, setTab] = useState<'form' | 'raw'>('form')
  const [saving, setSaving] = useState(false)
  const [importSrc, setImportSrc] = useState('')
  const [importKind, setImportKind] = useState('auto')
  const [importing, setImporting] = useState(false)
  const [importReport, setImportReport] = useState<ImportReport | null>(null)

  useEffect(() => {
    api.configGet().then(setCfg).catch((e) => toast((e as Error).message, 'error'))
    api.configRawGet().then((r) => setRaw(r.raw)).catch(() => {})
  }, [toast])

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

  if (!cfg) return <div className="p-6 text-sm text-ink-500">加载中…</div>

  const upd = (patch: Partial<SiteConfig>) => setCfg({ ...cfg, ...patch })

  const runImport = async (dry: boolean) => {
    setImporting(true)
    try {
      const rep = await api.importRun(importSrc.trim(), importKind, dry)
      setImportReport(rep)
      toast(dry ? `预演完成：可导入 ${rep.imported} 篇` : `已导入 ${rep.imported} 篇文章`)
      if (!dry) window.dispatchEvent(new Event('mf-posts-changed'))
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setImporting(false)
    }
  }

  return (
    <div className="h-full overflow-y-auto p-6">
      <div className="flex items-center justify-between">
        <h1 className="text-lg font-semibold tracking-tight">设置</h1>
        <div className="flex items-center gap-1 rounded-lg border border-ink-700 p-0.5">
          {([['form', '表单'], ['raw', 'config.yaml 原文']] as Array<['form' | 'raw', string]>).map(([k, label]) => (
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

          <section className="card p-5">
            <h2 className="text-sm font-semibold">从 Hexo / Hugo 导入</h2>
            <p className="mt-1 text-[11px] text-ink-500">
              把已有站点的 Markdown 与静态资源复制进当前项目。同名文件会跳过，不覆盖现有内容；TOML front-matter 暂不支持。
            </p>
            <div className="mt-4 flex flex-wrap gap-2">
              <input
                className="input min-w-60 flex-1"
                placeholder="源站点目录，如 /Users/me/old-blog"
                value={importSrc}
                onChange={(e) => setImportSrc(e.target.value)}
              />
              <select className="input max-w-32" value={importKind} onChange={(e) => setImportKind(e.target.value)}>
                <option value="auto">自动识别</option>
                <option value="hexo">Hexo</option>
                <option value="hugo">Hugo</option>
              </select>
              <button className="btn-outline" disabled={importing || !importSrc.trim()} onClick={() => void runImport(true)}>
                预演
              </button>
              <button className="btn-primary" disabled={importing || !importSrc.trim()} onClick={() => void runImport(false)}>
                {importing ? '导入中…' : '开始导入'}
              </button>
            </div>
            {importReport && (
              <div className="mt-3 rounded-lg border border-ink-800 p-3 text-xs">
                <p>
                  识别为 {importReport.kind}：导入文章 {importReport.imported}，资源 {importReport.assets}，跳过 {importReport.skipped}
                </p>
                {importReport.warnings.length > 0 && (
                  <ul className="mt-2 space-y-1 text-[11px] text-amber-400">
                    {importReport.warnings.slice(0, 8).map((w, i) => (
                      <li key={i}>• {w}</li>
                    ))}
                    {importReport.warnings.length > 8 && <li>• 其余 {importReport.warnings.length - 8} 条见日志</li>}
                  </ul>
                )}
              </div>
            )}
          </section>

          <button className="btn-primary" onClick={saveForm} disabled={saving}>
            {saving ? '保存中…' : '保存全部设置'}
          </button>
        </div>
      ) : (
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
