# apps/server — 后端开发规范

本文件是**后端规范的唯一正本**，只管 `apps/server/` 下的改动。目标不是描述项目，
而是约束改动：照着做，改出来的代码和现有的看起来像一个人写的。

**本文件自包含**：只描述本目录的约定、结构与用法，不引用任何目录之外的文档——仓库根的说明、
公共契约、`apps/` 下其他子项目的规范都不在这里出现。需要跨项目的信息（对外接口形状、任务名）
下面直接给出，读这一份就能开工。

## 0. 独立工程约束

- **改代码必须同改本文件。** 本文件写的是「现在长什么样」，不是历史。改到接口形状、分层位置、
  配置项、任务名、目录结构时，在同一个提交里更新对应段落：先改代码再想起来补文档，通常就忘了，
  下一个人拿到的是一份错的规范。确实来不及，就在提交说明里写清欠下哪一段、为什么。
- 本地工具链要求 **Go ≥ 1.27**（`go.mod` 的 `go` 指令是 `1.27.0`，构建镜像用 `golang:1.27-alpine`）；
  低于这个版本的工具链会直接拒绝构建，不要为了兼容旧环境回退 `go.mod`。
- 不 import 仓库根或 `apps/` 下其他子项目的代码，也不读它们的文件当配置；与外部只通过 HTTP 交互。
- 不依赖本目录之外的任何文件才能构建：`task install && task build` 单独跑必须成功。
  版本号以 git tag 为准（`git describe --tags --dirty`），这是首选来源：有未提交改动会带
  `-dirty`，tag 之后有提交会带 `-N-g<sha>`，产物不会把开发中的代码谎报成发布版。
  无 `.git` 时（单独拷出去、打镜像）退到仓库根的 `VERSION.txt` 快照，再不行退化为 `dev`；
  也可用 `task build APP_VERSION=1.2.3` 显式覆盖。这三处降级都是「缺失即降级」，构建照常。
  唯一的软读取：`Taskfile.yml` 会把仓库根的 `VERSION.txt` 当版本号兜底读一次，
  读不到就退化为 `dev`（构建照常，只是产物自证 `dev`）。新增类似读取必须遵守同一条：缺失即降级。
- 外部编排方（仓库根的统一入口）按**任务名**调用本目录的 `Taskfile.yml`，所以这些名字要保持：
  `install`（可带 `-- --ci`）/ `build` / `dev` / `test` / `lint` / `fmt` / `clean`，
  外加两条类型链路的源：`types`（打印插件能力目录，供插件侧生成类型）、
  `openapi`（输出 OpenAPI 文档，供前端生成接口类型）。
  单端入口是 `task server:<任务>`，全量入口派发这几个名字，没定义就跳过本端。
- 根目录有两种调法，都把参数**原样**转进来：`task server:<任务> -- <参数...>`（根 Taskfile 的
  `includes` 直连本目录，参数零解析）、以及全局命令的 `task -d apps/server <任务> -- <参数...>`。
  其中可能有属于其他子项目的开关，因此本端的任务只挑自己认识的参数用，
  对不认识的参数**一律忽略、不报错**（`install` 只认 `--ci`，`dev` 认 `--db=*` / `--once` / `--down`，
  其余任务不读参数）。参数值本身写错（如 `--db=oracle`）仍然报错——那是本端自己的开关。
  `run`、`tidy`、`tool:air` 只在本地使用（`task -d apps/server <任务>` 或 `task server:<任务>`）。
  改名前先确认调用方。
- 本端开发环境需要的容器由本端自己负责：编排文件是本目录根的 `docker-compose.dev.yml`，
  由 `dev -- --db=pg` / `dev -- --db=mysql` 在使用前拉起。不要指望仓库根去启动容器。

## 1. 对外接口约定

这一节是本服务对外的承诺，消费方照它对接，所以它是**兼容性约束**：改动等于破坏性变更。

| 项 | 约定 |
|---|---|
| 前缀 | 业务接口一律挂在 `/api/v1` 下 |
| 方法 | 只用 `GET` / `POST` / `PUT` / `DELETE` |
| 鉴权头 | `Authorization: Bearer <token>`；缺失或失效返回 401 |
| 请求 ID | 中间件生成或透传，响应头 `X-Request-ID` 与响应体 `request_id` 一致 |
| 字段命名 | json 一律 `snake_case` |
| 时间 | `time.Time` 序列化为 RFC3339；「业务日期」存本地日历日的 UTC 零点（不带时分秒）；令牌过期 `expires_at` 用 Unix 秒 |

响应体只有一种形状：

```json
{ "code": 0, "message": "ok", "data": {}, "request_id": "0f3c1a7e9b2d4c55" }
```

- `code = 0` 表示成功（HTTP 200，新建 201）；失败时 `data` 省略。
- **兜底响应不套信封**：未注册的路径回 `404`、路径存在但方法不对回 `405`（带 `Allow`），
  两者都是 `text/plain`。它们不是业务接口，所以不占用码表，也不要改成信封形状。
- `message` 是给人看的文案，消费方可直接展示；成功时恒为 `ok`（新建也是 `ok`，
  201 与 200 的差别看状态码，不看文案）。
