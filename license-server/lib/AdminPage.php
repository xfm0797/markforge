<?php
declare(strict_types=1);

namespace MarkForge;

/** 内置管理页：签发、查看、吊销授权。页面本身不含任何数据。 */
function admin_page(): string
{
    return <<<'HTML'
<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>MarkForge 授权管理</title>
<style>
  :root{color-scheme:light}
  body{font:14px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC",sans-serif;margin:0;padding:32px;background:#f6f7f9;color:#1f2328}
  h1{font-size:20px;margin:0 0 20px}
  h2{font-size:15px;margin:0 0 12px}
  section{background:#fff;border:1px solid #e3e6ea;border-radius:10px;padding:16px;margin-bottom:16px;max-width:1080px}
  input,select{font:inherit;padding:6px 8px;border:1px solid #d0d5db;border-radius:6px;margin-right:8px}
  button{font:inherit;padding:6px 12px;border:1px solid #d0d5db;border-radius:6px;background:#fff;cursor:pointer;margin-right:8px}
  button.primary{background:#1f6feb;border-color:#1f6feb;color:#fff}
  table{width:100%;border-collapse:collapse;font-size:13px}
  th,td{text-align:left;padding:6px 8px;border-bottom:1px solid #eef0f3;vertical-align:top}
  code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;word-break:break-all}
  pre{background:#0d1117;color:#c9d1d9;padding:12px;border-radius:8px;overflow:auto;max-width:1080px}
  .muted{color:#656d76}
</style>
</head>
<body>
<h1>MarkForge 授权管理</h1>

<section>
  <h2>管理令牌</h2>
  <input id="token" type="password" size="48" placeholder="config.php 中配置的 admin_token">
  <button onclick="saveToken()">保存在本机</button>
  <span class="muted">令牌只保存在浏览器 localStorage，不会上传。</span>
</section>

<section>
  <h2>签发授权</h2>
  <input id="issuedTo" size="24" placeholder="授权给（邮箱 / 名称）">
  <select id="edition"><option value="pro">pro</option><option value="team">team</option></select>
  <label><input id="fDeploy" type="checkbox" checked> deploy</label>
  <input id="days" type="number" min="0" value="365" style="width:110px" title="有效期（天），0 表示永久">
  <input id="fMachine" size="34" placeholder="绑定设备指纹（留空则不绑定）" title="客户端「设置 → 授权」里可复制设备指纹">
  <button class="primary" onclick="issue()">签发</button>
</section>

<section>
  <h2>授权列表 <button onclick="load()">刷新</button></h2>
  <table>
    <thead><tr><th>ID</th><th>授权给</th><th>版本</th><th>设备</th><th>到期</th><th>状态</th><th>授权码</th><th></th></tr></thead>
    <tbody id="rows"><tr><td colspan="8" class="muted">尚未加载</td></tr></tbody>
  </table>
</section>

<pre id="out">就绪</pre>

<script>
// 部署在子目录时也能正确请求接口
const base = location.pathname.replace(/[^/]*$/, '')
const $ = (id) => document.getElementById(id)
const esc = (s) => String(s == null ? '' : s).replace(/[&<>"]/g, (c) => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]))
const token = () => $('token').value.trim()

function saveToken() {
  localStorage.setItem('mf-admin-token', token())
  $('out').textContent = '令牌已保存在本机浏览器'
}

async function apiCall(method, path, body) {
  const res = await fetch(base + path, {
    method,
    headers: {'Content-Type': 'application/json', 'Authorization': 'Bearer ' + token()},
    body: body ? JSON.stringify(body) : undefined,
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(data.error || ('HTTP ' + res.status))
  return data
}

async function issue() {
  try {
    const features = []
    if ($('fDeploy').checked) features.push('deploy')
    const {record} = await apiCall('POST', 'api/licenses', {
      issuedTo: $('issuedTo').value.trim(),
      edition: $('edition').value,
      features,
      days: Number($('days').value) || 0,
      machine: $('fMachine').value.trim(),
    })
    $('out').textContent = '签发成功，请把下面的授权码发给用户：\n\n' + record.key
    await load()
  } catch (e) {
    $('out').textContent = '签发失败: ' + e.message
  }
}

async function revoke(id, revoked) {
  try {
    await apiCall('POST', 'api/licenses/revoke', {id, revoked})
    await load()
  } catch (e) {
    $('out').textContent = '操作失败: ' + e.message
  }
}

function copyKey(id) {
  const line = document.getElementById('k-' + id)
  if (line) navigator.clipboard?.writeText(line.textContent)
  $('out').textContent = '授权码已复制'
}

async function load() {
  try {
    const {records} = await apiCall('GET', 'api/licenses?limit=200')
    if (!records || !records.length) {
      $('rows').innerHTML = '<tr><td colspan="8" class="muted">暂无授权</td></tr>'
      return
    }
    $('rows').innerHTML = records.map((r) => {
      const l = r.license || {}
      const exp = l.expiresAt ? String(l.expiresAt).slice(0, 10) : '永久'
      const state = r.revoked ? '已吊销' : (exp === '永久' || exp >= new Date().toISOString().slice(0, 10) ? '有效' : '已过期')
      const machine = l.machine
        ? '<span title="' + esc(l.machine) + '"><code>' + esc(String(l.machine).slice(0, 8)) + '…</code></span>'
        : '<span class="muted">不绑定</span>'
      const action = r.revoked
        ? '<button onclick="revoke(\'' + esc(l.id) + '\', false)">恢复</button>'
        : '<button onclick="revoke(\'' + esc(l.id) + '\', true)">吊销</button>'
      return '<tr><td><code>' + esc(l.id) + '</code></td><td>' + esc(l.issuedTo) + '</td><td>' + esc(l.edition) +
        '</td><td>' + machine + '</td><td>' + esc(exp) + '</td><td>' + esc(state) +
        '</td><td><code id="k-' + esc(l.id) + '">' + esc(r.key) +
        '</code></td><td><button onclick="copyKey(\'' + esc(l.id) + '\')">复制</button>' + action + '</td></tr>'
    }).join('')
  } catch (e) {
    $('rows').innerHTML = '<tr><td colspan="7" class="muted">加载失败: ' + esc(e.message) + '</td></tr>'
  }
}

document.addEventListener('DOMContentLoaded', () => {
  $('token').value = localStorage.getItem('mf-admin-token') || ''
  load()
})
</script>
</body>
</html>
HTML;
}
