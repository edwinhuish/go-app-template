# apps/web — 前端开发规范

本文件是**前端规范的唯一正本**，只管 `apps/web/` 下的改动。目标不是描述项目，
而是约束改动：照着做，改出来的页面和现有的看起来像一个人写的。

**本文件自包含**：只描述本目录的约定、结构与用法，不引用任何目录之外的文档——仓库根的说明、
公共契约、`apps/` 下其他子项目的规范都不在这里出现。需要跨项目的信息（接口形状、任务名）
下面直接给出，读这一份就能开工。

## 0. 独立工程约束

- **改代码必须同改本文件。** 本文件写的是「现在长什么样」，不是历史。改到接口形状、目录结构、
  组件约定、任务名时，在同一个提交里更新对应段落：先改代码再想起来补文档，通常就忘了，
  下一个人拿到的是一份错的规范。确实来不及，就在提交说明里写清欠下哪一段、为什么。
- 本地工具链要求 **Node ≥ 20**、**pnpm ≥ 11**（`package.json` 的 `engines`），
  包管理器锁死 `pnpm@12.10.1`（`packageManager` 字段）。用别的包管理器装依赖会得到不同的锁文件。
- 不 import 仓库根或 `apps/` 下其他子项目的代码，也不读它们的文件当配置；与外部只通过 HTTP 交互。
  接口类型由 `types:sync` 从后端契约生成到本目录（见第 5 节），不靠跨目录 import。
- 不依赖本目录之外的任何文件才能构建：`pnpm install && pnpm build` 单独跑必须成功。
- 外部编排方（仓库根的统一入口）按**任务名**调用本目录的 `Taskfile.yml`，所以这些名字要保持：
  `install`（可带 `-- --ci`）/ `dev` / `build` / `types:sync` / `lint` / `fmt` / `clean`。
  单端入口是 `task web:<任务>`，全量入口派发这几个名字，没定义就跳过本端。
  `preview` 仅供本地使用。改名前先确认调用方。
- 根目录有两种调法，都把参数**原样**转进来：`task web:<任务> -- <参数...>`（根 Taskfile 的
  `includes` 直连本目录，参数零解析）、以及全局命令的 `task -d apps/web <任务> -- <参数...>`。
  其中可能有属于其他子项目的开关（例如后端的 `--db=pg`），因此本端的任务只挑自己认识的参数用，
  对不认识的参数**一律忽略、不报错**：`install` 只认 `--ci`，其余任务不读参数。
- `package.json` 的 `version` 字段会被外部发版流程同步写回，**不要删这个字段**，也不要改成别的结构。

## 1. 目录与依赖方向

```
src/
├── api/          接口封装：schema.d.ts（生成物）、client.ts（openapi-fetch + 错误折叠）、
│                  auth.ts / notes.ts（按资源分文件）、plugins.ts（插件路由）
├── components/   layout（外壳）、page（页面级公共块）、ui（无业务语义的小组件）
├── config/       导航等静态配置
├── constants/    常量（分页默认值等）
├── lib/          与框架无关的小工具：cn()、令牌存取
├── pages/        页面，一个目录一页
├── providers/    全局 Provider（react-query）
├── router/       路由表与守卫
├── stores/       轻量客户端状态（zustand）
├── utils/        纯函数（格式化、查询串）
├── App.tsx       挂 providers + 路由
└── index.css     tailwind 入口 + 主题变量
```

依赖方向只能从上往下：`pages → components / api / stores → lib / constants / utils`。
反向 import（比如 `api/` 里 import `pages/`）一定是设计错了；`utils` 与 `lib` 之间不留环。

## 2. 技术栈与选型

| 用途 | 用什么 | 为什么是它 |
|---|---|---|
| 框架 | React 19 + TypeScript + Vite | 开发服务器与构建一体，构建快 |
| 样式 | tailwindcss v4 + shadcn/ui | 样式写在结构旁边；shadcn/ui 是源码进仓库的组件，不是黑盒依赖 |
| 组件 | `components/ui/`（Button / Input / Textarea / Label / Card / Table / Dialog / Badge / Alert / Skeleton） | 页面只用这些，缺组件时照 shadcn 的写法往里加 |
| 图标 | lucide-react | 统一线性图标，别混用别的图标库 |
| 服务端状态 | @tanstack/react-query | 取数、缓存、失效都归它管；页面不再自己写 loading / error 三件套 |
| 表格 | @tanstack/react-table | 列定义与行模型归它管，渲染仍由 React 负责 |
| 表单 | react-hook-form + zod | 校验规则写在 schema 里，提交前先过一遍 |
| 客户端状态 | zustand | 登录态、侧边栏折叠这类跨页面的小状态；不用 Context 传大对象 |
| 提示条 | sonner | 挂在根部，页面卸载也不会丢提示 |
| 请求层 | openapi-fetch | 路径与参数类型来自生成的 schema，接口改名编译期就报错 |