- HTTP 状态码**只由业务码推导**：取 `code / 100` 的前三位。handler 不为某个错误单独挑状态码。

业务码表（新增码的前三位必须与 HTTP 状态一致，且只在 `internal/pkg/errs` 定义，不写字面量）：

| code | HTTP | 语义 |
|---|---|---|
| `0` | 200 / 201 | 成功 |
| `40001` | 400 | 参数错误 / 业务校验不通过（service 给文案） |
| `40101` | 401 | 未登录或登录态失效 |
| `40301` | 403 | 已登录但无权限 |
| `40401` | 404 | 资源不存在（含已软删除） |
| `40901` | 409 | 唯一约束、乐观锁命中 0 行、状态不允许流转 |
| `42201` | 422 | 框架级校验失败（字段缺失/格式不符、path 参数非法、query 类型错误；框架给中文文案） |
| `42901` | 429 | 请求过于频繁（同一 IP 的登录尝试超过阈值） |
| `50001` | 500 | 内部错误（非业务错误统一折叠，真实原因只进日志） |
| `50301` | 503 | 插件不可用（产物装载失败、运行时异常、响应体超限） |
| `50401` | 504 | 请求处理超时（ctx 截止时间到） |

两条**不占码表**但必须知道的失败：请求体超限是 `413`（`code` 仍为 `40001`，形状与其它错误一致、
带 `request_id`），非 JSON Content-Type 是 `400`（同 `40001`，不透出 415）。单请求超时是
`504`（`50401`）。请求体上限 8MB、超时 30s，是常量，不可配置——改这两个数等于改对外行为，要同步契约。

分页：

| 入参 | 默认 | 上限 | 说明 |
|---|---|---|---|
| `page` | 1 | — | 非法值（含非数字）归 1 |
| `page_size` | 20 | 200 | 非法值（含非数字）归默认，超上限截断 |
| `keyword` | 空 | — | 各资源自行解释是否使用；用到的资源一律按**字面包含**匹配，`%` 与 `_` 不作通配符 |

响应 `{ "list": [], "total": 0, "page": 1, "page_size": 20 }`；`list` 空结果是 `[]` 而不是 `null`。

乐观锁（可选）：更新接口回传读到的 `updated_at` 原值，服务端据此判冲突；不传则退化为最后写入者获胜。

### 资源可见范围与登录锁定

这两条是行为承诺，前端能直接感知，改动按契约变更处理：

- **按身份隔离的资源**（当前是 `/api/v1/notes`）：管理员可见全部；其他角色只能看到自己创建的
  记录，请求里带了别人的 `owner_id` 也不会放开。越权访问单条记录返回 **404（40401）而不是
  403**——403 等于确认「这条 id 存在」，连续试就能数出别人的数据量。
- **登录失败锁定**：同一用户名连续失败达到 5 次后，15 分钟内一律返回 `40301`，期间不再比对
  密码；登录成功清零计数。它是「真拒绝」而不是「事后换文案」，否则爆破速率一点不会降。
  清零失败（缓存删除报错）不把登录翻成 500——令牌已经签出——但会重试一次并打一条 warn：
  那条日志意味着该账号可能在窗口期内被误锁。
- **登录按 IP 限流**：同一 IP 对 `/api/v1/auth/login` 超过 20 次/分钟返回 `42901`
  （`middleware.RateLimit`，计数走 `cache`）。两者互补：账号锁定限「猜同一个账号」，
  IP 限流限「换着用户名刷」——后者每个账号只错一次，账号锁定一次都不会触发，CPU 却被打满。
  **IP 取自 `X-Forwarded-For` 第一段，客户端可伪造**，所以部署时入口（nginx/网关）必须把它
  覆写成真实来源（`proxy_set_header X-Forwarded-For $remote_addr;`）；漏了只影响 CPU 保护，
  账号锁定仍然有效。这是部署侧的前置条件，代码不做兜底。
- **`PUT` 是全量覆盖**：省略 `content` 等于清空它。`omitempty` 只影响序列化，不影响反序列化，
  所以「没传」与「传空串」在服务端无法区分；要局部更新得先读后写，或另开 `PATCH`。
- **账号目录仅管理员可读**：`GET /api/v1/users` 返回全部账号 `UserItem[]`（不分页），
  路由挂 `adminOnly`（`Auth` + `RequireAdmin`），非管理员 `40301`、未登录 `40101`。
  只读是有意的：账号创建与改密由种子数据完成，真有运营写需求时再单开接口。
  `UserItem` = `UserInfo`（`id` / `username` / `nickname` / `role`）+ `status`（`1` 启用 / `0` 停用），
  `password` 任何情况下都不出口（`json:"-"`）。

**改了 `internal/dto` 的字段名或 `internal/pkg/errs` 的码，就是在改这份承诺**：同一个提交里更新本节，
并在提交信息里点名「对外接口变更」，让消费方知道要跟。

### 自描述文档

OpenAPI 文档由路由注册同一处生成，不手写 yaml、不提交静态产物：

