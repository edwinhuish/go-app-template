import { Button } from '@/components/ui/button'
import { useNavigate } from 'react-router'

/** 404 页。路由没匹配上时展示。 */
export function NotFoundPage() {
  const navigate = useNavigate()
  return (
    <div className="flex min-h-screen flex-col items-center justify-center gap-4 p-6 text-center">
      <p className="text-4xl font-semibold">404</p>
      <p className="text-sm text-muted-foreground">页面不存在，或者已经被移走了。</p>
      <Button onClick={() => navigate('/')}>回到首页</Button>
    </div>
  )
}
