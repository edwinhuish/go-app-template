import { getToken } from '@/lib/token'

/**
 * 插件路由的调用。
 *
 * 插件接口不在 OpenAPI 里：它的响应形状由插件自己决定（可以是 HTML、
 * 可以是任意 JSON），没有稳定的 schema 可生成。所以这里用普通 fetch，
 * 并把三种结局区分开：
 *
 *   - 404：这条路由不存在（插件没装、已禁用，或路径写错）；
 *   - 503：路由在，但插件不可用（装载失败、运行异常、响应体超限）；
 *   - 其它：正常响应。
 *
 * 页面据此渲染不同状态：404 是空态，503 是带错误码的降级卡片。
 */
export class PluginNotFoundError extends Error {
  constructor(message = '插件未安装或路由不存在') {
    super(message)
    this.name = 'PluginNotFoundError'
  }
}

/** 插件不可用：路由存在，但插件装载或运行出了问题。 */
export class PluginUnavailableError extends Error {
  /** 业务码（50301），用于在降级卡片上展示。 */
  readonly code: number

  constructor(code: number, message: string) {
    super(message)
    this.name = 'PluginUnavailableError'
    this.code = code
  }
}

export interface PluginResponse {
  /** HTTP 状态码。 */
  status: number
  /** 响应内容类型。 */
  contentType: string
  /** 响应体原文。 */
  body: string
  /** 内容是不是 HTML：HTML 走 iframe 沙箱预览，不进主文档。 */
  isHTML: boolean
}

/** 调用插件路由。path 是插件名之后的路径，形如 /world。 */
export async function pluginFetch(name: string, path: string): Promise<PluginResponse> {
  const token = getToken()
  const headers: Record<string, string> = {}
  if (token) {
    headers.Authorization = `Bearer ${token}`
  }

  const resp = await fetch(`/x/${encodeURIComponent(name)}${path}`, { headers })
  const body = await resp.text()
  const contentType = resp.headers.get('content-type') ?? ''

  if (resp.status === 404) {
    throw new PluginNotFoundError()
  }
  if (resp.status === 503) {
    // 降级卡片要展示错误码，所以这里把后端给的 code 解析出来。
    let code = 50301
    let message = '插件不可用'
    try {
      const parsed = JSON.parse(body) as { code?: number; message?: string }
      if (typeof parsed.code === 'number') code = parsed.code
      if (parsed.message) message = parsed.message
    } catch {
      // 不是 JSON 就用兜底文案：插件可能返回了 HTML 错误页。
    }
    throw new PluginUnavailableError(code, message)
  }

  return {
    status: resp.status,
    contentType,
    body,
    isHTML: contentType.includes('text/html'),
  }
}
