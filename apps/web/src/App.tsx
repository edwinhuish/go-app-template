import { useEffect } from 'react'
import { BrowserRouter } from 'react-router'

import { Toaster } from '@/components/ui/sonner'
import { QueryProvider } from '@/providers/query-client'
import { AppRoutes } from '@/router'
import { useAuthStore } from '@/stores/auth'

/**
 * 应用根组件。
 *
 * 启动时校验一次登录态：有令牌就拉一次身份，没有就当未登录。
 * 校验失败不报错——令牌失效时静默退回登录页即可。
 */
export default function App() {
  const restore = useAuthStore((state) => state.restore)

  useEffect(() => {
    void restore()
  }, [restore])

  return (
    <QueryProvider>
      <BrowserRouter>
        <AppRoutes />
      </BrowserRouter>
      <Toaster />
    </QueryProvider>
  )
}
