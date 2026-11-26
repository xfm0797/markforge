---
title: Markdown 能力清单：GFM、公式、脚注与短代码
date: 2026-10-18 09:00:00
tags: [Markdown, 语法, 教程]
categories: [写作]
description: 一份可以直接抄的语法速查：表格、任务列表、删除线、脚注、数学公式与自定义短代码。
---

# Markdown 能力清单

MarkForge 使用 CommonMark + GFM 作为语法基础，额外支持脚注、定义列表、数学公式与短代码。
下面这份清单可以直接当作速查表。

## 文本与强调

**加粗**、*斜体*、~~删除线~~、`行内代码`，以及自动链接 <https://commonmark.org>。

## 表格与任务列表

| 语法 | 说明 | 是否支持 |
| :--- | :--- | :---: |
| `**粗体**` | 强调 | ✅ |
| `~~删除~~` | 删除线 | ✅ |
| `- [x]` | 任务列表 | ✅ |
| `$x^2$` | 行内公式 | ✅ |

- [x] 表格
- [x] 任务列表
- [ ] 脚注（见文末）

## 代码高亮

代码块会在**构建期**用 chroma 完成着色，输出内联样式，因此不依赖任何前端高亮库：

```go
// 并行渲染的最小实现
func renderAll(posts []*Post, workers int) error {
	jobs := make(chan *Post)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				if err := p.Render(); err != nil {
					return
				}
			}
		}()
	}
	for _, p := range posts {
		jobs <- p
	}
	close(jobs)
	wg.Wait()
	return nil
}
```

```bash
# 本地预览
markforge serve --drafts

# 构建 + 部署
markforge build && markforge deploy --target vercel
```

## 数学公式

行内公式：质能方程 $E = mc^2$，欧拉恒等式 $e^{i\pi} + 1 = 0$。

块级公式：

$$
\int_{-\infty}^{\infty} e^{-x^2}\,dx = \sqrt{\pi}
$$

> 公式在构建期只输出 KaTeX 定界符，由浏览器端 KaTeX 渲染，因此不会拖慢构建速度。

## 短代码

短代码是主题与插件提供的「组件」，语法与 Hugo 类似：

```
{{</* notice type="tip" title="小提示" */>}}
短代码内部**可以写 Markdown**，会被正常渲染。
{{</* /notice */>}}
```

渲染效果：

{{< notice type="tip" title="小提示" >}}
短代码内部**可以写 Markdown**，会被正常渲染。它由插件系统提供，可以按需禁用或自行扩展。
{{< /notice >}}

{{< notice type="warn" title="注意" >}}
短代码标签必须成对出现；代码块内的短代码不会被解析。
{{< /notice >}}

带说明的图片：

{{< figure src="/uploads/cover-gradient.svg" alt="渐变封面" caption="figure 短代码生成的图片与说明" >}}

## 脚注

脚注适合放补充说明，不打断正文节奏[^1]。

[^1]: 这是脚注内容，点击正文中的编号可以跳转回来。