**不预置业务插件式的抽象**：没有第二个调用方的组件、hook、store 不建。
（例如「当前团队」没有接口，就不建 store；等真有团队接口再说。）

## 3. 对接的服务端接口

这一节是本工程依赖的线格式，与 `src/api/schema.d.ts`、`src/api/client.ts` 一一对应；
服务端按它实现，所以它是**兼容性约束**：改这里等于换接口，要先确认服务端。

| 项 | 约定 |
|---|---|
| 前缀 | 业务接口一律挂在 `/api/v1` 下；开发期 Vite 把 `/api` 代理到 `http://127.0.0.1:8080` |
| 鉴权头 | `Authorization: Bearer <token>`，由 `client.ts` 的中间件注入；令牌存 `localStorage` 的 `app_token` |
| 请求 ID | 响应头 `X-Request-ID` 与响应体 `request_id`，排查问题时让用户报这个值 |
| 字段命名 | 一律 `snake_case`，类型直接用生成的，不另起名字 |
| 时间 | RFC3339 字符串（`2026-11-10T09:30:00Z`）；`expires_at` 是 Unix 秒 |

响应体只有一种形状，`client.ts` 负责拆包：

```json
{ "code": 0, "message": "ok", "data": {}, "request_id": "0f3c1a7e9b2d4c55" }
```

- `code === 0` 才是成功；失败时 `data` 省略，`message` 可直接展示给用户。
- `client.ts` 把非 0 折叠成 `ApiError(message, code)`；页面按 `err.code` 分支、`err.message` 展示。
- 令牌在 localStorage，登录态在 `stores/auth.ts`；两者不要各存一份（改一处漏一处，表现为「登录了但请求没带令牌」）。

业务码表（页面分支只按语义写，不要按 HTTP 状态猜）：

| code | HTTP | 含义 | 页面通常怎么处理 |
|---|---|---|---|
| `0` | 200 / 201 | 成功 | — |
| `40001` | 400 | 参数错误 | 展示 `message`（服务端给的校验文案） |
| `40101` | 401 | 未登录 / 登录态失效 | `client.ts` 清令牌，路由层送回登录页 |
| `40301` | 403 | 无权限 | 提示无权限，不要弹登录 |
| `40401` | 404 | 资源不存在（含已删除） | 提示已被删除并刷新列表 |
| `40901` | 409 | 冲突（重名、并发修改） | 提示刷新重试 |
| `42201` | 422 | 请求格式不对（字段缺失 / 格式不符） | 展示 `message`（中文），与 `40001` 同样处理，分支不必区分 |
| `42901` | 429 | 请求过于频繁 | 展示 `message`，按钮短暂禁用 |
| `50001` | 500 | 服务端内部错误 | 通用错误提示 |
| `50301` | 503 | 插件不可用 | 只出现在插件路由：插件装载失败或运行异常，提示稍后重试 |
| `50401` | 504 | 服务端处理超时 | 提示稍后重试 |

分页：请求 `page`（从 1 开始，默认 1）、`page_size`（默认 20，上限 200）、可选 `keyword`（服务端按字面包含匹配，
`%` 与 `_` 不是通配符）；响应 `{ "list": [], "total": 0, "page": 1, "page_size": 20 }`，
`list` 空结果是 `[]` 而不是 `null`。对应生成类型里的 `PageResultNoteItem`。

两条会直接看到的行为，别当成 bug：

- **数据范围由服务端按身份收窄**：普通用户的列表里只会出现自己的记录；读写别人的单条记录一律
  `40401`（不是 `40301`），按「记录不存在」处理即可。
- **登录失败会锁定**：同一用户名连续失败 5 次后 15 分钟内一律 `40301`，锁定期间密码正确也拒绝。
  登录页要把 `message` 原样展示，不要把它当成「角色不够」。
- **登录按 IP 限流**：同一 IP 每分钟超过 20 次登录尝试返回 `42901`。登录页展示 `message` 并把提交
  按钮短暂禁用即可，不要清掉用户已填的内容。
