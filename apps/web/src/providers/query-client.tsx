import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'

/**
 * react-query 的根 Provider。
 *
 * 客户端实例放在 state 里：每次渲染都 new 一个 QueryClient 会把缓存清空，
 * 表现为「列表数据莫名其妙自己刷了一轮」。
 */
export function QueryProvider({ children }: { children: ReactNode }) {
  const [client] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: {
            // 重试一次：后端抖动值得重试，但连不上就别把页面卡在骨架屏上。
            retry: 1,
            // 窗口聚焦不重取：列表页切回来就刷一次，用户会看到内容跳一下。
            refetchOnWindowFocus: false,
            staleTime: 30_000,
          },
        },
      }),
  )

  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}