| 项 | 说明 |
|---|---|
| 生成时机 | 注册路由时同步写入 spec。加一条路由就多一条文档，不存在「代码改了文档没改」 |
| 访问入口 | `GET /openapi.json`（文档本体）、`GET /docs`（可交互页面） |
| 暴露条件 | 仅 `http.mode != release` 且 `app.env != prod`。生产不注册这两个路由，对外接口集合与无文档时一致 |
| 字段约束 | dto 的 huma schema 标签（`required`/`minLength`/`maxLength`/`enum`）由 huma 读出生成校验 schema，请求方向运行时校验与文档同源 |
| 必填 | 请求字段由 schema 标签 `required:"true"` 显式声明；响应字段一律显式 required（见 `humaframe.Envelope`） |
| 失败响应 | 路由选项里用 `humaErrResponse(400, 401, ...)` 逐条声明（`noteErr` 收口公共部分），文案取自本节码表；全部指向 `ErrorBody` 组件 |

写请求结构体时有一条容易踩的：**schema 标签里没有 `required:"true"` 的字段，json 标签必须带
`omitempty`**。
不带的话文档会把它标成必填，而实际不传也能通过——文档比没有文档更容易误导人。
这类结构体只在请求方向使用，加 `omitempty` 不改变对外线格式。

### 插件路由与插件宿主

插件路由挂在 `/x/<插件名>/...` 下，**不在 `/api/v1` 里**，也**不进 OpenAPI**：响应形状由插件
自己决定，不是业务接口。

| 项 | 约定 |
|---|---|
| 前缀 | `/x/<插件名>/...`；插件名之后的路径原样交给插件（插件看到的路径以 `/` 开头） |
| 鉴权 | 与业务接口一致：`Authorization: Bearer <token>`，缺失或失效回 `401`（`40101`） |
| 响应 | 插件返回 `{status?, headers?, body?}`；`body` 是字符串时原样输出，是对象时按 JSON 编码。宿主丢弃 `Set-Cookie` 与逐跳头 |
| 上限 | 响应体 ≤ 1MB、单次请求 3 秒——都是常量，不可配置 |
| 失败码 | 未安装 / 已禁用 / 路径不匹配 → `404`（`40401`）；装载或运行异常、响应体超限 → `503`（`50301`）；调用未授权能力 → `403`（`40301`）；超时 → `504`（`50401`） |

`404` 与 `503` 的分工是刻意的：前者说「这条路由不存在」，后者说「路由在，但服务不可用」。
前端与监控据此区分「地址写错了」与「插件坏了」，所以别把两者合并成一个码。

插件跑在宿主进程内的 QuickJS 虚拟机里（免 CGO 的纯 Go 实现 `modernc.org/quickjs`）。
**所有 VM 交互只发生在 `internal/pluginhost`**：业务包不 import QuickJS，service / handler /
repository 都不知道插件的存在。

宿主侧的硬约束（都收在 `internal/pluginhost`，不散到别处）：

| 约束 | 做法 |
|---|---|
| 单 goroutine 亲和 | 每个插件实例绑定一条专属 worker goroutine，所有 VM 交互都在那条 goroutine 上发生；卸载或重载时成对释放 VM 与句柄 |
| 执行时限 | 单次请求 3 秒；引擎的中断回调与宿主看门狗两道一起兜，同步死循环会被抢占 |
| 内存 | 单个 VM 64MB 上限 |
| 身份 | 客户端自带的 `X-User-Id` / `X-User-Name` / `X-User-Role` / `X-Team-Id` 先剥掉，再注入登录态里的可信身份 |
| 能力判权 | 能力目录是唯一事实来源：挂载期过滤 + 调用期二次判权，逐条精确匹配，不支持通配符 |

能力目录在 `internal/pluginhost/capabilities.json`（随宿主编译进二进制），当前只登记
`storage`（`storage.read` / `storage.write`，单值 ≤ 64KB，按插件隔离）；`fs` / `exec` /
`websocket` 是保留字，没有登记任何动作，一律拒绝。

插件产物从 `plugin.dir` 目录加载（默认 `data/plugins`，是**运行期配置**，不是编译期依赖；
目录不存在不是错误，此时插件路由一律回 `404`，服务照常启动）。
开发期把 `PLUGIN_DIR` 指到插件产物的输出目录即可（`task dev:all` 会自动指过去），
再打开 `plugin.hot_reload` 就会定期检查目录、产物变了自动重载。

## 2. 先确认改的是哪一层

| 你要做的事 | 落点 | 不要碰 |
|---|---|---|
| 加一个表 / 字段 / 索引 | `internal/model` | handler、dto |
| 加一条查询 | `internal/repository`（接口 + 实现） | service 里的 SQL |
| 加业务规则、状态流转、事务 | `internal/service` | repository 里的 if 判断 |
| 加接口参数、响应字段 | `internal/dto` | 直接改 model 的 json tag |
| 加路由 / 中间件 | `internal/server` | handler 里拼状态码 |
| 加连接、缓存、日志实现 | `internal/infra` | service 里 new 客户端 |
| 加插件能力 / 改插件协议 | `internal/pluginhost` | 业务包（service、handler 不得 import QuickJS） |

依赖方向只能从上往下：

