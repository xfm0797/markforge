---
title: 主题与插件：把一个静态站点做成可扩展系统
date: 2026-09-27 20:40:00
tags: [架构, Go, 主题]
categories: [工程]
description: 主题是模板文件夹，插件是构建钩子。好的扩展机制不是功能多，而是边界清楚。
cover: ""
---

# 主题与插件

静态站点生成器的扩展性，最终取决于两件事：**模板能不能被用户替换**，以及
**构建流程有没有留下钩子**。MarkForge 用两个很薄的抽象回答这两个问题。

## 主题就是一个文件夹

```
themes/paper/
├── theme.yaml        # 元信息 + 配置项 schema
├── layouts/          # html/template
│   ├── base.html
│   ├── index.html
│   ├── post.html
│   └── partials/
└── assets/           # 原样复制到 dist/assets
```

`theme.yaml` 里声明配置项，图形界面据此**自动生成表单**：

```yaml
config:
  - key: accent
    label: 主题色
    type: color
    default: "#2563eb"
  - key: width
    label: 内容宽度
    type: select
    default: "860px"
    options:
      - { label: 窄, value: "720px" }
      - { label: 标准, value: "860px" }
```

模板里用 `{{ themeParam "accent" }}` 读取，`{{ asset "css/style.css" }}` 引用资源
（自动附带内容指纹，避免缓存问题）。

## 布局继承

每个页面布局都只定义 `main` 块，骨架由 `base.html` 统一提供：

```html
{{define "base"}}
<!DOCTYPE html>
<html>
  <body>
    {{ partial "header" . }}
    <main>{{ template "main" . }}</main>
    {{ partial "footer" . }}
  </body>
</html>
{{end}}
```

```html
{{define "main"}}
<h1>{{ .Title }}</h1>
{{ .Content }}
{{end}}
{{ template "base" . }}
```

这么设计的好处是：布局之间互不干扰。引擎会为每个布局单独构建一套模板集合，
所以多个布局同时定义 `main` 也不会互相覆盖。

## 插件是构建钩子

插件有三个扩展点：

| 钩子 | 时机 | 能做什么 |
| --- | --- | --- |
| `beforeBuild` | 内容解析后、渲染前 | 改写 front-matter、计算阅读时长、生成目录 |
| `transformHTML` | 每篇文章渲染后 | 处理外链、注入组件、清洗 HTML |
| `afterBuild` | 全部写盘后 | 生成 sitemap、RSS、搜索索引 |

内置插件用 Go 写，直接操作构建上下文；第三方插件可以是一个**独立进程**，
通过 stdin/stdout 上的 JSON-RPC 通信：

```json
{"id":1,"hook":"transformHTML","payload":{"html":"<p>...</p>"}}
{"id":1,"ok":true,"payload":{"html":"<p>...</p>"}}
```

这样一来，插件可以用 Python、Node 甚至 Shell 写，崩溃也不会拖垮主进程，
还能热重载——这比 Go 的 `plugin` 包（Windows 不支持）现实得多。

## 边界

一个刻意的限制：**插件不能修改主题模板**。模板归主题，数据归插件。
两者通过 `.Site`、`.Post` 这些稳定的数据结构交互，升级时才不会互相撕裂。