- **`PUT` 是全量覆盖**：省略的字段会被清空，而不是保持原值。表单提交前要把整行数据带上，
  或者先读一次再补全字段——否则「只改标题」会把正文清掉。
- **请求体超过 8MB 返回 `413`**：形状与其它错误一致（`code` 为 `40001`、带 `request_id`），
  所以 `client.ts` 不需要为它写特例。
- **单请求 30 秒超时**：超时回 `50401`，按「稍后重试」处理即可，不要重试到第三次以上。

### 插件路由

插件接口**不在** `/api/v1` 里，也**不在 OpenAPI 里**：响应形状由插件自己决定，没有稳定 schema 可生成。
路径是 `/x/<插件名>/...`，鉴权与业务接口一致。调用走 `src/api/plugins.ts` 的普通 fetch，
并把三种结局分开处理：

| 状态 | 含义 | 页面怎么渲染 |
|---|---|---|
| HTTP 404（业务码 40401） | 插件未安装、已禁用，或路径不匹配 | 空态：提示「插件未安装或路由不存在」 |
| HTTP 503（业务码 50301） | 路由在，但插件装载或运行出了问题 | **统一降级卡片**：展示错误码与文案，带重试按钮；不影响页面其余模块 |
| 其它 | 正常响应 | HTML 用带 `sandbox` 的 iframe 预览；其余按文本展示 |

插件返回的 HTML **一律进 sandbox iframe**（`sandbox="allow-scripts"`，不给 `allow-same-origin`），
不把第三方脚本注入主文档 DOM。

## 4. 硬性约束

- **页面不直接 `fetch`**：业务接口一律走 `api/`（openapi-fetch），令牌注入与错误折叠只写一遍；
  插件路由是例外，因为它不在 OpenAPI 里，走 `api/plugins.ts`。
- **禁止手写与后端响应重复的接口类型**：字段、参数、响应形状都来自 `src/api/schema.d.ts`。
  后端改了接口字段 → 跑 `types:sync` → 编译期就会指出哪里对不上。
- **路径别名只用 `@/`**：`@/*` 在 `tsconfig.json` 的 `paths` 与 `vite.config.ts` 的 `resolve.alias`
  各有一份，缺一边就是「tsc 通过、vite build 报 Could not resolve」。新增别名要同时改两处。
- **令牌只走 `src/lib/token.ts`**：store 与 api 都从这里读，组件里不要直接 `localStorage.getItem('app_token')`。
- **请求路径只写相对路径**：不要硬编码 `http://localhost:8080`（开发走 Vite 代理，部署走网关）。
- **错误是异常**：页面用 `err.message` 展示、`err.code` 分支；不要自己解析响应体里的 `code`。
- **不要新增第二套请求封装、第二套状态库、第二套 UI 组件库**；先用现有的。
- **不 import 仓库根或其他子项目的代码**，也不要读服务端的配置文件当接口定义（只认第 3 节）。
- **不要让本目录的构建依赖目录之外的某个文件或变量**：单独拷出去必须还能 `pnpm install && pnpm build`。

## 5. 类型同步（types:sync）

后端的 OpenAPI 文档是业务接口类型的唯一来源，链路是：

```
后端路由注册 → OpenAPI 文档（openapi.json）→ openapi-typescript → src/api/schema.d.ts
```

- `src/api/schema.d.ts` 是**生成物**：改它会在下次同步时被覆盖。要改类型定义，改后端接口，再重新生成。
- `openapi.json` 是后端契约在本目录的副本，同样由同步刷新，不要手改。
- 单独跑：`task types:sync`（脚本 `scripts/generate-schema.mjs`，可选 `--spec <路径>`）。
  仓库根的 `task types:sync` 会先用后端导出的文档刷新副本，再调这一条。
- 生成物不参与 prettier（`.prettierignore` 已排除），格式由生成器负责。
- 生成类型里字段都是必填的（服务端给响应字段显式标了 required），前端因此不必写防御性判空；
  如果你在生成类型里看到一堆 `?`，那是后端漏标了 required，去后端改。

## 6. 新增一个页面 / 模块的清单

按顺序做，每一步都能单独跑起来：

1. 后端先有接口与契约（不在本工程职责内），然后在仓库根跑 `task types:sync` 刷新类型。
2. `api/xxx.ts`：一个资源一个文件，函数名用动词（`listNotes`/`createNote`），
   参数与返回值用生成类型里的名字。
3. `pages/xxx/index.tsx`：页面组件，默认导出。取数用 `useQuery`，写操作用 `useMutation`，
   成功后 `invalidateQueries` 刷新列表。
