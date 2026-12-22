import * as React from 'react'

import { cn } from '@/lib/utils'

/** 骨架屏。加载态用它占位，避免布局跳动。 */
export function Skeleton({ className, ...props }: React.ComponentProps<'div'>) {
  return <div className={cn('animate-pulse rounded-md bg-muted', className)} {...props} />
}
