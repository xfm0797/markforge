import { useEffect, useState } from 'react'
import { api, type PluginInfo, type PluginOption } from '../api'
import { useApp } from '../App'

export default function Plugins() {
  const { toast } = useApp()
  const [plugins, setPlugins] = useState<PluginInfo[]>([])
  const [editing, setEditing] = useState<string | null>(null)
  const [values, setValues] = useState<Record<string, Record<string, unknown>>>({})
  const [dirty, setDirty] = useState(false)

  const load = () => {
    api.pluginsList().then((list) => {
      setPlugins(list)
      const v: Record<string, Record<string, unknown>> = {}
      list.forEach((p) => { v[p.name] = { ...p.values } })
      setValues(v)
    }).catch((e) => toast((e as Error).message, 'error'))
  }
  useEffect(load, [toast])

  const toggle = async (p: PluginInfo) => {
    try {
      await api.pluginsToggle(p.name, !p.enabled)
      toast(`${p.displayName} 已${!p.enabled ? '启用' : '禁用'}`)
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  const saveOptions = async (name: string) => {
    try {
      await api.pluginsSaveOptions(name, values[name] ?? {})
      toast('插件配置已保存')
      setEditing(null)
      setDirty(false)
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  return (
    <div className="h-full overflow-y-auto p-6">
      <h1 className="text-lg font-semibold tracking-tight">插件</h1>
      <p className="mt-1 text-xs text-ink-500">
        内置插件以 Go 实现、随二进制分发；第三方插件放在项目 plugins/ 目录（plugin.yaml + 命令行进程，语言不限）。
      </p>

      <ul className="mt-5 space-y-2 max-w-3xl">
        {plugins.map((p) => (
          <li key={p.name} className="card p-4">
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0">
                <div className="flex items-center gap-2">
                  <h3 className="font-medium">{p.displayName}</h3>
                  <span className="text-[11px] text-ink-500">v{p.version}</span>
                  {p.builtin
                    ? <span className="badge bg-ink-800 text-ink-400">内置</span>
                    : <span className="badge bg-violet-500/15 text-violet-400">进程外</span>}
                </div>
                <p className="mt-1 text-xs leading-relaxed text-ink-400">{p.description}</p>
                {!p.builtin && p.command && (
                  <p className="mt-1 font-mono text-[11px] text-ink-500">$ {p.command.join(' ')}</p>
                )}
              </div>
              <div className="flex shrink-0 items-center gap-2">
                {(p.options ?? []).length > 0 && (
                  <button className="btn-ghost !px-2" title="配置" onClick={() => setEditing(editing === p.name ? null : p.name)}>
                    ⚙
                  </button>
                )}
                <Switch on={p.enabled} onClick={() => toggle(p)} />
              </div>
            </div>

            {editing === p.name && (p.options ?? []).length > 0 && (
              <div className="mt-4 border-t border-ink-800 pt-4">
                <div className="grid gap-3 md:grid-cols-2">
                  {(p.options ?? []).map((o) => (
                    <PluginField
                      key={o.key}
                      opt={o}
                      value={values[p.name]?.[o.key]}
                      onChange={(v) => {
                        setValues({ ...values, [p.name]: { ...values[p.name], [o.key]: v } })
                        setDirty(true)
                      }}
                    />
                  ))}
                </div>
                <div className="mt-3 flex gap-2">
                  <button className="btn-primary !py-1.5 !text-xs" onClick={() => saveOptions(p.name)}>保存配置</button>
                  <button className="btn-ghost !py-1.5 !text-xs" onClick={() => setEditing(null)}>收起</button>
                </div>
              </div>
            )}
          </li>
        ))}
        {plugins.length === 0 && <li className="py-10 text-center text-sm text-ink-500">没有已加载的插件</li>}
      </ul>
      {dirty && <p className="mt-3 text-xs text-amber-400">有未保存的配置修改</p>}
    </div>
  )
}

function Switch({ on, onClick }: { on: boolean; onClick: () => void }) {
  return (
    <button
      onClick={onClick}
      className={`relative h-5 w-9 rounded-full transition ${on ? 'bg-blue-600' : 'bg-ink-700'}`}
      title={on ? '点击禁用' : '点击启用'}
    >
      <span className={`absolute top-0.5 h-4 w-4 rounded-full bg-white shadow transition-all ${on ? 'left-[18px]' : 'left-0.5'}`} />
    </button>
  )
}

function PluginField({ opt, value, onChange }: { opt: PluginOption; value: unknown; onChange: (v: unknown) => void }) {
  return (
    <div>
      <span className="label">{opt.label}</span>
      {opt.type === 'bool' ? (
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" className="accent-blue-500" checked={value !== false} onChange={(e) => onChange(e.target.checked)} />
          <span className="text-ink-400">{opt.help ?? '启用'}</span>
        </label>
      ) : opt.type === 'select' ? (
        <input className="input" value={String(value ?? '')} onChange={(e) => onChange(e.target.value)} />
      ) : (
        <input
          className="input"
          type={opt.type === 'number' ? 'number' : 'text'}
          value={String(value ?? '')}
          onChange={(e) => onChange(opt.type === 'number' ? Number(e.target.value) : e.target.value)}
        />
      )}
    </div>
  )
}
