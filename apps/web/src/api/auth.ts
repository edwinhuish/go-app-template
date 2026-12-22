import { api, unwrap } from './client'
import type { components } from './schema'

export type UserInfo = components['schemas']['UserInfo']
export type LoginResult = components['schemas']['LoginResponse']

/** 登录：返回令牌与账号信息。 */
export async function login(username: string, password: string): Promise<LoginResult> {
  return unwrap<LoginResult>(await api.POST('/api/v1/auth/login', { body: { username, password } }))
}

/** 登出：删除服务端会话。失败不阻断前端清理（本地令牌照样清）。 */
export async function logout(): Promise<void> {
  unwrap<components['schemas']['LogoutResult']>(await api.POST('/api/v1/auth/logout'))
}

/** 当前登录身份。 */
export async function profile(): Promise<UserInfo> {
  return unwrap<UserInfo>(await api.GET('/api/v1/auth/profile'))
}
