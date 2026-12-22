package config

// baselineTemplates 是 configs/ 下 6 个模块的基线内容。
//
// 它有两处用途，必须保持一致：
//  1. 仓库里直接入库的 configs/<module>.yml 就是这份内容（开箱即用的默认值）；
//  2. 配置目录缺失时，程序按它生成 configs/<module>.yml。
//
// 为什么不「入库一份 .example、运行时复制」：那样每改一次默认值都要去改 .example，
// 而真正被读的是生成物，容易「改了示例没生效」。现在基线直接入库、直接运行，
// 只有缺失时才生成——仓库里的文件和生成出来的文件是同一份。
//
// 改默认值就改这里的常量，同时改仓库里的同名 .yml（两者由 TestBaselineMatchesRepo 钉住）。
var baselineTemplates = map[string]string{
	"app":      appBaseline,
	"http":     httpBaseline,
	"database": databaseBaseline,
	"cache":    cacheBaseline,
	"jwt":      jwtBaseline,
	"log":      logBaseline,
	"plugin":   pluginBaseline,
}

const appBaseline = `# app 段：应用级元信息。
#
# 本文件只负责 app 模块，仓库直接入库这份基线；本地差异写进 apps/server/.env，
# 不要把改动留在本文件里——否则基线被本地改动污染，下一次拉代码就会冲突。
#
# 环境变量名就是配置路径（无前缀）：app.env -> APP_ENV，http.addr -> HTTP_ADDR。
# 构建期也可用 ENV_PREFIX=ORDERS 给真实环境变量加前缀（.env 永远用裸名）。
app:
  # name 是业务标识（日志、默认缓存前缀），不再充当环境变量前缀。
  name: app
  # env 取 dev | prod。prod 会启用一组安全校验（密钥长度、关闭 seed、CORS 白名单等）。
  env: dev
  # 首次启动时创建的管理员账号；上线前务必改掉，生产环境请直接关掉 database.seed。
  seed_admin_username: admin
  seed_admin_password: admin123
`

const httpBaseline = `# http 段：HTTP 服务配置。本文件只负责 http 模块（仓库基线，差异写 .env）。
http:
  # 监听地址；消费方连的就是这个端口。对应 HTTP_ADDR。
  addr: ":8080"
  # debug | release。release（或 app.env=prod）时不注册 /openapi.json 与 /docs。对应 HTTP_MODE。
  mode: debug
  # 跨域白名单，精确匹配；空列表会退化为允许任意来源，生产必须显式配置。
  # 对应 HTTP_CORS_ORIGINS（逗号分隔）。
  cors_origins:
    - http://localhost:5173
    - http://127.0.0.1:5173
  # 优雅退出的等待秒数，必须大于 0。对应 HTTP_SHUTDOWN_TIMEOUT。
  shutdown_timeout: 10
`

const jwtBaseline = `# jwt 段：令牌签发参数。本文件只负责 jwt 模块（仓库基线，差异写 .env）。
jwt:
  # 刻意留空：可用密钥不进仓库。本地在 .env 里设 JWT_SECRET，
  # dev 下留空会给出指向 .env 的明确报错；生产必须 32 位以上随机串（prod 会校验长度）。
  secret: ""
  # 令牌有效期（小时），必须大于 0。对应 JWT_EXPIRE。
  expire: 24
  # 触发账号锁定的连续失败次数（0 表示取默认 5）。对应 JWT_MAX_LOGIN_FAIL。
  # 与 login_fail_window 一起构成对外可见的锁定策略（契约 3.1 节），改这里等于改行为。
  max_login_fail: 5
  # 登录失败计数窗口（分钟，0 表示取默认 15）。对应 JWT_LOGIN_FAIL_WINDOW。
  # 窗口内失败达到 max_login_fail 后，该用户名一律 40301；登录成功清零。
  login_fail_window: 15
`

