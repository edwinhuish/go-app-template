# 架构与跨端约定

这份文档回答「仓库怎么切、两端在哪交接、改一处要连带改什么」。
**它不写任何一端的编码规范**——那些在各自的工程目录里，见下面的文档地图。

## 1. 全景

```
.
├── apps/
│   ├── server/            Go 服务（huma + gorm）
│   │   ├── AGENTS.md      后端规范正本
│   │   └── docker-compose.dev.yml  本端开发环境容器（dev --db=pg/mysql 拉起）
│   ├── plugins/           插件子项目（TypeScript + esbuild）
│   │   └── AGENTS.md      插件规范正本
│   └── web/               React 管理端（Vite + TS + tailwind/shadcn）
│       └── AGENTS.md      前端规范正本
├── docs/
│   ├── architecture.md    本文件：跨端全景
│   └── contracts/
│       ├── api.md         接口协议与错误码正本（前后端共用）
│       └── plugins.md     插件协议正本（宿主 ↔ 插件）
├── scripts/               全局入口（task-entry.sh、dev-all.sh）与发版、发布流水线的脚本
├── Taskfile.yml           命令总入口：includes 提供 <子项目>:<命令>，8 个全局命令转调脚本
└── VERSION.txt            版本号快照（构建以 git tag 为准，无 .git 时兜底）
```

前后端各自有独立的 `Taskfile.yml`；根目录有两套入口，按**任务名**区分：单端是
`task server:build` 这种命名空间任务（根 `Taskfile.yml` 的 `includes` 直接交给那一端，
根目录不参与、参数零解析），全量是 8 个统一命令（`install` / `build` / `clean` / `dev` /
`lint` / `fmt` / `release` / `test`），由 `scripts/task-entry.sh` 运行时遍历 `apps/*`
把同名任务派发下去，子项目没定义就跳过。7 个业务命令共用同一个循环：不认命令的特殊含义、
不做串联步骤、也不区分串行与并行。本地 `task build` / `task lint` / `task test` / `task fmt`
与 CI 里的编译、vet、单测、gofmt、前端类型检查是同一条链路，不存在「CI 里另有一套命令」。
根目录另有两个只在本仓库里做串联的任务：`task dev:all`（并行启动各端开发环境，
收到 SIGINT / SIGTERM 时统一回收子进程）与 `task types:sync`（同步两条类型链路：
后端 OpenAPI 文档 → 前端 `src/api/schema.d.ts`，后端能力目录 → 插件侧 `.d.ts`）。`apps/` 下每个子项目都是独立工程（可单独拷出、单独构建），依赖方向见下一节。

## 2. 依赖方向：只有「框架 → apps」这一向

`apps/` 下每个子项目都是**独立工程**，不是总框架的模块：

```
总框架（Taskfile.yml、scripts/、.github/workflows/、docs/、VERSION.txt、.gitignore）
   │  允许：框架读取 / 调用 / 引用 apps
   │  禁止：apps 反向读取框架的代码、模块、配置
   ▼
apps/server        apps/web         apps/plugins
      └────✗───────┘   └────✗────────┘  子项目之间也禁止互相引用
```

| 方向 | 允许 | 例子 |
|---|---|---|
| 框架 → apps | 是 | 根 `Taskfile.yml` 的 `includes` 把 `<子项目>:<命令>` 交给那一端；全局命令经 `scripts/task-entry.sh` 调子项目的同名任务；`scripts/release.sh` 写 `apps/web/package.json` 版本号；文档链接到 `apps/` 内文件 |
| apps → 框架 | 否 | 子项目 import 根目录实现；缺了根 `VERSION.txt` / 根变量就构建失败 |
| apps A → apps B | 否 | 前端 import 后端代码；后端读前端 `package.json`；共用一份「两边都能用」的源码目录 |

跨端唯一的合法通道是 HTTP + 契约：前后端之间是 [`contracts/api.md`](contracts/api.md)，
宿主与插件之间是 [`contracts/plugins.md`](contracts/plugins.md)（能力目录 + `/x/<插件名>/...` 路径）。
文档层面同理：本文件与 `README.md` 可以链接到 `apps/` 内的文件，`apps/` 下的文档不反过来链接这里。

