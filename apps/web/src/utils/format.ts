/**
 * 时间格式化。
 *
 * 只在这里做一次：页面里各写一份 new Date(x).toLocaleString()，
 * 时区、空值与非法值的处理就会各不相同。
 */

/** 把 RFC3339 字符串格式成本地时间；空值与非法值返回 '-'。 */
export function formatDateTime(value?: string | null): string {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '-'
  return date.toLocaleString('zh-CN', { hour12: false })
}