```
handler ──> service ──> repository ──> model
              │             │
              └──> infra    └──> pkg（errs / response / dialect / role，叶子包）
                 │
                 └──> ctxs（请求级上下文：request_id + 登录身份，中立包）
```

`ctxs` 不属于任何一层：handler、service、middleware 都读它，它自己不 import 上面任何一层
（也不 import `model`、`service`），否则就成环。

`pkg` 里放的是**被多个层共用、又不属于任何一层**的纯判断与常量。角色就是这种：
`pkg/role` 定义 `Admin`/`User` 与 `SeesAllData`，service 判数据范围、`ctxs.Principal.IsAdmin`
判能不能进管理端接口，两边用同一份定义。别把它塞回 `model`——那会让 HTTP 层为了比较一个
字符串去 import ORM，换持久化实现时 `ctxs` 也得跟着改。

反向 import 一定是设计错了：要么这段逻辑放错了层，要么该用 Option 注入。

## 3. 硬性约束

- `dto` 不 import `model`；互转写在 service 的 `toXxxItem` 里。
- `service` 不 import HTTP 框架（huma / `net/http`）；要当前用户，用 `ctxs.ActorFrom(ctx)`。
  `service` 只从 `ctxs` 取身份这一项，自己的代码里不出现任何 HTTP 类型。
  （`internal/ctxs` 里的 `RequestInfo` 用到了 `*http.Request`——它是「组装失败响应所需信息」
  的唯一位置，与 `request_id` 存在同一个包；`service` 不调用它，这条 HTTP 依赖不进业务代码。）
- **`ctxs` 不 import `model`**：身份只带角色字符串，判断走 `pkg/role`。想图省事写
  `p.Role == model.RoleAdmin`，就等于把整个持久化层拖进传输层。
- **请求级数据只有一家**：`request_id` 与登录身份的 key、类型（`ctxs.Principal`）、读写，
  以及失败响应要用的 `RequestInfo` 组装，都在 `internal/ctxs` 同一个包。中间件只负责
  「算出来 + 放进去」，不定义 key、不提供读取函数。该包是中立层，不 import 任何分层包。
  （`repository/tx.go` 的 `txKey` 是事务句柄，不出本包，不属于这一条。）
- 身份只存一份（`ctxs.WithActor`），读取一律 `ctxs.ActorFrom`。存两份的后果是同一个请求
  有两个身份来源，忘写一个就表现为「身份凭空消失」，只能运行时才发现。
  身份类型不在 `service` 里再定义一份：`ctxs` 也不能反过来 import `service`，会成环。
- **`pkg/response` 不读 context**：它只按给定值拼失败响应，`request_id` 由调用方从
  `ctxs` 取来传进 `response.Fail`。pkg 是叶子包，读了就得反向依赖 internal。
- `repository` 不返回 dto；也不 import `service`。
- `internal/pkg/*` 不 import `internal` 其它包（`pkg` 是叶子）。
- **业务包不 import QuickJS**：`modernc.org/quickjs` 只出现在 `internal/pluginhost`，
  service / handler / repository 都不知道插件的存在。要给插件加能力，改宿主，不改业务层。
- **错误只走 `internal/pkg/errs`**：service 返回 `errs.BadRequest/ErrNotFound/...`，
  handler 直接 `return` 这个错误，由 `humaframe.Register` 的 wrap 翻成信封错误（`envelopeError`
  实现 `huma.StatusError`，状态码由业务码推导）；不要自己挑状态码、不要自己写 JSON。
  框架自己抛出的错误（huma 的校验 422、绑定 400、超限 413 等）由
  `humaframe.InstallErrorMapping` 按状态码映射成业务错误——那里是「错误是什么」的唯一入口。
  别把 `NewErrorWithContext` 的覆写改回默认：框架错误会落到默认的 RFC7807 形状，400 被折成别的样子。
- **不静默吞错**：`_ = err` 只允许出现在「这一步失败不影响本次结果」的地方，且同一处必须
  留下 `Warn` 及以上的日志，带上出错的 key 与原始错误。吞错的代价不是这次请求，而是下一次
  才发作的症状（例如登录成功但计数没清，用户下次立刻被锁），到那时日志里什么都没有就没法查。
  能重试且代价小的（一次缓存删除）先重试，仍失败再记日志。
- **handler 只返回业务数据**：签名是 `(context.Context, *输入结构体) (*输出结构体, error)`，
  输出结构体的 `Body` 字段固定为 `*humaframe.Envelope[载荷类型]`（编译期由 `humaframe.Register` 钉住）。
  **载荷类型必须写具体类型**（`Envelope[dto.NoteItem]`），不能是 `Envelope[any]`：huma 反射 Output 类型
  生成响应 schema，写 any 会让文档里的 `data` 变成无类型对象——前端拿不到字段形状，
  那等于把契约挪到前端手写一遍。
  信封、`request_id`（transformer 写入）与状态码（`DefaultStatus`，新建 201）由 humaframe 统一处理。
