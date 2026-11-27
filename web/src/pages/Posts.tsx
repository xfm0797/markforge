import { useCallback, useEffect, useRef, useState } from 'react'
import { api, type PostSummary, type TrashEntry } from '../api'
import { useApp } from '../App'

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

export default function Posts() {
  const { navigate, toast } = useApp()
  const [tab, setTab] = useState<'posts' | 'trash'>('posts')
  const [posts, setPosts] = useState<PostSummary[]>([])
  const [trash, setTrash] = useState<TrashEntry[]>([])
  const [query, setQuery] = useState('')
  const [showDrafts, setShowDrafts] = useState(true)
  const [creating, setCreating] = useState(false)
  const [newTitle, setNewTitle] = useState('')
  const inputRef = useRef<HTMLInputElement>(null)

  const load = useCallback(() => {
    if (tab === 'trash') {
      api.trashList().then(setTrash).catch((e) => toast((e as Error).message, 'error'))
      return
    }
    api.postsList(query, showDrafts).then(setPosts).catch((e) => toast((e as Error).message, 'error'))
  }, [tab, query, showDrafts, toast])

  useEffect(load, [load])
  useEffect(() => {
    const h = () => load()
    window.addEventListener('mf-posts-changed', h)
    return () => window.removeEventListener('mf-posts-changed', h)
  }, [load])

  const create = async (kind: 'post' | 'page') => {
    if (!newTitle.trim()) return
    setCreating(true)
    try {
      const res = await api.postsCreate(newTitle.trim(), kind, false)
      setNewTitle('')
      navigate('editor', { path: res.path })
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setCreating(false)
    }
  }

  const del = async (p: PostSummary) => {
    if (!window.confirm(`确定删除「${p.title}」？会移入回收站，可随时恢复。`)) return
    try {
      await api.postsDelete(p.sourcePath)
      toast('已移入回收站')
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  const restore = async (t: TrashEntry) => {
    try {
      const rel = await api.trashRestore(t.id)
      toast('已恢复到 ' + rel)
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  const purge = async (t: TrashEntry) => {
    if (!window.confirm(`彻底删除「${t.title}」？此操作不可撤销。`)) return
    try {
      await api.trashPurge(t.id)
      toast('已彻底删除')
      load()
    } catch (e) {
      toast((e as Error).message, 'error')
    }
  }

  return (
    <div className="flex h-full flex-col">
      <header className="flex flex-wrap items-center gap-3 border-b border-ink-800 px-6 py-4">
        <h1 className="text-lg font-semibold tracking-tight">文章</h1>
        <div className="flex items-center gap-1 rounded-lg border border-ink-700 p-0.5">
          {([
            ['posts', '文章'],
            ['trash', '回收站'],
          ] as Array<['posts' | 'trash', string]>).map(([key, label]) => (
            <button
              key={key}
              className={`rounded-md px-2.5 py-1 text-xs transition ${tab === key ? 'bg-ink-700 text-ink-100' : 'text-ink-400 hover:text-ink-200'}`}
              onClick={() => setTab(key)}
            >
              {label}
            </button>
          ))}
        </div>
        {tab === 'posts' && (
          <>
            <div className="relative ml-2 flex-1 max-w-sm">
              <svg className="absolute left-3 top-2.5 h-4 w-4 text-ink-500" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
                <circle cx="11" cy="11" r="7" />
                <path d="M20 20l-3.5-3.5" />
              </svg>
              <input
                className="input pl-9"
                placeholder="搜索标题、正文、标签…"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>
            <label className="flex items-center gap-1.5 text-xs text-ink-400">
              <input type="checkbox" checked={showDrafts} onChange={(e) => setShowDrafts(e.target.checked)} className="accent-blue-500" />
              显示草稿
            </label>
            <button
              className="btn-primary"
              onClick={() => {
                setCreating(!creating)
                setTimeout(() => inputRef.current?.focus(), 50)
              }}
            >
              ＋ 新建文章
            </button>
          </>
        )}
      </header>

      {creating && tab === 'posts' && (
        <div className="border-b border-ink-800 bg-ink-900 px-6 py-3">
          <div className="flex gap-2">
            <input
              ref={inputRef}
              className="input max-w-xs"
              placeholder="文章标题，如：我的第一篇文章"
              value={newTitle}
              onChange={(e) => setNewTitle(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && create('post')}
            />
            <button className="btn-primary" disabled={creating || !newTitle.trim()} onClick={() => create('post')}>
              创建文章
            </button>
            <button className="btn-outline" disabled={creating || !newTitle.trim()} onClick={() => create('page')}>
              创建页面
            </button>
            <button className="btn-ghost" onClick={() => setCreating(false)}>
              取消
            </button>
          </div>
        </div>
      )}

      <div className="flex-1 overflow-y-auto px-6 py-4">
        {tab === 'posts' ? (
          <ul className="grid gap-2 lg:grid-cols-2 xl:grid-cols-3">
            {posts.map((p) => (
              <li key={p.sourcePath} className="card group relative p-4 transition hover:border-ink-600">
                <button className="block w-full text-left" onClick={() => navigate('editor', { path: p.sourcePath })}>
                  <div className="flex items-center gap-2 text-[11px] text-ink-500">
                    <time>{p.date}</time>
                    <span>·</span>
                    <span>{p.wordCount} 字</span>
                    {p.draft && <span className="badge bg-amber-500/15 text-amber-400">草稿</span>}
                    {p.kind === 'page' && <span className="badge bg-violet-500/15 text-violet-400">页面</span>}
                  </div>
                  <h3 className="mt-1.5 font-medium leading-snug text-ink-100 group-hover:text-blue-400">{p.title}</h3>
                  <div className="mt-2 flex flex-wrap gap-1.5">
                    {(p.tags ?? []).map((t) => (
                      <span key={t} className="badge bg-ink-800 text-ink-400">#{t}</span>
                    ))}
                  </div>
                </button>
                <button
                  className="absolute right-3 top-3 hidden rounded-md p-1.5 text-ink-500 hover:bg-red-900/40 hover:text-red-300 group-hover:block"
                  title="删除（移入回收站）"
                  onClick={() => del(p)}
                >
                  <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2">
                    <path d="M4 7h16M9 7V5h6v2M6 7l1 13h10l1-13" />
                  </svg>
                </button>
              </li>
            ))}
            {posts.length === 0 && (
              <li className="col-span-full py-16 text-center text-sm text-ink-500">
                {query ? '没有匹配的文章' : '还没有内容，点击右上角新建'}
              </li>
            )}
          </ul>
        ) : (
          <ul className="grid gap-2 lg:grid-cols-2">
            {trash.map((t) => (
              <li key={t.id} className="card p-4">
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <h3 className="truncate font-medium text-ink-100">{t.title}</h3>
                    <p className="mt-1 truncate text-[11px] text-ink-500">{t.originalPath}</p>
                    <p className="mt-1 text-[11px] text-ink-500">
                      {new Date(t.deletedAt).toLocaleString()} · {formatBytes(t.size)}
                    </p>
                  </div>
                  <div className="flex shrink-0 gap-1.5">
                    <button className="btn-outline" onClick={() => restore(t)}>恢复</button>
                    <button className="btn-ghost !text-red-300" onClick={() => purge(t)}>彻底删除</button>
                  </div>
                </div>
              </li>
            ))}
            {trash.length === 0 && (
              <li className="py-16 text-center text-sm text-ink-500">回收站是空的</li>
            )}
          </ul>
        )}
      </div>
    </div>
  )
}