const databaseBaseline = `# database 段：数据库连接配置。本文件只负责 database 模块（仓库基线，差异写 .env）。
#
# 两种写法二选一，不要混用：
#   1) 直接给 dsn —— 非空时 host/port/user/password/name/params 全部被忽略；
#   2) 拆成 host/port/user/password/name + params —— 推荐，换库通常只改 driver，
#      连接串由代码按驱动拼装（含各驱动的安全默认值，如 postgres 的 sslmode 检查）。
#
# 差异全走环境变量：整体键名即变量名（DATABASE_DRIVER / DATABASE_HOST …）；
# params 是 map，用 DATABASE_PARAMS="sslmode=require,TimeZone=UTC" 这种 key=value 逗号串覆盖。
database:
  # sqlite | postgres | mysql。取值非法会在启动时报错并点名该字段。
  driver: sqlite

  # ─── 连接方式一：显式连接串（非空即生效，下面拆分字段全部忽略）─────────────
  # SQLite：
  #   dsn: "file:./data/app.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
  # PostgreSQL：
  #   dsn: "postgres://app:app@127.0.0.1:5432/app?sslmode=disable"
  # MySQL（必须自带 charset / parseTime / loc）：
  #   dsn: "app:app@tcp(127.0.0.1:3306)/app?charset=utf8mb4&parseTime=True&loc=Local"
  dsn: ""

  # ─── 连接方式二：拆分字段（dsn 为空时生效）─────────────────────────────────
  # SQLite 忽略 host/port/user/password/name，只认 dsn 或默认的 data/app.db。
  host: ""
  # 0 表示按驱动取默认端口（postgres 5432、mysql 3306、sqlite 不适用）。
  port: 0
  user: ""
  password: ""
  # 数据库名（SQLite 用 dsn 里的文件路径，本字段不生效）。
  # 本地容器（task dev -- --db=pg|mysql）里库名 / 用户 / 密码都是 app。
  name: ""

  # 附加连接参数，按驱动解释：
  #   postgres：拼成 key=value 追加到连接串。本地容器没有证书，开发用
  #             sslmode: disable；app.env=prod 时缺少 sslmode 会拒绝启动，
  #             生产请显式写 require 一类取值。时区常用 TimeZone: Asia/Shanghai。
  #   mysql：拼成 query 追加到连接串。charset / parseTime / loc / clientFoundRows
  #          已由代码补上，这里只写需要覆盖或额外增加的项（同名会覆盖默认值）。
  #   sqlite：忽略。
  # 环境变量出口：DATABASE_PARAMS="sslmode=require,TimeZone=UTC"。
  params: {}

  # ─── 连接池与启动行为 ──────────────────────────────────────────────────────
  max_open: 8
  max_idle: 4
  # 连接寿命（秒）；0 表示取默认值，负数会被拒绝启动。
  max_lifetime: 0
  # 启动即同步表结构；生产建议改为显式迁移脚本。
  auto_migrate: true
  # 首次启动写入 app.seed_admin_* 账号；生产必须为 false，否则 Validate 拒绝启动。
  seed: true
  # silent | error | warn | info，默认 warn（只打慢查询与错误）。
  log_level: warn
`

const cacheBaseline = `# cache 段：缓存实现配置。本文件只负责 cache 模块（仓库基线，差异写 .env）。
#
# 换 Redis 不用改代码，只改 driver 与 cache.redis.addr（或 CACHE_DRIVER / CACHE_REDIS_ADDR）。
cache:
  driver: memory
  # 统一加在业务 key 前，两套实现都生效，切换驱动后 key 语义不变。
  prefix: "app:"
  # 仅 driver=redis 时生效：redis 连不上是否退回内存。生产应为 false。
  fallback_to_memory: true
  memory:
    # 落盘，重启后登录态、限流计数不会突然清零。
    persist: true
    path: "data/cache.snapshot"
    # 写操作只置脏标记，按这个间隔合并落盘；退出时还会再刷一次。
    save_interval: 30
  redis:
    addr: ""
    password: ""
    db: 0
    # 连接与读写超时（秒），0 表示取默认值。
    dial_timeout: 2
`

const logBaseline = `# log 段：日志配置。本文件只负责 log 模块（仓库基线，差异写 .env）。
log:
  # debug | info | warn | error。对应 LOG_LEVEL。
  level: info
  # text | json，生产建议 json。对应 LOG_FORMAT。
  format: text
`

const pluginBaseline = `# plugin 段：插件宿主（QuickJS）的配置。本文件只负责 plugin 模块（仓库基线，差异写 .env）。
#
# 插件产物是编译好的单文件 JS，放在 dir 指定的目录里，每个 <名字>.js 是一个插件。
# 目录不存在不是错误：此时所有插件路由回 404，服务照常启动。
plugin:
  # 插件产物目录，相对进程工作目录。对应 PLUGIN_DIR。
  dir: "data/plugins"
  # 开发期热重载：产物变了就重载对应插件。生产建议关掉。对应 PLUGIN_HOT_RELOAD。
  hot_reload: false
  # 热重载的检查间隔（秒），0 表示取默认值 5。对应 PLUGIN_RELOAD_INTERVAL。
  reload_interval: 5
  # 被禁用的插件名；访问它们的路由回 404（与「没装」同义）。
  # 对应 PLUGIN_DISABLED（逗号分隔）。
  disabled: []
`
