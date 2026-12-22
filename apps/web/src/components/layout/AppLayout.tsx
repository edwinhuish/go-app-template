import { LogOut, PanelLeft } from 'lucide-react'
import { NavLink, Outlet, useNavigate } from 'react-router'

import { Button } from '@/components/ui/button'
import { navItems } from '@/config/nav'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth'
import { useUiStore } from '@/stores/ui'

/**
 * 应用外壳：左侧导航 + 顶部条 + 内容区。
 *
 * 折叠状态放在 zustand 里：它被导航和内容区同时读，
 * 放 Context 会让整棵子树跟着重渲染。
 */
export function AppLayout() {
  const collapsed = useUiStore((state) => state.sidebarCollapsed)
  const toggleSidebar = useUiStore((state) => state.toggleSidebar)
  const user = useAuthStore((state) => state.user)
  const signOut = useAuthStore((state) => state.signOut)
  const navigate = useNavigate()

  async function handleSignOut() {
    await signOut()
    navigate('/login', { replace: true })
  }

  return (
    <div className="flex h-full min-h-screen bg-background">
      <aside
        className={cn(
          'flex shrink-0 flex-col border-r bg-card transition-[width]',
          collapsed ? 'w-16' : 'w-56',
        )}
      >
        <div className="flex h-14 items-center gap-2 border-b px-4">
          <span className="text-sm font-semibold">{collapsed ? 'App' : 'App 模板'}</span>
        </div>
        <nav className="flex-1 space-y-1 p-2">
          {navItems.map((item) => (
            <NavLink
              key={item.key}
              to={item.path}
              className={({ isActive }) =>
                cn(
                  'flex items-center gap-2 rounded-md px-3 py-2 text-sm transition-colors',
                  'hover:bg-accent hover:text-accent-foreground',
                  isActive && 'bg-accent font-medium text-accent-foreground',
                )
              }
              title={item.label}
            >
              <item.icon className="size-4 shrink-0" />
              {!collapsed && <span>{item.label}</span>}
            </NavLink>
          ))}
        </nav>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 items-center gap-3 border-b px-4">
          <Button variant="ghost" size="icon" onClick={toggleSidebar} aria-label="折叠侧边栏">
            <PanelLeft className="size-4" />
          </Button>
          <div className="flex-1" />
          <span className="text-sm text-muted-foreground">
            {user ? user.nickname || user.username : '加载中'}
          </span>
          <Button variant="ghost" size="sm" onClick={handleSignOut}>
            <LogOut className="size-4" />
            退出
          </Button>
        </header>
        <main className="min-w-0 flex-1 overflow-auto p-6">
          <Outlet />
        </main>
      </div>
    </div>
  )
}
