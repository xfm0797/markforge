import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 构建产物输出到 dist，Go 通过 embed 打进二进制。
// base 设为相对路径，保证从 http://127.0.0.1:<port>/ 加载时正常。
export default defineConfig({
  plugins: [react()],
  base: '/',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 900,
  },
  server: {
    // 开发时代理 RPC 到已运行的 markforge 控制服务器（pnpm dev -- --port 5173）
    proxy: {
      '/api': {
        target: process.env.MF_CONTROL_URL || 'http://127.0.0.1:7788',
        changeOrigin: true,
      },
    },
  },
})
