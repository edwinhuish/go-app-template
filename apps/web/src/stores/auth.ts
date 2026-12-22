import { create } from 'zustand'

import * as authApi from '@/api/auth'
import type { UserInfo } from '@/api/auth'
import { clearToken, getToken, setToken } from '@/lib/token'

interface AuthState {
  /** 本地令牌；null 表示未登录。 */
  token: string | null
  /** 当前登录账号；未校验时为 null。 */
  user: UserInfo | null
  /** 启动时校验登录态：有令牌就拉一次身份，没有就清干净。 */
  restore: () => Promise<void>
  /** 登录：成功后写令牌与账号。 */
  signIn: (username: string, password: string) => Promise<void>
  /** 登出：先请服务端删会话，再清本地。 */
  signOut: () => Promise<void>
}

/**
 * 登录态。
 *
 * 放在 zustand 而不是 Context：登录态被路由守卫、外壳、页面同时读，
 * Context 的重渲染半径会跟着整棵树走；zustand 的选择器订阅只让用到的组件重渲染。
 */
export const useAuthStore = create<AuthState>((set) => ({
  token: getToken(),
  user: null,

  async restore() {
    if (!getToken()) {
      set({ token: null, user: null })
      return
    }
    try {
      const user = await authApi.profile()
      set({ token: getToken(), user })
    } catch {
      // 令牌失效：清掉，避免带着必然 401 的令牌继续请求。
      clearToken()
      set({ token: null, user: null })
    }
  },

  async signIn(username, password) {
    const result = await authApi.login(username, password)
    setToken(result.token)
    set({ token: result.token, user: result.user ?? null })
  },

  async signOut() {
    try {
      await authApi.logout()
    } catch {
      // 登出请求失败不阻断本地清理：本地令牌必须清掉，
      // 否则下次进来还带着一个服务端已经不认的令牌。
    }
    clearToken()
    set({ token: null, user: null })
  },
}))