三条子项目的判据：

- 把这个目录单独拷到别处，`install` 与 `build` 还能跑通（降级可以，报错不行）；
- 子项目的源码、配置、Taskfile 里不出现 `../../`；
- 子项目的文档里不出现指向目录之外的链接
  （`grep -rn --exclude-dir=node_modules '](\.\./' apps/` 应当无输出）。

细节与「已知软读取」登记表在 [`../AGENTS.md`](../AGENTS.md) 第 3 节，自检命令也在那里。

## 3. 两端的边界

| 边界 | 由谁定义 | 正本位置 |
|---|---|---|
| 接口形状与错误码 | 后端实现、两端共同遵守 | [`contracts/api.md`](contracts/api.md) |
| 字段命名 | 后端 `dto` 的 json tag，前端照抄 | `apps/server/internal/dto` ↔ `apps/web/src/api/schema.d.ts`（生成物） |
| 前端接口类型 | 后端 OpenAPI 文档生成，前端不手写 | `apps/web/src/api/schema.d.ts` ← `apps/web/openapi.json` ← `cmd/openapi` |
| 开发期连通 | Vite 把 `/api` 与 `/x` 代理到 `127.0.0.1:8080` | `apps/web/vite.config.ts` |
| 插件协议与能力目录 | 后端宿主实现、插件侧遵守；目录是唯一事实来源 | [`contracts/plugins.md`](contracts/plugins.md) |
| 插件产物从哪来 | 插件侧打包到 `apps/plugins/dist/`，宿主按 `plugin.dir` 加载 | `apps/plugins` ↔ `apps/server/internal/pluginhost` |
| 部署期连通 | 网关按 `/api` 前缀转发；**必须覆写 `X-Forwarded-For` 为真实来源**（登录按 IP 限流取自它，透传客户端自带值等于可被换桶绕过） | 部署侧（仓库不含网关配置）；前置条件见 [`../README.md`](../README.md)「部署」 |

跨越这条边界的改动只有一种：**契约变更**。它必须在同一个提交里闭合 ——
先改契约文档，再改后端，同一个提交里改前端。流程见契约正本第 7 节。

## 4. 一次请求的跨端链路

以新建一条笔记（`POST /api/v1/notes`）为例：

1. **前端**：页面调 `api/notes.ts` 的 `createNote` → `api/client.ts`（openapi-fetch）
   注入 `Authorization: Bearer` 与 `Content-Type` → `fetch('/api/v1/notes')`。
   路径与字段类型来自生成的 `src/api/schema.d.ts`，前端不另写一份形状。
2. **代理**：开发期 Vite 把 `/api` 转发到 `127.0.0.1:8080`；部署期由网关转发。
3. **中间件**：`RequestID` 生成/透传 `X-Request-ID`，`Recovery` 兜 panic，`AccessLog`
   记结构化日志，`BodyLimit` 给请求体设上限，`RequestTimeout` 给 ctx 加截止时间，
   `Auth` 校验令牌并把 `Principal` 写进 context。
4. **后端**：`handler` 绑定并校验 → `service` 做业务校验与事务选择 → `repository` 写库
   （唯一约束冲突由 `infra/database` 的回调统一翻成 409）。
5. **回程**：handler 只返回业务数据，信封由统一序列化器当场写出
   `{code,message,data,request_id}`。
6. **前端**：`client.ts` 拆包；`code !== 0` 抛 `ApiError`；页面按 `err.message` / `err.code` 处理展示。

错误只在两处翻译：后端 service 返回 `errs.*Error`，handler 把它原样 `return` 出去，
统一错误序列化器再折叠成状态码（非业务错误一律 500，真实原因只进日志）；
前端 `client.ts` 把非 0 的 `code` 折叠成异常。两端都不在业务代码里拼状态码、解析错误码。

同一个动作里还会生成 OpenAPI 文档：路由注册时同步写入 spec，`GET /openapi.json` 与
`GET /docs` 可读（仅非 release 环境暴露）。既是给消费方的接口说明，也让「代码改了文档没改」
这种中间状态不存在。