- **成功信封改了要同时改文档**：huma 按 Output 类型生成 schema，成功响应的 `Body` 都是
  `*humaframe.Envelope[T]`，schema 与真实响应天然同源；失败响应统一指向 `ErrorBody` 组件
  （`installErrorSchema`）。漂移不报错，只会让文档失真；`internal/server/access_test.go` 的
  `TestOpenAPISuccessEnvelope` / `TestOpenAPIErrorSchema` 兜这两条。
- `response.Fail` 只给中间件用——它们在 huma 的解析+handler 流程之外，拿不到 handler 的
  返回值，只能自己写响应。
- **每个对外函数带 `ctx context.Context`** 并一路传到底：超时与取消靠它传导到驱动层。
- **软删除用 `model.DeletedAt`**，唯一索引把 `deleted_at` 排进去（`priority` 见 `model/user.go`）。
- **跨表写入用 `repository.TxManager`**，不要在 service 里手写 `db.Begin()`。装配产物是
  `bootstrap.App.Tx`：接业务时把它当构造参数或选项传给需要多处落库的 service，
  仓储方法会自动加入同一个事务（它们从 ctx 取连接）。示例服务都是单表写入，所以启动路径上
  没有它的调用点——但它是**交出来的**，不是构造完就丢。

### 日志

- 统一用标准库 `log/slog`，不引第三方日志库；格式与落盘由 `internal/infra/logger` 收口。
- **service 层的 logger 是可选依赖**，用 Option 注入：`WithXxxLogger(l *slog.Logger)`。
  通用形状 `Option[T]` 只在 `internal/service/service.go` 定义一次，各服务用类型别名
  （`type XxxOption = Option[xxxService]`）复用，不要再写第二套 Option 机制。
- 构造函数里默认 `log: slog.Default()`；**不需要日志的服务就不要留这个字段**——
  「只赋值不读的 logger」是死代码，staticcheck 会点名。
- 打日志用**结构化键值**，不要用 `fmt.Sprintf` 拼进消息：
  `s.log.Info("用户登录", "user_id", user.ID, "username", user.Username)`。
  键名用 snake_case，与配置、契约字段一致。
- 日志级别语义：`Error` = 需要人介入的异常（多为不影响本次响应的失败）；
  `Warn` = 已降级处理但值得留痕（如登录计数清零失败）；`Info` = 关键业务动作（登录、创建）。
  handler / server 层的请求日志由中间件负责，业务代码里不重复打「进来了/出去了」。

### 错误包装

- **service 返回 `*errs.Error`，repository 可以返回普通 error**：仓储层用
  `fmt.Errorf("查询示例列表: %w", err)` 加上下文并保留底层错误；service 判断失败
  用 `errors.Is/As` 或 `errs.From(err)`，拿到业务码就原样 `return`，拿不到才决定
  折叠成哪个业务错误。不要为了「好看」在仓储层包 `errs.*`——那是 service 的职责。
- 需要保留底层错误供日志追溯时用 `errs.Wrap(err, code, msg)`；换文案用
  `errs.ErrConflict.WithMsg("标题已存在")`——**不要改包级错误变量的 Msg**，
  那会污染其它调用点（这些变量是共享的）。
- 错误链要能 `errors.Is` 穿透：`*errs.Error` 实现了 `Unwrap`，包装时用 `%w`
  而不是 `%v`，否则唯一约束 → 409 的统一翻译（`infra/database` 的回调）会失灵。

## 4. 新增一个模块的清单

按顺序做，每一步都能单独编译：

1. `internal/model/xxx.go`：字段、索引、`TableName()`。
2. `internal/bootstrap/app.go` 的 `models` 切片里登记（漏了会在首次写入时报 no such table）。
3. `internal/repository/xxx.go`：接口 + 实现；通用 CRUD 用嵌入的 `Base[T]`，只写独有查询。
4. `internal/dto/xxx.go`：`XxxItem`（响应）、`XxxCreateRequest`/`XxxUpdateRequest`（入参，带 huma schema 标签
   `required`/`minLength`/`maxLength`；非必填字段 json 加 `omitempty`）、`XxxListQuery`（嵌入 `PageQuery`）。
5. `internal/service/xxx.go`：接口 + `NewXxxService` + `XxxOption`；业务校验、事务、模型↔契约。
6. `internal/handler/xxx.go`：输入是平铺结构体（`Body` 字段 + path/query/header 标签）→ 调 service →
   **直接返回业务数据**（输出 `Body` 固定 `*humaframe.Envelope[载荷类型]`）。校验在 huma 解析阶段按 schema
   标签完成；不要在这里包信封，也不要挑状态码。
7. `internal/server/router.go`：用 `humaframe.Register(api, huma.Operation{...}, handler)` 注册
   （信封由签名约束，不用逐条包装；新建设 `DefaultStatus: http.StatusCreated`），失败码用
   `humaErrResponse(...)`/`noteErr(...)` 逐条声明，鉴权操作加 `Security` + `humaAuthMW`；
   管理端换成 `adminOnlyMW`。
   漏 `secured` 会把需要登录的接口变成公开接口，且不会报错——由 `internal/server/access_test.go`
   兜住，所以别删那个文件。
8. 测试：至少覆盖 service 的校验分支；仓储的特殊查询补集成测试。
9. 第 4 步定下的字段名，就是第 1 节那份对外承诺的一部分：改名按破坏性变更处理。