4. `router/index.tsx`：需要登录的挂进 `RequireAuth` 包裹的 children。
5. `config/nav.ts`：加菜单项（key 与路由路径一致）。
6. 需要新的公共块时：页面级放 `components/page/`，无业务语义的放 `components/ui/`。

页面骨架照 `pages/notes/index.tsx` 抄：查询条件、数据、弹窗三件套各管各的；
加载态用骨架屏，空态给一句人话，错误态展示 `err.message` 并允许重试。

## 7. 命名

| 对象 | 规则 | 例 |
|---|---|---|
| 页面目录 | kebab-case，入口固定 `index.tsx` | `pages/notes/index.tsx` |
| 组件文件 | PascalCase | `components/layout/AppLayout.tsx` |
| hook / 工具 / api | kebab-case | `api/client.ts`、`utils/format.ts` |
| 类型 | PascalCase，字段 snake_case | 类型直接取自生成文件，不另起名字 |
| 常量 | UPPER_SNAKE | `DEFAULT_PAGE_SIZE` |

## 8. 运行与自检

在本目录执行（不必依赖仓库根的入口）：

```bash
pnpm install               # 安装依赖
pnpm install --frozen-lockfile   # 锁文件与 package.json 不一致直接失败
pnpm run dev               # Vite 开发服务 :5173，/api 与 /x 代理到 :8080
pnpm run types:sync        # 由 openapi.json 重新生成 src/api/schema.d.ts
pnpm run lint              # tsc --noEmit（只检查，不改写）
pnpm run fmt               # prettier --write .
pnpm run build             # 类型检查 + 打包到 dist/
```

pnpm 的运行时锁目录指到本目录的 `.cache/runtime`（`XDG_RUNTIME_DIR`）：pnpm 给「包管理器
引擎 store」加锁时，锁目录放在 `$XDG_RUNTIME_DIR`（桌面环境默认 `/run/user/<uid>`），
那是工作区之外的目录——AI 编码环境（DSH 之类）的文件沙箱里只读，pnpm 会直接失败
（`Failed to open the store operation lock ... Read-only file system`）。
`.cache/` 不入库，删掉不影响构建。要换位置：`task web:lint RUNTIME_DIR=/path/to/dir`。
锁目录在**运行时目录**里、不在 store 里，所以部署侧授权了引擎 store 也解决不了它——
这个重定向要留着。

pnpm 的**引擎 store**（`~/.local/share/pnpm/package-manager-store`，物化 `packageManager`
指定版本的 pnpm 本体）留在默认位置，由部署侧在文件沙箱里一次性授权可写：
它也是工作区之外的目录，沙箱里写不了会得到同样的 "read-only file system"，
而它会被执行（pnpm 本体），所以授权等级与 go 的编译缓存同级。

pnpm 的**依赖 store**（`~/.local/share/pnpm/store/v11`）不授权：那里放的是依赖源码，
可写等于允许改写依赖。代价是沙箱里 pnpm 无法从它硬链接到本工程，会退到仓库根的
`.pnpm-store/`（已 gitignore），即每个工程各存一份依赖。

改动后的连带检查：

- 动了线格式（路径、响应体、码表、分页字段）→ 更新第 3 节，并确认 `types` 与 `client.ts` 同步，
  `pnpm run lint` 必须通过；
- 动了 `vite.config.ts` 的端口或代理 → 确认与服务端监听端口一致；
- 动了 `Taskfile.yml` 的任务名或 `package.json` 的 `scripts` → 确认第 0 节的要求还成立；
- 动了组件或页面 → 跑一遍 `pnpm run lint` 与 `pnpm run build`。

## 9. 不要做的事

- 不要在页面里写「没登录就跳转」的分支（路由层 `RequireAuth` 负责）。
- 不要在 `api/` 里做业务计算（排序、过滤、聚合放页面或 `utils`）。
- 不要在组件里拼 URL、拼查询串（`utils` 里已有纯函数）。
- 不要为「以后可能用到」预留没有调用方的组件 / hook / store；有第二个调用方时再抽。
- 不要在组件里写覆盖 Tailwind 工具类的 CSS；主题色改 `index.css` 里的变量。
- 不要把服务端逻辑搬进前端兜底（前端不负责补服务端缺失的校验）。
- 不要 import 仓库根或其他子项目的代码，也不要读服务端的配置文件当接口定义。
- 不要让本目录的构建依赖目录之外的某个文件或变量：单独拷出去必须还能 `pnpm install && pnpm build`。
