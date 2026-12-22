import { NotebookPen, Puzzle, type LucideIcon } from 'lucide-react'

export interface NavItem {
  /** 与路由路径一致，兼作 React key。 */
  key: string
  label: string
  path: string
  icon: LucideIcon
}

/** 侧边栏菜单。加页面时在这里加一项，并在 router/index.tsx 挂上路由。 */
export const navItems: NavItem[] = [
  { key: '/notes', label: '示例数据', path: '/notes', icon: NotebookPen },
  { key: '/plugins', label: '插件', path: '/plugins', icon: Puzzle },
]
