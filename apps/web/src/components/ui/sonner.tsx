import { Toaster as Sonner } from 'sonner'

import { cn } from '@/lib/utils'

/**
 * 全局提示条。
 *
 * 用 sonner 而不是自己写 ToastProvider：提示条要挂在应用根部，
 * 而页面组件随时可能被卸载——自研实现最容易在卸载时丢掉提示。
 */
export function Toaster() {
  return (
    <Sonner
      position="top-right"
      toastOptions={{
        classNames: {
          toast: cn('group border bg-background text-foreground shadow-lg'),
        },
      }}
    />
  )
}