本目录只有 Go 服务：页面、请求封装、前端构建都不在这里，也不为了迁就某个消费方在服务端加展示逻辑。

### 测试怎么写

- **分层与套路**：service 的测试用假仓储（手写 struct 实现接口，如 `fakeUserRepo`），
  不连数据库，覆盖「只有异常输入才走得到」的分支；repository 的测试用
  `repository_test` 外部包 + 真 SQLite fixture，覆盖语义性的查询行为。
  handler 不单独写测试——它薄到只剩转发，信封与路由行为由 `internal/server` 的测试兜住。
- **测试文件开头写一段「为什么值得测」**：这是本目录的惯例。漏掉的行为不报错、
  只在生产发作（如 keyword 转义漏了只会让「搜 %」返回整张表），注释要把这条链写清，
  后来者才知道删它会失去什么。
- **service 测试注入 `WithXxxLogger(slog.New(...))` 落到 `bytes.Buffer`**，
  需要断言「降级路径确实留了痕」时直接读 buffer。
- **驱动相关用例默认跳过、环境变量触发**（`APP_TEST_DRIVER` / `APP_TEST_REDIS_ADDR`），
  本地起一次性容器跑法见第 8 节；不要把容器写进常规 `task test`。

## 5. 数据与存储约定

| 主题 | 约定 |
|---|---|
| 主键 | `uint` 自增，`Base` 提供 |
| 软删除 | `soft_delete` 的整数标记（0 = 未删），唯一索引把 `deleted_at` 排进去，实现「未删才唯一」 |
| 表名 | 显式 `TableName()`；系统表 `sys_`、业务表 `biz_` |
| 时间 | 一律 `time.Time`；「业务日期」存本地日历日的 UTC 零点——带时分秒会让「同一天」各自成一条，也容易在存成 UTC 后跨时区退到前一天 |
| 分页 | 统一 `repository.Pagination` + `dto.PageResult`，参数归一化走 `PageQuery.Normalize` |
| 乐观锁 | 更新时把 `updated_at` 放进 fields（键为 `repository.FieldUpdatedAt`），命中 0 行则 409 |
| 事务 | 跨仓储写入用 `repository.TxManager.Transaction`（装配后是 `bootstrap.App.Tx`），仓储按 ctx 自动加入；回滚/提交/嵌套三条语义由 `internal/repository/tx_test.go` 钉住 |
| 多库支持 | 上层永远拿 `*gorm.DB`；驱动差异只在 `infra/database` 与 `pkg/dialect` 里消化 |

缓存键的命名空间**只在 `internal/infra/cache` 定义**（`KeySession` / `KeyLoginFail` /
`KeyRateLimit`），不要在业务包里再写 `"session:"` 这类字面量——共用一套 Redis 时，重名或漏改
只会在生产上以「限流把会话踢掉」这种形式暴露。实际键 = `cache.prefix`（配置注入）+ 命名空间 + 业务标识：

| 键前缀 | 后缀 | 用途 | TTL |
|---|---|---|---|
| `cache.KeySession` | 令牌 JTI | 登录会话，登出即失效 | 令牌有效期（`jwt.expire`） |
| `cache.KeyLoginFail` | 用户名 | 登录失败计数，达阈值即锁定 | `jwt.login_fail_window` |
| `cache.KeyRateLimit` | `scope:调用方标识` | 限流滑动窗口（当前 scope 为 `login`） | 由 `middleware.RateLimit` 的窗口参数决定 |

「换存储不改代码」是这个工程的前提：`database.driver` 改成 `postgres` / `mysql` / `sqlite`，
`cache.driver` 改成 `redis` / `memory`，业务层零改动。改完至少跑一次 `task test`，再接真实库验证。

## 6. 配置与密钥

加载库：`viper`（类型安全读取 yaml）+ `godotenv`（读 `.env`），入口是 `internal/config.Load(dir, prefix)`。
`cmd/server` 用 `-config-dir` 指定**查找基准目录**（默认 `.`，即进程当前目录）。

**加载源三选一，按以下顺序命中即停**：

1. 单文件 `./configs.yml`（或 `configs.yaml`）；
2. 目录 `./configs/`（内含任意 `*.yml`），按模块拆分加载；
3. 都没有 → 在 `./configs/` 下**按基线生成** 6 个模块文件，再按 2 加载。

**配置按模块拆分**，每份只管一个模块（仓库**直接入库这些 `.yml`**，不再有 `.example`）：

| 文件 | 模块 |
|---|---|
| `configs/app.yml` | `app.*`（name / env / seed_admin_*） |
| `configs/http.yml` | `http.*` |
| `configs/database.yml` | `database.*`（三种驱动的差异写在注释里：dsn 示例、`params` 语义、端口默认值） |
| `configs/cache.yml` | `cache.*` |
| `configs/jwt.yml` | `jwt.*`（`secret` 刻意留空，可用密钥不入库；`max_login_fail` / `login_fail_window` 决定账号锁定策略，默认 5 次 / 15 分钟，是契约 3.1 节的行为，改动即改对外行为） |
| `configs/log.yml` | `log.*` |
| `configs/plugin.yml` | `plugin.*`（`dir` / `hot_reload` / `reload_interval` / `disabled`） |

