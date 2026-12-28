// 预览与富文本内容的 HTML 消毒。
//
// 为什么需要：Markdown 渲染开启了原始 HTML（主题与短代码依赖它），
// 因此文章正文可以携带 <script>、<img onerror=…> 这类载荷。编辑器预览走
// sandbox iframe 已经隔离；但富文本模式把同一段 HTML 直接写进主文档的
// contentEditable，一旦同源执行，就能读到会话 token 并调用删除文章、
// 改配置、触发部署等 RPC。
//
// 策略是「黑名单 + 危险协议」而不是白名单：Markdown 产出的标签种类很多
// （表格、脚注、代码高亮、短代码组件），白名单很容易误删正常内容。

const DANGEROUS_TAGS = new Set([
  'SCRIPT', 'STYLE', 'IFRAME', 'FRAME', 'FRAMESET', 'OBJECT', 'EMBED',
  'LINK', 'META', 'BASE', 'FORM', 'INPUT', 'BUTTON', 'TEXTAREA', 'SELECT', 'OPTION',
])

const URL_ATTRS = new Set(['HREF', 'SRC', 'ACTION', 'FORMACTION', 'XLINK:HREF'])

/** sanitizeHTML 返回可安全写入 DOM 的 HTML 片段。 */
export function sanitizeHTML(html: string): string {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const body = doc.body
  for (const el of Array.from(body.querySelectorAll('*'))) {
    if (DANGEROUS_TAGS.has(el.tagName.toUpperCase())) {
      el.remove()
      continue
    }
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toUpperCase()
      if (name.startsWith('ON') || name === 'SRCDOC') {
        el.removeAttribute(attr.name)
        continue
      }
      if (URL_ATTRS.has(name) && isDangerousURL(attr.value)) {
        el.removeAttribute(attr.name)
      }
    }
  }
  return body.innerHTML
}

function isDangerousURL(raw: string): boolean {
  // 去掉空白/控制字符再判断：`java\nscript:` 这类写法同样会被浏览器执行。
  const v = raw.replace(/[\u0000-\u0020]/g, '').toLowerCase()
  if (v.startsWith('javascript:') || v.startsWith('vbscript:')) return true
  // data: 只放行图片，`data:text/html` 等于一段可执行文档。
  return v.startsWith('data:') && !v.startsWith('data:image/')
}
