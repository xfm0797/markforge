import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import TurndownService from 'turndown'
import { api, RPCError } from '../api'
import { sanitizeHTML } from '../sanitize'
import { useApp } from '../App'

type Mode = 'split' | 'edit' | 'preview' | 'rich'

/** 拆分 front-matter 与正文。fm/body 保持原文切片，拼接后与 raw 完全一致，
 *  因此 textarea 的 selectionStart 直接对应 raw 的偏移，不需要再换算。 */
function splitFrontMatter(raw: string): { fm: string; body: string } {
  const m = raw.match(/^\uFEFF?\s*---\r?\n([\s\S]*?)\r?\n---\r?\n?/)
  if (!m) return { fm: '', body: raw }
  return { fm: raw.slice(0, m[0].length), body: raw.slice(m[0].length) }
}

function setDraftFlag(raw: string, draft: boolean): string {
  const { fm, body } = splitFrontMatter(raw)
  if (!fm) {
    return `---\ntitle: 未命名\ndate: ${new Date().toISOString().slice(0, 19).replace('T', ' ')}\ndraft: ${draft}\n---\n\n` + raw
  }
  if (/(^|\n)draft:\s*(true|false)\s*(?=\n|$)/.test(fm)) {
    return fm.replace(/(^|\n)draft:\s*(true|false)\s*(?=\n|$)/g, `$1draft: ${draft}`) + body
  }
  // 没有 draft 字段时必须插入一行：只做 replace 等于什么都没改，
  // 用户点「切换草稿」后界面变灰但文件没变，构建结果自然也不变。
  const close = fm.lastIndexOf('---')
  if (close <= 3) return raw
  return fm.slice(0, close) + `draft: ${draft}\n` + fm.slice(close) + body
}

function isDraft(raw: string): boolean {
  const { fm } = splitFrontMatter(raw)
  return /(^|\n)draft:\s*true\s*(?=\n|$)/.test(fm)
}

// 预览文档自带的 CSP：即便 sandbox 属性将来被改动，脚本也不会执行。
// 注意不能写 'self'——sandbox 让文档处于不透明源，'self' 匹配不到任何资源，
// 主题 CSS 与正文图片都会加载失败。
const PREVIEW_CSP = [
  "default-src 'none'",
  "style-src 'unsafe-inline' http: https:",
  "img-src http: https: data:",
  "font-src http: https: data:",
  "media-src http: https:",
].join('; ')

function previewDoc(html: string, math: boolean): string {
  return `<!DOCTYPE html><html data-theme="light"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="${PREVIEW_CSP}">
<link rel="stylesheet" href="${api.themeAssetURL('css/style.css')}">
${math ? '<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/katex@0.16.11/dist/katex.min.css">' : ''}
<style>body{padding:28px 36px} .post-content{font-size:16px}</style>
</head><body><div class="post-content">${html || '<p style="color:#999">正在渲染…</p>'}</div></body></html>`
}

