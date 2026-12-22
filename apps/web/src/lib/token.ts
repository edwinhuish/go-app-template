/**
 * 令牌的存取。
 *
 * 单独一个模块，是为了让 api/client.ts 与 stores/auth.ts 都不直接摸
 * localStorage：两边都摸的话，改存储位置要同时改两个地方，而漏改的那个
 * 会表现成「登录成功但请求没带令牌」。
 */
const TOKEN_KEY = 'app_token'

/** 读本地令牌；没有登录态时返回 null。 */
export function getToken(): string | null {
  return localStorage.getItem(TOKEN_KEY)
}

/** 写本地令牌。 */
export function setToken(token: string): void {
  localStorage.setItem(TOKEN_KEY, token)
}

/** 清本地令牌。登出与 401 都会走这里。 */
export function clearToken(): void {
  localStorage.removeItem(TOKEN_KEY)
}
