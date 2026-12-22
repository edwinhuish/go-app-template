import { create } from 'zustand'

const SIDEBAR_KEY = 'app_sidebar_collapsed'

interface UiState {
  /** 侧边栏是否折叠。 */
  sidebarCollapsed: boolean
  toggleSidebar: () => void
}

/** 界面状态：目前只有侧边栏折叠。 */
export const useUiStore = create<UiState>((set) => ({
  sidebarCollapsed: localStorage.getItem(SIDEBAR_KEY) === '1',
  toggleSidebar() {
    set((state) => {
      const next = !state.sidebarCollapsed
      localStorage.setItem(SIDEBAR_KEY, next ? '1' : '0')
      return { sidebarCollapsed: next }
    })
  },
}))