`database` 保持**一份文件**：三种驱动的键名一致（`driver/dsn/host/port/user/password/name/params`），
差异只在取值，文件用注释分区写清 SQLite / PostgreSQL / MySQL 各给什么
（`sslmode`、`TimeZone`、`charset` 等）。换库通常只改 `driver` 与连接字段，业务代码零改动。

仓库里的 `configs/*.yml` 是**开箱即用的基线**；本地/环境差异**一律写进 `apps/server/.env` 或环境变量**，
**不要改基线文件**（改了会污染仓库，下次拉代码就冲突）。程序自动生成的是同一份内容
（代码里 `internal/config/baseline.go` 有对应常量，`TestBaselineMatchesRepo` 钉住两者一致）——
所以「仓库里的基线」和「本地生成的」永远不打架。

环境变量优先级**从高到低**：

```
真实环境变量（可带 ENV_PREFIX 前缀）  >  apps/server/.env  >  configs/*.yml（或 configs.yml）  >  内置默认值
```

**变量默认无前缀**，名字就是配置路径（`app` 段并成 `APP_`）：`app.env` → `APP_ENV`，
`http.addr` → `HTTP_ADDR`，`database.dsn` → `DATABASE_DSN`，`cache.memory.save_interval` → `CACHE_MEMORY_SAVE_INTERVAL`。

**前缀只作用于真实环境变量**，`.env` 永远按裸名读取。构建期可加前缀（同一台机器跑多套服务时隔离变量）：

```bash
task build ENV_PREFIX=ORDERS                  # 真实环境变量读 ORDERS_HTTP_ADDR；.env 仍是 HTTP_ADDR
go build -ldflags "-X main.envPrefix=ORDERS" ./cmd/server
```

带前缀的真实环境变量优先，缺失时回退真实环境变量的裸名；`.env` 只认裸名（所以换前缀无需重写 `.env`）。
`app.name` 只是业务标识（日志、默认缓存前缀），**不再推导前缀**，可被 `APP_NAME` 覆盖。

- 列表用逗号分隔，自动去首尾空格与空项：`HTTP_CORS_ORIGINS="https://a,https://b"`。
- `database.params`（map）用 `DATABASE_PARAMS="sslmode=require,TimeZone=UTC"` 覆盖（key=value，逗号分隔）。
- 空字符串视为「未设置」，保持下一级的值——`VAR=${VAR}` 展开成空串不会把生产密钥清空。
- `.env` 不覆盖已存在的真实环境变量（`godotenv` 的默认行为），因此真实环境变量天然压过 `.env`。
- 取值非法（`HTTP_SHUTDOWN_TIMEOUT=abc`）直接拒绝启动，并点名是哪个变量。
- 配置目录里的模块 `.yml` 缺失时该模块全走内置默认值，不报错；三者都没有则自动生成基线后再加载。

| 项 | 默认 | 说明 |
|---|---|---|
| `http.addr` | `:8080` | 监听地址；消费方连的就是这个端口 |
| `http.cors_origins` | 本地 `5173` 两个来源 | 跨域白名单；**生产必须非空**，空名单的语义是允许任意来源，`Validate` 会拒绝启动 |
| `app.seed_admin_*` | `admin` / `admin123` | 仅在 `database.seed: true` 时建号，上线前必须改 |
| `database.auto_migrate` | 基线里为 `true` | 启动即同步表结构；生产建议改显式迁移（代码零值是 `false`，需显式开启） |
| `database.driver` | `sqlite` | 也可 `postgres` / `mysql`；三种驱动见上表 |
| `cache.driver` | `memory`（落盘 `data/cache.snapshot`） | 也可 `redis`；`fallback_to_memory` 生产应为 false |
| `jwt.secret` | 基线留空 | 本地 `.env` 里设 `JWT_SECRET`；生产必须 32 位以上随机串（空则启动报错并指向 `.env`） |
| `log.level` / `log.format` | `info` / `text` | 生产建议 json |
| `plugin.dir` | `data/plugins` | 插件产物目录；目录不存在不是错误，此时插件路由一律回 `404` |
| `plugin.hot_reload` | `false` | 开发期热重载：产物变了自动重载；生产建议关 |
| `plugin.disabled` | 空 | 被禁用的插件名（逗号分隔）；访问它们的路由回 `404` |
- 密码、JWT 密钥、DSN 生产一律走环境变量，不进仓库。
- 启动期就校验（`config.Validate`）：驱动名、必填项、生产环境的密钥长度、seed 开关、
  `cors_origins` 非空，以及几个时长/间隔不能为负（负值会在 `time.NewTicker` 里 panic）。
  失败就退出，而不是等到第一个请求才 500。
- 新增配置项要同时改：结构体字段（带 `yaml` tag）+ 默认值 + 校验 + **对应模块的 `configs/<模块>.yml`**
  + `internal/config/baseline.go` 里的同名常量（两处由 `TestBaselineMatchesRepo` 钉住）+ 本节表格；
  `database` 的新字段在同一份 `database.yml` 里补注释即可。
  只加结构体字段等于给了个零值。环境变量出口由 `yaml` tag 自动推导，不用再登记一次——但 tag 写错，变量名就会跟着错。

