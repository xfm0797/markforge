import { useCallback, useEffect, useState } from 'react'
import { api, type ThemeFile, type ThemeField, type ThemeInfo } from '../api'
import { useApp } from '../App'

export default function Themes() {
  const { toast } = useApp()
  const [themes, setThemes] = useState<ThemeInfo[]>([])
  const [current, setCurrent] = useState('')
  const [params, setParams] = useState<Record<string, unknown>>({})
  const [saving, setSaving] = useState(false)

  // 布局编辑：当前主题的可编辑文件与编辑状态
  const [files, setFiles] = useState<ThemeFile[]>([])
  const [activeFile, setActiveFile] = useState('')
  const [fileContent, setFileContent] = useState('')
  const [fileReadOnly, setFileReadOnly] = useState(false)
  const [fileDirty, setFileDirty] = useState(false)
  const [fileSaving, setFileSaving] = useState(false)
  const [fileError, setFileError] = useState('')

  const openFile = useCallback(async (theme: string, path: string) => {
    try {
      const res = await api.themeFileGet(theme, path)
      setActiveFile(path)
      setFileContent(res.content)
      setFileReadOnly(res.readOnly)
      setFileDirty(false)
      setFileError('')
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }, [toast])

  useEffect(() => {
    api.themesList().then(setThemes).catch((e) => toast((e as Error).message, 'error'))
    Promise.all([api.configGet(), api.themeParamsGet()])
      .then(([cfg, p]) => {
        setCurrent(cfg.theme.name)
        setParams(p)
      })
      .catch(() => {})
  }, [toast])

  // 当前主题变化时加载可编辑文件列表
  useEffect(() => {
    if (!current) return
    api.themesFiles(current)
      .then((list) => {
        setFiles(list)
        const first = list.find((f) => f.path === 'layouts/index.html') ?? list[0]
        if (first) void openFile(current, first.path)
      })
      .catch(() => {})
  }, [current, openFile])

  const apply = async (name: string) => {
    try {
      await api.themesApply(name)
      setCurrent(name)
      const p = await api.themeParamsGet()
      setParams(p)
      toast(`已切换主题：${name}`)
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  const saveParams = async () => {
    setSaving(true)
    try {
      await api.themeParamsSave(params)
      toast('主题参数已保存，预览会自动重建')
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setSaving(false)
    }
  }

  const saveFile = async () => {
    if (!current || !activeFile) return
    setFileSaving(true)
    setFileError('')
    try {
      await api.themeFileSave(current, activeFile, fileContent)
      setFileDirty(false)
      setFiles(await api.themesFiles(current))
      toast('模板已保存，重新构建后生效')
    } catch (e) {
      // 校验失败不写盘，错误显示在编辑器下方
      setFileError((e as Error).message)
    } finally {
      setFileSaving(false)
    }
  }

  // 内置主题只读：复制一份到项目目录并切换过去，随后即可编辑
  const copyAndEdit = async () => {
    const source = themes.find((t) => t.name === current)
    if (!source) return
    const name = window.prompt(
      `把「${source.displayName}」复制为项目内的可编辑主题，输入目录名（小写字母、数字、- 或 _）`,
      `${source.name}-copy`,
    )
    if (!name) return
    try {
      await api.themesInstall(source.name, name)
      await api.themesApply(name)
      setCurrent(name)
      setThemes(await api.themesList())
      toast(`已复制并切换到主题 ${name}，现在可以编辑布局`)
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  // 复制主题：内置主题在二进制里改不了，定制路径应该是"复制一份再改"，
  // 这样升级不会覆盖用户改动。
  const copyTheme = async (t: ThemeInfo) => {
    const name = window.prompt(
      `把「${t.displayName}」复制为项目内的可编辑主题，输入目录名（小写字母、数字、- 或 _）`,
      `${t.name}-copy`,
    )
    if (!name) return
    try {
      await api.themesInstall(t.name, name)
      const list = await api.themesList()
      setThemes(list)
      toast(`已创建主题 ${name}，可在 themes/${name} 中编辑`)
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  const currentTheme = themes.find((t) => t.name === current)

  return (
    <div className="h-full overflow-y-auto p-6">
      <h1 className="text-lg font-semibold tracking-tight">主题</h1>
      <p className="mt-1 text-xs text-ink-500">
        主题即模板文件夹（layouts + assets + theme.yaml）。切换主题后构建产物立即生效。
      </p>

      <div className="mt-5 grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {themes.map((t) => (
          <div key={t.name} className={`card p-5 transition ${t.name === current ? 'border-blue-600/60 ring-1 ring-blue-600/40' : 'hover:border-ink-600'}`}>
            <div className="flex items-start justify-between">
              <div>
                <h3 className="font-medium">{t.displayName}</h3>
                <p className="mt-0.5 text-xs text-ink-500">
                  {t.name} · v{t.version} · {t.author}
                  {t.builtin && <span className="badge ml-1.5 bg-ink-800 text-ink-400">内置</span>}
                </p>
              </div>
              {t.name === current ? (
                <span className="badge bg-blue-600/20 text-blue-400">使用中</span>
              ) : (
                <button className="btn-outline !py-1 !text-xs" onClick={() => apply(t.name)}>应用</button>
              )}
            </div>
            <p className="mt-2 text-xs leading-relaxed text-ink-400">{t.description}</p>
            <div className="mt-3 flex items-center justify-between">
              <p className="text-[11px] text-ink-500">
                {t.config?.length ?? 0} 个配置项 · {t.assetList?.length ?? 0} 个静态资源
              </p>
              <button className="btn-outline !py-1 !text-xs" onClick={() => copyTheme(t)} title="复制到项目的 themes/ 目录以便修改">
                复制并编辑
              </button>
            </div>
          </div>
        ))}
        {themes.length === 0 && (
          <div className="card col-span-full p-10 text-center text-sm text-ink-500">
            没有可用主题。将主题放入项目 themes/ 目录后刷新。
          </div>
        )}
      </div>

      {currentTheme && currentTheme.config && currentTheme.config.length > 0 && (
        <section className="card mt-6 max-w-2xl p-5">
          <h2 className="text-sm font-semibold">「{currentTheme.displayName}」配置</h2>
          <p className="mt-1 text-xs text-ink-500">配置项由主题的 theme.yaml 声明，保存后写入 config.yaml 并自动重建预览。</p>
          <div className="mt-4 space-y-4">
            {currentTheme.config.map((f) => (
              <FieldEditor key={f.key} field={f} value={params[f.key]} onChange={(v) => setParams({ ...params, [f.key]: v })} />
            ))}
          </div>
          <button className="btn-primary mt-5" onClick={saveParams} disabled={saving}>
            {saving ? '保存中…' : '保存配置'}
          </button>
        </section>
      )}
      {currentTheme && (
        <section className="card mt-6 p-5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="text-sm font-semibold">布局编辑</h2>
              <p className="mt-1 text-xs text-ink-500">
                直接编辑「{currentTheme.displayName}」的 theme.yaml 与 layouts/*.html。保存前会校验模板语法，失败不会写盘。
              </p>
            </div>
            {fileReadOnly && (
              <button className="btn-outline !text-xs" onClick={copyAndEdit}>复制为可编辑主题</button>
            )}
          </div>
          <div className="mt-4 grid gap-4 lg:grid-cols-[220px,1fr]">
            <ul className="max-h-96 space-y-0.5 overflow-y-auto rounded-lg border border-ink-800 p-1">
              {files.map((f) => (
                <li key={f.path}>
                  <button
                    className={`w-full truncate rounded-md px-2.5 py-1.5 text-left font-mono text-[12px] transition ${
                      activeFile === f.path ? 'bg-ink-700 text-ink-100' : 'text-ink-400 hover:bg-ink-800 hover:text-ink-200'
                    }`}
                    onClick={() => void openFile(current, f.path)}
                    title={f.path}
                  >
                    {f.path}
                  </button>
                </li>
              ))}
              {files.length === 0 && <li className="px-2.5 py-2 text-xs text-ink-500">没有可编辑文件</li>}
            </ul>
            <div className="min-w-0">
              {activeFile ? (
                <>
                  <div className="flex items-center justify-between pb-2 text-[11px] text-ink-500">
                    <span className="font-mono">{activeFile}</span>
                    <span>{fileReadOnly ? '内置主题只读' : fileDirty ? '未保存' : '已保存'}</span>
                  </div>
                  <textarea
                    className="input w-full font-mono !text-[12.5px] leading-relaxed"
                    rows={18}
                    spellCheck={false}
                    readOnly={fileReadOnly}
                    value={fileContent}
                    onChange={(e) => {
                      setFileContent(e.target.value)
                      setFileDirty(true)
                      setFileError('')
                    }}
                  />
                  {fileError && <p className="mt-2 text-xs text-red-400">✗ {fileError}</p>}
                  {!fileReadOnly && (
                    <div className="mt-3 flex flex-wrap items-center gap-2">
                      <button className="btn-primary" disabled={!fileDirty || fileSaving} onClick={saveFile}>
                        {fileSaving ? '校验并保存…' : '保存文件'}
                      </button>
                      <span className="text-[11px] text-ink-500">旧版本会备份到 .markforge/theme-history</span>
                    </div>
                  )}
                  {fileReadOnly && (
                    <p className="mt-2 text-[11px] text-ink-500">内置主题在二进制里，先复制为项目主题才能修改。</p>
                  )}
                </>
              ) : (
                <p className="text-xs text-ink-500">选择左侧文件开始编辑</p>
              )}
            </div>
          </div>
        </section>
      )}
    </div>
  )
}

function FieldEditor({ field, value, onChange }: { field: ThemeField; value: unknown; onChange: (v: unknown) => void }) {
  switch (field.type) {
    case 'bool':
      return (
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            className="accent-blue-500"
            checked={value !== false}
            onChange={(e) => onChange(e.target.checked)}
          />
          <span className="text-sm">{field.label}</span>
          {field.help && <HelpText text={field.help} />}
        </label>
      )
    case 'select':
      return (
        <div>
          <span className="label">{field.label}</span>
          <select className="input" value={String(value ?? '')} onChange={(e) => onChange(e.target.value)}>
            {field.options?.map((o) => (
              <option key={o.value} value={o.value}>{o.label}</option>
            ))}
          </select>
          {field.help && <HelpText text={field.help} />}
        </div>
      )
    case 'color':
      return (
        <div>
          <span className="label">{field.label}</span>
          <div className="flex items-center gap-2">
            <input
              type="color"
              className="h-9 w-12 cursor-pointer rounded border border-ink-700 bg-ink-900"
              value={String(value ?? '#2563eb')}
              onChange={(e) => onChange(e.target.value)}
            />
            <input className="input max-w-40" value={String(value ?? '')} onChange={(e) => onChange(e.target.value)} />
          </div>
          {field.help && <HelpText text={field.help} />}
        </div>
      )
    case 'textarea':
      return (
        <div>
          <span className="label">{field.label}</span>
          <textarea className="input" rows={3} value={String(value ?? '')} onChange={(e) => onChange(e.target.value)} />
          {field.help && <HelpText text={field.help} />}
        </div>
      )
    default:
      return (
        <div>
          <span className="label">{field.label}</span>
          <input className="input" value={String(value ?? '')} onChange={(e) => onChange(e.target.value)} />
          {field.help && <HelpText text={field.help} />}
        </div>
      )
  }
}

function HelpText({ text }: { text: string }) {
  return <span className="ml-2 text-[11px] text-ink-500">{text}</span>
}
