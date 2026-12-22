import createClient from 'openapi-fetch'

import { clearToken, getToken } from '@/lib/token'
import type { paths } from './schema'

/**
 * 业务接口客户端。
 *
 * 路径与参数类型全部来自 ./schema（后端 OpenAPI 的生成物）：
 * 后端改了接口，这里跟着变，前端不再手写一份「接口长得一样」的断言。
 */
export const api = createClient<paths>({
  // 走相对路径：开发期由 vite 代理到本地后端，部署时由网关接管。
  baseUrl: '',
})

api.use({
  onRequest({ request }) {
    const token = getToken()
    if (token) {
      request.headers.set('Authorization', `Bearer ${token}`)
    }
    return request
  },
  onResponse({ response }) {
    // 登录态失效：本地令牌立刻作废。
    // 路由层只看「有没有令牌」决定送不送回登录页，所以必须在这里清掉，
    // 否则页面会带着一个必然 401 的令牌继续发请求。
    if (response.status === 401) {
      clearToken()
    }
    return response
  },
})

/**
 * ApiError 是前端唯一的错误类型。
 *
 * 页面只按 code 分支、按 message 展示，不去解析响应体：
 * 拆包与错误折叠都在这一层做完（见 unwrap）。
 */
export class ApiError extends Error {
  /** 业务码，与后端码表一致（0 成功，非 0 失败）。 */
  readonly code: number
  /** HTTP 状态码。 */
  readonly status: number
  /** 请求 ID，与响应头 X-Request-ID 一致；报障时把它给到后端。 */
  readonly requestId?: string

  constructor(status: number, code: number, message: string, requestId?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
  }
}

/** 成功响应的信封形状：后端只有这一种成功体（见契约 api.md）。 */
export interface Envelope<T> {
  code: number
  message: string
  data: T
  request_id: string
}

/** 把后端的失败体折成 ApiError。 */
function toApiError(error: unknown, response: Response): ApiError {
  const body = error as { code?: number; message?: string; request_id?: string } | undefined
  const code = typeof body?.code === 'number' ? body.code : 0
  const message = body?.message || `请求失败（HTTP ${response.status}）`
  return new ApiError(response.status, code, message, body?.request_id)
}

/**
 * 拆信封：成功取载荷，失败抛 ApiError。
 *
 * 后端成功体恒带 code/message/data/request_id，所以这里只判两件事：
 * HTTP 层是不是失败、code 是不是 0。两者都过才把 data 交出去。
 */
export function unwrap<T>(result: { data?: unknown; error?: unknown; response: Response }): T {
  if (result.error !== undefined) {
    throw toApiError(result.error, result.response)
  }
  const envelope = result.data as Envelope<T> | undefined
  if (!envelope) {
    throw new ApiError(result.response.status, 0, '响应体为空')
  }
  if (envelope.code !== 0) {
    throw new ApiError(result.response.status, envelope.code, envelope.message, envelope.request_id)
  }
  return envelope.data
}
