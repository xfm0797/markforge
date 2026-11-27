import { useEffect, useState, type FormEvent } from 'react'
import { api, type ProjectsInfo, type SiteTemplateInfo, type ThemeInfo } from '../api'
import { useApp } from '../App'

export default function Projects() {
  const { toast } = useApp()
  const [info, setInfo] = useState<ProjectsInfo | null>(null)
  const [themes, setThemes] = useState<ThemeInfo[]>([])
  const [siteTemplates, setSiteTemplates] = useState<SiteTemplateInfo[]>([])
  const [busy, setBusy] = useState('')

  const [openPath, setOpenPath] = useState('')
  const [newPath, setNewPath] = useState('')
  const [newTitle, setNewTitle] = useState('')
  const [newTheme, setNewTheme] = useState('paper')
  const [newTemplate, setNewTemplate] = useState('blog')

  useEffect(() => {
    api.projectsList().then(setInfo).catch((e) => toast((e as Error).message, 'error'))
    api.projectsTemplates()
      .then((list) => {
        setSiteTemplates(list)
        setNewTemplate((cur) => (list.some((t) => t.name === cur) ? cur : list[0]?.name ?? cur))
      })
      .catch(() => {})
    api.themesList()
      .then((list) => {
        setThemes(list)
        setNewTheme((cur) => (list.some((t) => t.name === cur) ? cur : list[0]?.name ?? 'paper'))
      })
      .catch(() => {})
  }, [toast])

  // 切换站点模板时，主题跟随模板默认值（用户仍可再手动改）
  useEffect(() => {
    const tpl = siteTemplates.find((t) => t.name === newTemplate)
    if (tpl?.theme && themes.some((t) => t.name === tpl.theme)) setNewTheme(tpl.theme)
  }, [newTemplate, siteTemplates, themes])

  const selectedTemplate = siteTemplates.find((t) => t.name === newTemplate)

  const reload = () => window.location.reload()

  const openSite = async (root: string) => {
    if (!root.trim() || busy) return
    setBusy('open')
    try {
      await api.projectsOpen(root.trim())
      reload()
    } catch (e) {
      toast((e as Error).message, 'error')
      setBusy('')
    }
  }

  const createSite = async (ev: FormEvent) => {
    ev.preventDefault()
    if (!newPath.trim() || busy) return
    setBusy('create')
    try {
      await api.projectsCreate(newPath.trim(), newTitle.trim(), newTheme, newTemplate)
      reload()
    } catch (e) {
      toast((e as Error).message, 'error')
      setBusy('')
    }
  }

  if (!info) return <div className="p-6 text-sm text-ink-500">加载中…</div>

  return (
    <div className="h-full overflow-y-auto p-6">
      <header>
        <h1 className="text-lg font-semibold tracking-tight">站点管理</h1>
        <p className="mt-1 text-xs text-ink-500">新建、打开或切换站点。切换后当前页面会自动重新加载。</p>
      </header>

      {/* 当前站点 */}
      <section className="card mt-5 p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <h2 className="text-sm font-semibold">{info.current.title}</h2>
              <span className="badge bg-blue-500/15 text-blue-300">当前站点</span>
            </div>
            <p className="mt-1 break-all font-mono text-xs text-ink-500">{info.current.root}</p>
          </div>
        </div>
      </section>

      <div className="mt-5 grid gap-4 lg:grid-cols-2">
        {/* 最近站点 */}
        <section className="card p-5">
          <h2 className="text-sm font-semibold">最近打开的站点</h2>
          <ul className="mt-3 space-y-1">
            {info.recents.map((e) => (
              <li key={e.root}>
                <div
                  className={`flex items-center justify-between gap-3 rounded-lg px-3 py-2 ${
                    e.current ? 'bg-ink-800/60' : 'hover:bg-ink-800'
                  }`}
                >
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <span className="truncate text-sm">{e.title}</span>
                      {e.current && <span className="badge bg-blue-500/15 text-blue-300">当前</span>}
                      {!e.exists && <span className="badge bg-amber-500/15 text-amber-400">目录缺失</span>}
                    </div>
                    <p className="mt-0.5 truncate font-mono text-[11px] text-ink-500">{e.root}</p>
                  </div>
                  <button
                    className="btn-ghost !text-xs"
                    disabled={e.current || !e.exists || !!busy}
                    onClick={() => openSite(e.root)}
                  >
                    {e.current ? '已打开' : '打开'}
                  </button>
                </div>
              </li>
            ))}
            {info.recents.length <= 1 && (
              <li className="px-3 py-4 text-center text-xs text-ink-500">还没有其他站点记录</li>
            )}
          </ul>

          <div className="mt-4 border-t border-ink-800 pt-4">
            <span className="label">打开其他目录</span>
            <form
              className="flex gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                openSite(openPath)
              }}
            >
              <input
                className="input"
                value={openPath}
                placeholder="/path/to/site 或 D:\\sites\\blog"
                onChange={(e) => setOpenPath(e.target.value)}
              />
              <button className="btn-outline" type="submit" disabled={!openPath.trim() || !!busy}>
                打开
              </button>
            </form>
            <p className="mt-1 text-[11px] text-ink-500">目录下需包含 config.yaml（CLI `markforge init` 创建的站点同样可用）。</p>
          </div>
        </section>

        {/* 新建站点 */}
        <section className="card p-5">
          <h2 className="text-sm font-semibold">新建站点</h2>
          <form className="mt-3 space-y-3" onSubmit={createSite}>
            <div>
              <span className="label">站点目录</span>
              <input
                className="input"
                value={newPath}
                placeholder="/path/to/new-site"
                onChange={(e) => setNewPath(e.target.value)}
              />
            </div>
            <div>
              <span className="label">站点标题</span>
              <input
                className="input"
                value={newTitle}
                placeholder="我的新站点"
                onChange={(e) => setNewTitle(e.target.value)}
              />
            </div>
            <div>
              <span className="label">站点模板</span>
              <select className="input" value={newTemplate} onChange={(e) => setNewTemplate(e.target.value)}>
                {siteTemplates.map((t) => (
                  <option key={t.name} value={t.name}>{t.label}</option>
                ))}
              </select>
              {selectedTemplate?.description && (
                <p className="mt-1 text-[11px] text-ink-500">{selectedTemplate.description}</p>
              )}
            </div>
            <div>
              <span className="label">初始主题</span>
              <select className="input" value={newTheme} onChange={(e) => setNewTheme(e.target.value)}>
                {themes.map((t) => (
                  <option key={t.name} value={t.name}>
                    {t.displayName || t.name}
                    {t.builtin ? '（内置）' : '（项目内）'}
                  </option>
                ))}
              </select>
            </div>
            <p className="text-[11px] text-ink-500">
              将生成 config.yaml、示例文章与一份可编辑的主题副本，创建成功后立即切换过去。
            </p>
            <button className="btn-primary" type="submit" disabled={!newPath.trim() || !!busy}>
              {busy === 'create' ? '创建中…' : '创建并切换'}
            </button>
          </form>
        </section>
      </div>
    </div>
  )
}
