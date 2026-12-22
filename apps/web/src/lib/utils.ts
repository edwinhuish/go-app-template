import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'

/**
 * 合并 class 名。
 *
 * clsx 处理条件类名，tailwind-merge 负责让后面的类覆盖前面的同名工具类——
 * 没有它，`px-2` 和 `px-4` 会同时留在 class 里，胜负取决于样式表顺序，
 * 而不是调用方写的顺序。
 */
export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}