export default function Editor() {
  const { routeParams, navigate, toast, preview } = useApp()
  const path = routeParams.path ?? ''

  const [raw, setRaw] = useState<string>('')
  const [dirty, setDirty] = useState(false)
  const [mode, setMode] = useState<Mode>('split')
  const [previewHTML, setPreviewHTML] = useState('')
  const [math, setMath] = useState(false)
  const [saving, setSaving] = useState(false)
  const [conflict, setConflict] = useState<null | { error: string; current: string }>(null)
  const taRef = useRef<HTMLTextAreaElement>(null)
  const richRef = useRef<HTMLDivElement>(null)
  const turndown = useMemo(() => new TurndownService({ headingStyle: 'atx', codeBlockStyle: 'fenced' }), [])
  const title = useMemo(() => raw.match(/(?:^|\n)title:\s*(.+)\n/)?.[1]?.trim() ?? '未命名', [raw])

  // 乐观锁基线：打开/保存成功后的磁盘内容指纹。
  // 保存时带上它；磁盘内容若在编辑期间被外部修改，后端会拒绝落盘。
  const versionRef = useRef<string>('')
  const rawRef = useRef<string>('')
  rawRef.current = raw

  // 加载文章
  useEffect(() => {
    if (!path) return
    setConflict(null)
    api.postsGet(path).then((res) => {
      versionRef.current = res.version ?? ''
      setRaw(res.raw)
      setDirty(false)
    }).catch((e) => toast((e as Error).message, 'error'))
  }, [path, toast])

  // 预览（防抖 350ms）
  useEffect(() => {
    if (mode === 'edit') return
    const t = window.setTimeout(async () => {
      try {
        const res = await api.renderPreview(rawRef.current)
        setPreviewHTML(res.html)
        setMath(!!res.math)
      } catch { /* 预览失败不打断编辑 */ }
    }, 350)
    return () => window.clearTimeout(t)
  }, [raw, mode])

  const doSave = useCallback(async (opts?: { force?: boolean; silent?: boolean }) => {
    if (!path) return
    // 快照本次要落盘的内容：请求返回时 raw 可能已经又被改过。
    const snapshot = rawRef.current
    setSaving(true)
    try {
      const ver = await api.postsSave(path, snapshot, opts?.force ? '' : versionRef.current)
      versionRef.current = ver ?? ''
      setConflict(null)
      // 只有内容没再变过才能清掉 dirty。否则界面会显示「已保存」、
      // 自动保存也不再排期，用户关掉编辑器就丢了这几秒的输入。
      setDirty(rawRef.current !== snapshot)
      if (!opts?.silent) toast(rawRef.current === snapshot ? '已保存' : '已保存，新改动待保存')
    } catch (e) {
      if (e instanceof RPCError && e.code === 'save-conflict') {
        const d = (e.data ?? {}) as { current?: string }
        setConflict({ error: e.message, current: d.current ?? '' })
        toast('保存冲突：文章在编辑期间被外部修改', 'error')
      } else {
        toast((e as Error).message, 'error')
      }
    } finally {
      setSaving(false)
    }
  }, [path, toast])

  const save = useCallback(() => doSave(), [doSave])

  // 自动保存：内容变更 3 秒后静默保存（冲突时停下等用户裁决）
  useEffect(() => {
    if (!dirty || saving || conflict) return
    const t = window.setTimeout(() => void doSave({ silent: true }), 3000)
    return () => window.clearTimeout(t)
  }, [raw, dirty, saving, conflict, doSave])

  // Ctrl/Cmd+S 保存
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key === 's') {
        e.preventDefault()
        void doSave()
      }
    }
    window.addEventListener('keydown', h)
    return () => window.removeEventListener('keydown', h)
  }, [doSave])

  // 放弃本地改动，加载磁盘上的最新版本
  const loadServerVersion = useCallback(() => {
    api.postsGet(path).then((res) => {
      versionRef.current = res.version ?? ''
      setRaw(res.raw)
      setDirty(false)
      setConflict(null)
      toast('已加载磁盘上的最新版本')
    }).catch((e) => toast((e as Error).message, 'error'))
  }, [path, toast])

  // 富文本模式：内容同步
  useEffect(() => {
    if (mode !== 'rich' || !richRef.current) return
    if (richRef.current.dataset.mdSource !== raw) {
      richRef.current.dataset.mdSource = raw
      // 必须消毒后再写入：这里是主文档的同源 DOM，
      // 正文里的 <script> / onerror 一旦进来就能调用全部 RPC。
      richRef.current.innerHTML = sanitizeHTML(previewHTML || '<p></p>')
    }
  }, [mode, previewHTML, raw])

  // 富文本编辑 → Markdown（防抖）
  const onRichInput = useCallback(() => {
    if (mode !== 'rich' || !richRef.current) return
    const t = window.setTimeout(() => {
      const el = richRef.current
      if (!el) return
      const html = el.innerHTML
      const md = turndown.turndown(html)
      const { fm } = splitFrontMatter(rawRef.current)
      const next = fm + (fm ? '' : '') + md
      // 关键：立即同步 mdSource。raw 更新会触发上面的同步 effect，
      // 若不同步，effect 会用「上一次的预览 HTML」覆盖编辑区——
      // 用户刚打的字被回退，光标丢失（真实出现过的竞态）。
      el.dataset.mdSource = next
      setRaw(next)
      setDirty(true)
    }, 600)
    return () => window.clearTimeout(t)
  }, [mode, turndown])

  // 工具栏插入：直接对 raw 全文操作。
  // textarea 的 selection 本就是全文偏移；旧实现先拆 front-matter 再
  // 用「规范化后的 fm 长度」换算，front-matter 后有空行时会错位 1 字符。
  const surround = (before: string, after = before) => {
    const ta = taRef.current
    if (!ta) return
    const start = ta.selectionStart
    const end = ta.selectionEnd
    const sel = raw.slice(start, end)
    setRaw(raw.slice(0, start) + before + sel + after + raw.slice(end))
    setDirty(true)
    // 插入后把光标放回选中内容处
    requestAnimationFrame(() => {
      ta.focus()
      ta.setSelectionRange(start + before.length, start + before.length + sel.length)
    })
  }

  const insertBlock = (text: string) => {
    const ta = taRef.current
    if (!ta) return
    const pos = ta.selectionStart
    setRaw(raw.slice(0, pos) + '\n' + text + '\n' + raw.slice(pos))
    setDirty(true)
    requestAnimationFrame(() => {
      ta.focus()
      ta.setSelectionRange(pos + text.length + 2, pos + text.length + 2)
    })
  }

  const uploadImage = async (file: File) => {
    const reader = new FileReader()
    reader.onload = async () => {
      try {
        const { url } = await api.uploadMedia(reader.result as string, file.name)
        const ta = taRef.current
        const pos = ta ? ta.selectionStart : rawRef.current.length
        const alt = file.name.replace(/\.[a-z0-9]+$/i, '')
        setRaw(rawRef.current.slice(0, pos) + `\n![${alt}](${url})\n` + rawRef.current.slice(pos))
        setDirty(true)
        toast('图片已上传：' + url)
      } catch (e) {
        toast((e as Error).message, 'error')
      }
    }
    reader.readAsDataURL(file)
  }

  const words = raw.replace(/---[\s\S]*?---/, '').replace(/\s/g, '').length
  const draft = isDraft(raw)

  if (!path) {
    return (
      <div className="flex h-full items-center justify-center text-sm text-ink-500">
        请从「文章」页选择一篇文章进行编辑
        <button className="btn-ghost ml-2" onClick={() => navigate('posts')}>返回文章列表</button>
      </div>
    )
  }

  return (
    <div className="flex h-full flex-col">
      {/* 顶栏 */}
      <header className="flex flex-wrap items-center gap-2 border-b border-ink-800 px-4 py-2.5">
        <button className="btn-ghost" onClick={() => navigate('posts')} title="返回">
          ←
        </button>
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-sm font-medium">{title}</h1>
          <p className="text-[11px] text-ink-500">{path}</p>
        </div>
        <div className="flex items-center gap-1 rounded-lg border border-ink-700 p-0.5">
          {([
            ['split', '分屏'],
            ['edit', '编辑'],
            ['preview', '预览'],
            ['rich', '富文本'],
          ] as Array<[Mode, string]>).map(([m, label]) => (
            <button
              key={m}
              className={`rounded-md px-2.5 py-1 text-xs transition ${mode === m ? 'bg-ink-700 text-ink-100' : 'text-ink-400 hover:text-ink-200'}`}
              onClick={() => setMode(m)}
            >
              {label}
            </button>
          ))}
        </div>
        <span className="text-[11px] text-ink-500">{words} 字</span>
        <button
          className={`btn-outline ${draft ? '!bg-amber-500/15 !border-amber-600/50 !text-amber-400' : ''}`}
          onClick={() => { setRaw(setDraftFlag(raw, !draft)); setDirty(true) }}
          title="草稿仅在本地预览可见，不会进入部署产物"
        >
          {draft ? '● 草稿' : '○ 已发布'}
        </button>
        <button className="btn-primary" onClick={save} disabled={!dirty || saving}>
          {dirty ? (saving ? '保存中…' : '保存') : '已保存'}
        </button>
      </header>

      {/* 保存冲突：外部修改检测。给用户明确的选择，而不是静默覆盖。 */}
      {conflict && (
        <div className="flex flex-wrap items-center gap-3 border-b border-amber-600/50 bg-amber-500/10 px-4 py-2 text-xs text-amber-300">
          <span className="font-medium">⚠ {conflict.error}</span>
          <span className="text-ink-400">你的改动还在编辑器里，不会被丢弃。</span>
          <button className="btn-outline !text-amber-300" onClick={() => void doSave({ force: true })}>
            用我的版本覆盖
          </button>
          <button className="btn-outline" onClick={loadServerVersion}>
            加载磁盘版本（放弃我的改动）
          </button>
        </div>
      )}

      {/* 工具栏 */}
      {mode !== 'preview' && (
        <div className="flex flex-wrap items-center gap-0.5 border-b border-ink-800 px-4 py-1.5 text-ink-400">
          <ToolButton label="B" bold onClick={() => surround('**')} title="加粗" />
          <ToolButton label="I" italic onClick={() => surround('*')} title="斜体" />
          <ToolButton label="H2" onClick={() => insertBlock('## 标题')} title="二级标题" />
          <ToolButton label="H3" onClick={() => insertBlock('### 小标题')} title="三级标题" />
          <ToolButton label="🔗" onClick={() => surround('[', '](https://)')} title="链接" />
          <ToolButton label="❝" onClick={() => insertBlock('> 引用内容')} title="引用" />
          <ToolButton label="</>" mono onClick={() => insertBlock('```go\n\n```')} title="代码块" />
          <ToolButton label="`" mono onClick={() => surround('`')} title="行内代码" />
          <ToolButton label="☑" onClick={() => insertBlock('- [ ] 待办事项')} title="任务列表" />
          <ToolButton label="▦" onClick={() => insertBlock('| 列一 | 列二 |\n| --- | --- |\n| a | b |')} title="表格" />
          <ToolButton label="∑" onClick={() => insertBlock('$$\nE = mc^2\n$$')} title="公式" />
          <ToolButton label="📌" onClick={() => insertBlock('{{< notice type="tip" title="提示" >}}内容{{< /notice >}}')} title="提示框短代码" />
          <label className="btn-ghost cursor-pointer" title="上传图片（也可直接粘贴）">
            🖼
            <input type="file" accept="image/*" className="hidden" onChange={(e) => e.target.files?.[0] && uploadImage(e.target.files[0])} />
          </label>
          <div className="ml-auto text-[11px] text-ink-500">Ctrl+S 保存 · 3 秒后自动保存{preview?.running ? ' · 预览运行中' : ''}</div>
        </div>
      )}

      {/* 主体 */}
      <div className="flex min-h-0 flex-1">
        {mode !== 'preview' && (
          <textarea
            ref={taRef}
            className="editor-textarea min-w-0 flex-1"
            spellCheck={false}
            value={raw}
            placeholder="# 开始写作…"
            onChange={(e) => { setRaw(e.target.value); setDirty(true) }}
            onPaste={(e) => {
              const item = Array.from(e.clipboardData.items).find((i) => i.type.startsWith('image/'))
              if (item) {
                e.preventDefault()
                const f = item.getAsFile()
                if (f) void uploadImage(f)
              }
            }}
          />
        )}
        {mode !== 'edit' && mode !== 'rich' && (
          <div className="min-w-0 flex-1 border-l border-ink-800">
            <iframe
              className="preview-frame"
              title="预览"
              // 不给 allow-scripts / allow-same-origin：文章正文可以包含原始 HTML，
              // 沙箱后即使混入脚本也只是在无脚本、无源的不透明环境里被丢弃。
              sandbox=""
              srcDoc={previewDoc(previewHTML, math)}
            />
          </div>
        )}
        {mode === 'rich' && (
          <div className="min-w-0 flex-1 border-l border-ink-800 bg-white">
            <div
              ref={richRef}
              className="post-content h-full overflow-y-auto px-10 py-7 text-ink-900 outline-none"
              style={{ fontFamily: 'var(--font-sans)' }}
              contentEditable
              onInput={onRichInput}
            />
          </div>
        )}
      </div>
    </div>
  )
}

function ToolButton({ label, onClick, title, bold, italic, mono }: {
  label: string; onClick: () => void; title?: string; bold?: boolean; italic?: boolean; mono?: boolean
}) {
  return (
    <button
      className={`rounded-md px-2 py-1.5 text-xs transition hover:bg-ink-800 hover:text-ink-100 ${bold ? 'font-bold' : ''} ${italic ? 'italic' : ''} ${mono ? 'font-mono' : ''}`}
      onClick={onClick}
      title={title}
    >
      {label}
    </button>
  )
}
