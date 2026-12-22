import { useQuery } from '@tanstack/react-query'
import { Puzzle, RefreshCw } from 'lucide-react'
import { useState } from 'react'

import { PluginNotFoundError, PluginUnavailableError, pluginFetch } from '@/api/plugins'
import { PageHeader } from '@/components/page/PageHeader'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/**
 * 插件控制台。
 *
 * 插件接口不在 OpenAPI 里（响应形状由插件自己决定），所以这里用普通 fetch，
 * 并把三种结局分开渲染：
 *
 *   - 404：空态——插件没装、已禁用，或路径写错；
 *   - 503：降级卡片——路由在，但插件装载或运行出了问题，
 *     卡片上给出错误码与重试按钮，不影响页面其余部分；
 *   - 其它：正常响应。HTML 走带 sandbox 的 iframe 预览，
 *     不把第三方脚本注入主文档。
 */
export function PluginsPage() {
  const [name, setName] = useState('hello')
  const [path, setPath] = useState('/')
  const [submitted, setSubmitted] = useState({ name: 'hello', path: '/' })

  const query = useQuery({
    queryKey: ['plugin', submitted.name, submitted.path],
    queryFn: () => pluginFetch(submitted.name, submitted.path),
    enabled: false,
    retry: false,
  })

  const notFound = query.error instanceof PluginNotFoundError
  const unavailable = query.error instanceof PluginUnavailableError
  const response = query.data

  return (
    <div>
      <PageHeader
        title="插件"
        description="调用 /x/<插件名>/... 路由：未安装回 404，插件不可用回 503。"
      />

      <div className="grid gap-4 lg:grid-cols-[320px_1fr]">
        <Card>
          <CardHeader>
            <CardTitle className="text-base">请求</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="plugin-name">插件名</Label>
              <Input
                id="plugin-name"
                value={name}
                onChange={(event) => setName(event.target.value)}
                placeholder="hello"
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="plugin-path">路径</Label>
              <Input
                id="plugin-path"
                value={path}
                onChange={(event) => setPath(event.target.value)}
                placeholder="/"
              />
            </div>
            <Button
              className="w-full"
              disabled={query.isFetching}
              onClick={() => {
                setSubmitted({ name: name.trim(), path: path.trim() || '/' })
                void query.refetch()
              }}
            >
              {query.isFetching ? '请求中…' : '发送请求'}
            </Button>
            <p className="text-xs text-muted-foreground">
              模板只带一个演示插件 hello，其余由你自己装（见插件子项目的说明）。
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex-row items-center justify-between space-y-0">
            <CardTitle className="text-base">响应</CardTitle>
            <Button
              variant="ghost"
              size="sm"
              disabled={query.isFetching}
              onClick={() => void query.refetch()}
            >
              <RefreshCw className="size-4" />
              重试
            </Button>
          </CardHeader>
          <CardContent className="space-y-4">
            {notFound && (
              <div className="flex flex-col items-center gap-2 py-12 text-center">
                <Puzzle className="size-8 text-muted-foreground" />
                <p className="text-sm font-medium">插件未安装或路由不存在</p>
                <p className="text-sm text-muted-foreground">
                  宿主对未安装、已禁用或路径不匹配的插件统一回 404（40401）。
                </p>
              </div>
            )}

            {unavailable && query.error instanceof PluginUnavailableError && (
              <Alert variant="destructive">
                <AlertTitle>插件不可用（{query.error.code}）</AlertTitle>
                <AlertDescription className="space-y-3">
                  <p>{query.error.message}</p>
                  <p className="text-xs opacity-80">
                    插件装载失败或运行异常时宿主回 503（50301）。这是运行故障，不是路由不存在：
                    前端照常显示这个降级卡片，其余模块不受影响。
                  </p>
                  <Button size="sm" variant="outline" onClick={() => void query.refetch()}>
                    重试
                  </Button>
                </AlertDescription>
              </Alert>
            )}

            {query.isError && !notFound && !unavailable && (
              <Alert variant="destructive">
                <AlertTitle>请求失败</AlertTitle>
                <AlertDescription>
                  {query.error instanceof Error ? query.error.message : '未知错误'}
                </AlertDescription>
              </Alert>
            )}

            {response && response.isHTML && (
              <iframe
                title="插件预览"
                srcDoc={response.body}
                // sandbox 不给 allow-same-origin：插件页面与主应用不同源，
                // 拿不到主应用的 DOM 与存储。allow-scripts 只保留脚本执行，
                // 插件需要的接口仍走同源的 /x/... 路径。
                sandbox="allow-scripts"
                className="h-96 w-full rounded-md border bg-white"
              />
            )}

            {response && !response.isHTML && (
              <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded-md border bg-muted/40 p-3 text-xs">
                {response.body}
              </pre>
            )}

            {!response && !notFound && !unavailable && !query.isError && (
              <p className="py-12 text-center text-sm text-muted-foreground">
                填好插件名与路径后点「发送请求」。
              </p>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  )
}
