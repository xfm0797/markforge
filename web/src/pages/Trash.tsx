import { useCallback, useEffect, useState } from 'react'
import { api, type TrashItem } from '../api'
import { useApp } from '../App'

function formatSize(n: number): string {
  if (n < 1024) return `${n} B`
  return `${(n / 1024).toFixed(1)} KB`
}

export default function Trash() {
  const { toast } = useApp()
  const [items, setItems] = useState<TrashItem[]>([])
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    api.trashList().then(setItems).catch((e) => toast((e as Error).message, 'error'))
  }, [toast])

  useEffect(() => {
    load()
    const h = () => load()
    window.addEventListener('mf-posts-changed', h)
    window.addEventListener('mf-trash-changed', h)
    return () => {
      window.removeEventListener('mf-posts-changed', h)
      window.removeEventListener('mf-trash-changed', h)
    }
  }, [load])

  const restore = async (it: TrashItem) => {
    setBusy(true)
    try {
      const rel = await api.trashRestore(it.id)
      toast(`已恢复到 ${rel}`)
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setBusy(false)
    }
  }

  const purge = async (it: TrashItem) => {
    if (!window.confirm(`彻底删除「${it.title || it.name}」？此操作不可撤销。`)) return
    setBusy(true)
    try {
      await api.trashDelete(it.id)
      toast('已彻底删除')
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setBusy(false)
    }
  }

  const empty = async () => {
    if (!window.confirm(`清空回收站中的 ${items.length} 条记录？此操作不可撤销。`)) return
    setBusy(true)
    try {
      const n = await api.trashEmpty()
      toast(`已清空 ${n} 条记录`)
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex h-full flex-col">
      <header className="flex flex-wrap items-center gap-3 border-b border-ink-800 px-6 py-4">
        <h1 className="text-lg font-semibold tracking-tight">回收站</h1>
        <p className="text-xs text-ink-500">删除的文章会先进入这里，可随时恢复。</p>
        <div className="ml-auto flex items-center gap-2">
          <span className="text-xs text-ink-500">{items.length} 条记录</span>
          <button className="btn-outline !text-xs" disabled={busy || items.length === 0} onClick={empty}>
            清空回收站
          </button>
        </div>
      </header>

      <div className="flex-1 overflow-y-auto px-6 py-4">
        <ul className="grid gap-2 lg:grid-cols-2 xl:grid-cols-3">
          {items.map((it) => (
            <li key={it.id} className="card p-4">
              <h3 className="truncate font-medium text-ink-100">{it.title || it.name}</h3>
              <p className="mt-1 truncate font-mono text-[11px] text-ink-500" title={it.path}>{it.path}</p>
              <div className="mt-2 flex items-center gap-2 text-[11px] text-ink-500">
                <span>{it.deletedAt.replace('T', ' ').slice(0, 19)}</span>
                <span>·</span>
                <span>{formatSize(it.size)}</span>
              </div>
              <div className="mt-3 flex items-center gap-2">
                <button className="btn-outline !py-1 !text-xs" disabled={busy} onClick={() => restore(it)}>
                  恢复
                </button>
                <button className="btn-danger !py-1 !text-xs" disabled={busy} onClick={() => purge(it)}>
                  彻底删除
                </button>
              </div>
            </li>
          ))}
          {items.length === 0 && (
            <li className="col-span-full py-16 text-center text-sm text-ink-500">回收站是空的</li>
          )}
        </ul>
      </div>
    </div>
  )
}