## 7. 注释与命名

- 注释写**为什么**，不写**是什么**。`// 返回列表` 没有信息量；
  `// 计数与取数分别构建查询：复用同一个 *gorm.DB 会让 Count 的 statement 残留到 Find 上` 才是。
- 踩过的坑值得写进注释：它比文档更靠近代码，改代码的人一定会看到。
- 命名用业务语言（`Note`、`OwnerID`），不要用技术缩写（`Nt`、`oid`）。
- 表名 `sys_` / `biz_` 前缀，和现有保持一致。

## 8. 运行与自检

在本目录执行（不必依赖仓库根的入口）：

```bash
task install             # go mod download + tidy
task install -- --ci     # 只 go mod download，不改 go.mod / go.sum
task dev                 # air 热重载，默认 SQLite + 内存缓存，监听 :8080（不需要容器）
task dev -- --db=pg      # PostgreSQL + Redis：先拉起本端容器，再热重载
task dev -- --db=mysql   # MySQL + Redis：同上
task dev -- --once       # 单次启动、不监听（可与 --db 组合）
task dev -- --down       # 停掉上面拉起的容器（数据卷保留）
task fmt                 # gofmt
task lint                # go vet + staticcheck（后者管「写了没人调用」这类死代码）
task test                # 单元测试
task build               # 产物到 bin/app-server，版本号取 git tag（见第 0 节）
task types               # 打印插件能力目录（插件侧据此生成类型）
task openapi             # 输出 OpenAPI 文档（-out <路径> 写文件；前端据此生成类型）
```

工具链的缓存用 go 的默认位置：编译产物缓存在 `~/.cache/go-build`，staticcheck 的分析缓存在
`~/.cache/staticcheck`。本目录不另设缓存目录——把缓存塞进仓库会让工作区凭空多出几百 MB，
而这两个目录都是**纯派生缓存**（删掉只会重编），由部署侧在 AI 编码环境的文件沙箱里一次性授权：
沙箱只允许写工作区，写这两个目录会得到 "read-only file system"，而沙箱把这判成「拒绝」
而不是普通失败，于是每跑一次 lint 都要向用户申请一次提权。
模块缓存（`~/go/pkg/mod`）不在授权范围内：那里放的是**依赖源码**，
可写等于允许改写依赖，静默改变构建结果，不该和纯派生缓存混为一谈。
代价是「下载新模块」（装依赖、升级 staticcheck 版本）那一步仍要写工作区之外——
那是一次性的显式动作，可以接受。

首次启动会自动建表并写入 `app.seed_admin_*` 那个账号；`data/` 下是 SQLite 与缓存快照，
要推倒重来就删 `data/app.db*` 与 `data/cache.snapshot`。

驱动相关的语义（MySQL 的 UPDATE 行数、软删除唯一索引、乐观锁时间精度）在 SQLite 上
跑不出来，`cache` 两套实现「语义一致」的对照表也只有真 Redis 能验。这两个用例默认
跳过，起一个一次性容器再指定地址即可（用户/库默认 `app`）：

```bash
docker run -d --name probe-mysql -p 13306:3306 \
  -e MYSQL_ROOT_PASSWORD=root123 -e MYSQL_DATABASE=app \
  -e MYSQL_USER=app -e MYSQL_PASSWORD=app mysql:8.4
APP_TEST_DRIVER=mysql APP_TEST_PORT=13306 go test ./internal/repository -v
docker rm -f probe-mysql         # 改成 postgres:17-alpine 与 15432:5432 即测 Postgres

docker run -d --name probe-redis -p 16379:6379 redis:7-alpine
APP_TEST_REDIS_ADDR=127.0.0.1:16379 go test ./internal/infra/cache -v
docker rm -f probe-redis
```

改动后的连带检查：

- 动了线格式（前缀、响应体、码表、分页字段）→ 更新第 1 节，并在提交信息里点名；
- 动了配置项 / 环境变量名 → 更新第 6 节的表；
- 动了 `Taskfile.yml` 的任务名 → 确认第 0 节列出的名字还在（外部编排按名调用）。

## 9. 不要做的事

- 不要把业务逻辑写进 `middleware`（它只做横切，不认识任何实体）。
- 不要在 handler 里直接调 repository（绕过 service 等于绕过业务校验）。
- 不要在 `internal/pkg` 里加与项目相关的类型（那等于把业务下沉到叶子包）。
- 不要为了「以后可能用到」预留没有调用方的抽象；有第二个调用方时再抽。
- 不要新增第二套错误处理 / 响应格式 / 日志库；先用现有的。
- 不要在业务包里 import `modernc.org/quickjs`：VM 交互收敛在 `internal/pluginhost`。
- 不要 import 仓库根或其他子项目的代码，也不要读它们的文件当配置（对外只走 HTTP）。
- 不要让本目录的构建依赖目录之外的某个文件或变量：单独拷出去必须还能 `task install && task build`。
