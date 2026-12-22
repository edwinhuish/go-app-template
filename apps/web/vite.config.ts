import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// 开发期把 /api 与 /x 代理到本地后端，前端代码统一用相对路径；
// 部署时由网关接管，不需要改代码。
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    // 与 tsconfig.json 的 compilerOptions.paths 保持一致：@/* -> src/*
    //
    // 两处都必须写，缺一不可：tsc 只读 tsconfig 的 paths 做类型解析，
    // vite/rollup 完全不读它，只认这里的 alias。少一边的表现是
    // 「tsc 通过、vite build 报 Could not resolve」——很容易误判成依赖问题。
    //
    // 用 fileURLToPath 而不是 __dirname：package.json 是 type: module，
    // 配置文件按 ESM 加载；这样 Windows 下盘符路径也不会出现 /C:/ 这种畸形前缀。
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  build: {
    rollupOptions: {
      output: {
        // 按依赖族拆分，避免一个 1MB+ 的 vendor 包卡住首屏。
        // 只归类「体积大且版本独立」的两族，其余交给 rollup 自己决定：
        // 把所有第三方都塞进一个 vendor，循环引用反而更难排查。
        manualChunks(id) {
          if (!id.includes('node_modules')) return
          // 用包名精确匹配：用 includes('/react') 会把 @tanstack/react-query
          // 也算进 react 那一份，两边互相 import 就成了循环 chunk。
          if (/[\\/]node_modules[\\/](react|react-dom|scheduler|react-router)[\\/]/.test(id)) {
            return 'react'
          }
          if (/[\\/]node_modules[\\/](@tanstack|openapi-fetch)[\\/]/.test(id)) {
            return 'query'
          }
        },
      },
    },
  },
  server: {
    port: 5173,
    proxy: {
      // 业务接口：/api/v1/...
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
      // 插件接口：/x/<插件名>/...
      // 插件路由不进 OpenAPI，形状由插件自己决定，所以单独代理一条前缀。
      '/x': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
})