### 插件请求走另一条链路

插件路由挂在 `/x/<插件名>/...`，不进 `/api/v1`，也不进 OpenAPI（响应形状由插件决定）：

1. **鉴权**：与业务接口同一套中间件；客户端自带的身份头在这里被剥掉。
2. **装载**：宿主按 `plugin.dir` 找到产物，装进一个 QuickJS 虚拟机（纯 Go、零 CGO）。
   装载失败就是 `503`——路由存在但服务不可用；插件没装或被禁用则是 `404`。
3. **执行**：每个插件实例绑定一条专属 worker goroutine，请求带 3 秒上限投递过去；
   死循环由引擎的中断回调抢占，超时回 `504`。
4. **能力调用**：插件调 `ctx.storage.read(...)` 时，宿主按能力目录**二次判权**（挂载期已过滤过一次），
   命中才执行；未授权回 `403`。
5. **回程**：宿主丢弃 `Set-Cookie` 与逐跳头，响应体超过 1MB 按运行故障处理（`503`）。

## 5. 分层

- **后端分层**（`handler → service → repository → model`，依赖单向）：
  落点表、硬性约束、存储与配置约定 = [`../apps/server/AGENTS.md`](../apps/server/AGENTS.md)。
- **前端分层**（`pages → components/api/stores → lib/constants/utils`）：
  目录职责、取数与错误处理、组件与命名 = [`../apps/web/AGENTS.md`](../apps/web/AGENTS.md)。
- **插件宿主**（`internal/pluginhost` 一处收口，业务包不 import QuickJS）：
  权限模型、上下文与响应 = [`../apps/server/AGENTS.md`](../apps/server/AGENTS.md) 的插件宿主一节；
  插件侧的写法 = [`../apps/plugins/AGENTS.md`](../apps/plugins/AGENTS.md)。

分层图与目录职责只写在各自的正本里，本文件不复述——复述就会漂移。
某一端被整体替换（换成别的框架 / 别的工程）时，端级正本要跟着换成新工程的形状，
步骤见 [`../README.md`](../README.md)「替换前端 / 替换后端」。

## 6. 新增一个业务模块的跨端顺序

这是**协作顺序**，不是编码规范；每一步的细则看对应端的正本。

1. 后端 `model`：表结构与索引。
2. 后端 `bootstrap/app.go`：`models` 清单里登记。
3. 后端 `repository` → `dto` → `service` → `handler` → `router`。
4. **契约对齐**：`dto` 定下的字段名同步到 `docs/contracts/api.md`；再跑 `task types:sync`
   把后端契约同步成前端类型（`src/api/schema.d.ts`）与插件侧类型。
5. 前端 `api/` → `pages/` → `router/` → `config/nav.ts`（类型直接用生成物，不另写一份）。
6. 测试：后端至少覆盖 service 的校验分支；前端靠 `tsc` 兜住类型，交互密集的页面再补测试。

示例模块 `Note` 就是这条链路的样板（`apps/server/internal/**/note*.go`、
`apps/web/src/pages/notes`），替换或删除见 [`../README.md`](../README.md) 的占位替换清单。

## 7. 文档地图

| 想知道 | 看 |
|---|---|
| 怎么跑起来、命令、占位替换 | [`../README.md`](../README.md) |
| 怎么把前端 / 后端整端换成别的工程 | [`../README.md`](../README.md)「替换前端 / 替换后端」 |
| 后端怎么改 | [`../apps/server/AGENTS.md`](../apps/server/AGENTS.md) |
| 前端怎么改 | [`../apps/web/AGENTS.md`](../apps/web/AGENTS.md) |
| 插件怎么写、插件 CLI 怎么用 | [`../apps/plugins/AGENTS.md`](../apps/plugins/AGENTS.md) |
| 接口形状、错误码、分页、鉴权 | [`contracts/api.md`](contracts/api.md) |
| 插件协议、能力目录、插件错误码 | [`contracts/plugins.md`](contracts/plugins.md) |
| 改哪端、读哪份、命名规则、自治边界 | [`../AGENTS.md`](../AGENTS.md) |
