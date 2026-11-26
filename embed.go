// Package markforge 是模块根包，持有需要嵌入二进制的静态资源：
//
//	themes/    内置主题（单文件分发时直接从二进制读取）
//	web/dist   React 前端构建产物（go:embed 进二进制）
package markforge

import "embed"

// ThemesFS 是内置主题的根文件系统（themes/<name>/...）。
//
//go:embed all:themes
var ThemesFS embed.FS

// WebFS 是前端构建产物（web/dist/...）。
//
//go:embed all:web/dist
var WebFS embed.FS
