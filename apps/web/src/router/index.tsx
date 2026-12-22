import type { ReactNode } from 'react'
import { Navigate, Route, Routes, useLocation } from 'react-router'

import { AppLayout } from '@/components/layout/AppLayout'
import { LoginPage } from '@/pages/login'
import { NotFoundPage } from '@/pages/not-found'
import { NotesPage } from '@/pages/notes'
import { PluginsPage } from '@/pages/plugins'
import { useAuthStore } from '@/stores/auth'

/**
 * 受保护路由：没有令牌一律送回登录页，并把当前地址记进 state，
 * 登录成功后可以直接回到原处。
 *
 * 判断只看令牌在不在本地：登录态存在 localStorage 里，刷新页面也不会丢，
 * 所以不需要「校验中」这一段——真要等 profile 回来再判，
 * 页面会先闪一下登录页。
 */
function RequireAuth({ children }: { children: ReactNode }) {
  const token = useAuthStore((state) => state.token)
  const location = useLocation()

  if (!token) {
    return <Navigate to="/login" replace state={{ from: location.pathname }} />
  }
  return <>{children}</>
}

/** 路由表。加页面时在这里挂一条，并在 config/nav.ts 里加菜单项。 */
export function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />

      <Route
        path="/"
        element={
          <RequireAuth>
            <AppLayout />
          </RequireAuth>
        }
      >
        <Route index element={<Navigate to="/notes" replace />} />
        <Route path="notes" element={<NotesPage />} />
        <Route path="plugins" element={<PluginsPage />} />
      </Route>

      <Route path="*" element={<NotFoundPage />} />
    </Routes>
  )
}
