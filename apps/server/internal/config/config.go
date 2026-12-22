// Package config 负责加载与校验应用配置。
//
// 优先级（从高到低）：真实环境变量 > 项目根 .env > 配置文件 > 内置默认值。
// 配置文件既可以是单文件 configs.yml，也可以是按模块拆分的 configs/*.yml（app/http/database/cache/jwt/log），
// 实际加载逻辑见 load.go。生产环境的密码、连接串一律走环境变量，不进仓库。
//
// 变量名由字段的 yaml 路径推导，**默认无前缀**：
//
//	app.env                    -> APP_ENV（app 段并进名字，不再需要前缀）
//	http.addr                  -> HTTP_ADDR
//	database.dsn               -> DATABASE_DSN
//	cache.memory.save_interval -> CACHE_MEMORY_SAVE_INTERVAL
//
// 构建期可用 `-ldflags "-X main.envPrefix=ORDERS"` 给**真实环境变量**加前缀（ORDERS_HTTP_ADDR），
// 但 .env 永远按裸名读取——前缀只作用于真实环境变量，否则每换一次前缀就要重写整份 .env。
//
// 加一个字段就自动多了对应的环境变量；取值非法（DATABASE_PORT=abc）会拒绝启动，
// 而不是像以前那样当作没设置——那种静默忽略最贵的后果是「生产的密码没生效」。
//
// 存储相关的配置都遵循同一个思路：**用配置项切换实现，而不是改代码**。
// 数据库靠 database.driver（postgres | mysql | sqlite），
// 缓存靠 cache.driver（redis | memory），两者互不牵连，可以任意组合。
package config

import (
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"example.com/app/internal/pkg/dialect"
)

// 支持的数据库驱动。取值定义在 pkg/dialect，配置校验与连接装配共用同一组字面量。
const (
	DriverPostgres = dialect.Postgres
	DriverMySQL    = dialect.MySQL
	DriverSQLite   = dialect.SQLite
)

// 支持的缓存驱动。
const (
	CacheRedis  = "redis"
	CacheMemory = "memory"
)

// defaultPorts 是各驱动的默认端口，未显式配置时使用。
var defaultPorts = map[string]int{
	DriverPostgres: 5432,
	DriverMySQL:    3306,
}

// Config 是应用配置的根。
type Config struct {
	App      App      `yaml:"app"`
	HTTP     HTTP     `yaml:"http"`
	Database Database `yaml:"database"`
	Cache    Cache    `yaml:"cache"`
	JWT      JWT      `yaml:"jwt"`
	Log      Log      `yaml:"log"`
	Plugin   Plugin   `yaml:"plugin"`
}

// App 是应用级元信息。
type App struct {
	// Name 用于日志、缓存前缀等处的标识，换成自己的项目名即可。
	Name string `yaml:"name"`
	// Env 取 dev | prod，影响若干启动期安全校验。
	Env string `yaml:"env"`

	// SeedAdminUsername / SeedAdminPassword 仅在 database.seed=true 时生效，
	// 用于创建首个管理员账号。上线前务必改掉。
	SeedAdminUsername string `yaml:"seed_admin_username"`
	SeedAdminPassword string `yaml:"seed_admin_password"`
}

// HTTP 是 HTTP 服务配置。
type HTTP struct {
	Addr string `yaml:"addr"`
	// Mode 取 debug | release。release（或 app.env=prod）时不注册 /openapi.json
	// 与 /docs 这两条文档路由，生产对外接口集合因此与不带文档时一致。
	Mode        string   `yaml:"mode"`
	CORSOrigins []string `yaml:"cors_origins"`
	// ShutdownTimeout 是优雅退出的等待秒数。
	ShutdownTimeout int `yaml:"shutdown_timeout"`
}

// Database 描述数据库连接。
//
// 两种写法二选一：
//  1. 直接给 dsn —— 完全掌控连接串，适合云厂商托管的特殊参数；
//  2. 拆成 host/port/user/password/name + params —— 换驱动时只改 driver 一个字段，
//     其余键名不变（postgres 与 mysql 共用同一组键），避免换库就得重写连接串。
type Database struct {
	Driver   string `yaml:"driver"` // postgres | mysql | sqlite
	DSN      string `yaml:"dsn"`    // 显式连接串，非空时忽略下面的拆分字段
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Name     string `yaml:"name"`
	// Params 是附加连接参数，语义按驱动解释：
	// postgres 拼成 key=value（sslmode、search_path…），mysql 拼成 query（charset、loc…）。
	Params map[string]string `yaml:"params"`

	MaxOpen     int  `yaml:"max_open"`
	MaxIdle     int  `yaml:"max_idle"`
	MaxLifetime int  `yaml:"max_lifetime"` // 秒
	AutoMigrate bool `yaml:"auto_migrate"`
	Seed        bool `yaml:"seed"`
	// LogLevel 取 silent | error | warn | info，默认 warn（只打慢查询与错误）。
	LogLevel string `yaml:"log_level"`

	// prod 由 Load 按 app.env 填入，不来自配置文件：它决定连接串里的安全默认值
	// （见 ResolvedDSN），不能交给使用方随手覆盖。
	prod bool
}

// Cache 描述缓存实现。
type Cache struct {
	Driver string `yaml:"driver"` // redis | memory
	// Prefix 统一加在业务 key 前，两套实现都生效，切换驱动后 key 语义不变。
	Prefix string `yaml:"prefix"`
	// FallbackToMemory 仅在 driver=redis 时有意义：连接失败是否退回内存实现。
	// 生产应设为 false —— 带病降级会让人误以为多实例共享还在生效。
	FallbackToMemory bool         `yaml:"fallback_to_memory"`
	Redis            RedisConfig  `yaml:"redis"`
	Memory           MemoryConfig `yaml:"memory"`
}

// RedisConfig 是 redis 连接参数。
type RedisConfig struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
	// DialTimeout 是连接与读写超时（秒），默认 2。
	DialTimeout int `yaml:"dial_timeout"`
}

// MemoryConfig 控制进程内缓存的行为。
//
// 内存实现支持落盘：退出时把未过期数据写进快照，下次启动加载回来。
// 这样开发环境不用起 Redis，重启后登录态、限流计数也不会突然清零。
type MemoryConfig struct {
	// Persist 是否落盘，默认 true（仅 driver=memory 生效）。
	Persist *bool `yaml:"persist"`
	// Path 是快照文件路径，默认 ./data/cache.snapshot；目录不存在会自动创建。
	Path string `yaml:"path"`
	// SaveInterval 是定时落盘间隔（秒），默认 30。
	// 每次写操作只置脏标记，真正的磁盘 IO 由这个间隔合并。
	SaveInterval int `yaml:"save_interval"`
}

// JWT 是令牌签发参数。
type JWT struct {
	Secret string `yaml:"secret"`
	Expire int    `yaml:"expire"` // 小时
	// MaxLoginFail 是触发账号锁定的连续失败次数，<=0 时取 5。
	// 与 login_fail_window 一起构成锁定策略：两者都是对外行为（契约 3.1 节），
	// 所以必须可配置而不是散落在装配处的字面量。
	MaxLoginFail int `yaml:"max_login_fail"`
	// LoginFailWindow 是登录失败计数的窗口（分钟），<=0 时取 15。
	// 锁定期间一律 40301；登录成功清零。
	LoginFailWindow int `yaml:"login_fail_window"` // 分钟
}

// Log 是日志配置。
type Log struct {
	Level  string `yaml:"level"`  // debug | info | warn | error
	Format string `yaml:"format"` // text | json
}

// Plugin 是插件宿主（QuickJS）的配置。
//
// 插件产物是编译好的单文件 JS，放在 Dir 里；每个 <名字>.js 是一个插件。
// 这两项是模板里唯一需要的插件配置：产物目录与开发期热重载开关。
type Plugin struct {
	// Dir 是插件产物目录，相对进程工作目录。
	Dir string `yaml:"dir"`
	// HotReload 打开后定期检查目录，产物变了就重载对应插件（仅开发期有意义）。
	HotReload bool `yaml:"hot_reload"`
	// ReloadInterval 是热重载的检查间隔（秒），<=0 时取默认值 5。
	ReloadInterval int `yaml:"reload_interval"`
	// Disabled 是被禁用的插件名；访问它们的路由回 404（与「没装」同义）。
	Disabled []string `yaml:"disabled"`
}

// Load 读取配置文件并应用默认值与环境变量覆盖。
//
// 加载细节（多模块文件、.env、三级优先级、编译期前缀）都在 load.go，这里保留签名供 main 调用。
func Load(dir, prefix string) (*Config, error) {
	return load(dir, prefix)
}

func (c *Config) applyDefaults() {
	if c.App.Name == "" {
		c.App.Name = "app"
	}
	if c.App.Env == "" {
		c.App.Env = "dev"
	}
	// 归一化后再判断：写成 "Prod" / " prod" 会绕过全部生产校验（fail-open），
	// 而那种写法在环境变量里太容易出现了。
	c.App.Env = strings.ToLower(strings.TrimSpace(c.App.Env))
	if c.App.SeedAdminUsername == "" {
		c.App.SeedAdminUsername = "admin"
	}
	if c.App.SeedAdminPassword == "" {
		c.App.SeedAdminPassword = "admin123"
	}

	if c.HTTP.Addr == "" {
		c.HTTP.Addr = ":8080"
	}
	if c.HTTP.Mode == "" {
		c.HTTP.Mode = "debug"
	}
	if c.HTTP.ShutdownTimeout == 0 {
		c.HTTP.ShutdownTimeout = 10
	}
	c.HTTP.CORSOrigins = normalizeList(c.HTTP.CORSOrigins)

	if c.Database.Driver == "" {
		c.Database.Driver = DriverSQLite
	}
	if c.Database.Port == 0 {
		c.Database.Port = defaultPorts[c.Database.Driver]
	}
	if c.Database.MaxOpen == 0 {
		c.Database.MaxOpen = 50
	}
	if c.Database.MaxIdle == 0 {
		c.Database.MaxIdle = 10
	}
	if c.Database.MaxLifetime == 0 {
		c.Database.MaxLifetime = 3600
	}
	if c.Database.LogLevel == "" {
		c.Database.LogLevel = "warn"
	}

	if c.Cache.Driver == "" {
		c.Cache.Driver = CacheMemory
	}
	if c.Cache.Prefix == "" {
		c.Cache.Prefix = c.App.Name + ":"
	}
	if c.Cache.Redis.DialTimeout == 0 {
		c.Cache.Redis.DialTimeout = 2
	}
	if c.Cache.Memory.Persist == nil {
		c.Cache.Memory.Persist = boolPtr(true)
	}
	if c.Cache.Memory.Path == "" {
		c.Cache.Memory.Path = "data/cache.snapshot"
	}
	if c.Cache.Memory.SaveInterval == 0 {
		c.Cache.Memory.SaveInterval = 30
	}

	if c.JWT.Expire == 0 {
		c.JWT.Expire = 24
	}
	if c.JWT.MaxLoginFail == 0 {
		c.JWT.MaxLoginFail = 5
	}
	if c.JWT.LoginFailWindow == 0 {
		c.JWT.LoginFailWindow = 15
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Log.Format == "" {
		c.Log.Format = "text"
	}

	if c.Plugin.Dir == "" {
		c.Plugin.Dir = "data/plugins"
	}
	if c.Plugin.ReloadInterval <= 0 {
		c.Plugin.ReloadInterval = 5
	}
	c.Plugin.Disabled = normalizeList(c.Plugin.Disabled)
}

// envPrefix 解析环境变量前缀：编译期注入的非空值才启用，否则**无前缀**（返回空串）。
//
// 注入走 main.envPrefix（见 cmd/server），传进来时可能带或不带结尾下划线，这里统一补上。
// 前缀只作用于真实环境变量；.env 与配置文件永远按裸名，选择逻辑在 load.go 的 pickEnv。
func envPrefix(injected string) string {
	injected = strings.TrimSpace(injected)
	if injected == "" {
		return ""
	}
	return strings.TrimSuffix(injected, "_") + "_"
}

// applyEnv 的说明已迁移到 load.go 的 applyEnvOverrides：变量名由 envKeys 从结构体推导，
// 列表与 map 分别用 stringToSlice / stringToMap 落地。这里保留反射部分（envKeys / envName），
// 便于单测这些纯函数。

// envKeys 用反射遍历配置结构体的 yaml tag，列出每个叶子字段的配置路径。
//
// 只认 yaml tag：它是配置文件里真实存在的键，也是文档表格里那一列。
// 未导出字段（database.prod 这类由程序填入的状态）跳过。
func envKeys() []string {
	var out []string

	var walk func(t reflect.Type, path string)
	walk = func(t reflect.Type, path string) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag, ok := f.Tag.Lookup("yaml")
			if !ok || tag == "" || tag == "-" {
				continue
			}

			key := tag
			if path != "" {
				key = path + "." + tag
			}

			typ := f.Type
			if typ.Kind() == reflect.Ptr {
				typ = typ.Elem()
			}
			switch typ.Kind() {
			case reflect.Struct:
				walk(typ, key)
			default:
				// map 与其它类型都作为叶子：map 用 DATABASE_PARAMS 这种 key=value 串覆盖。
				out = append(out, key)
			}
		}
	}
	walk(reflect.TypeOf(Config{}), "")

	return out
}

// envName 把配置路径翻成环境变量名：app. 段并成 APP_，层级与键名统一用下划线。
//
//	app.env                    -> APP_ENV（无前缀时 app 段的归属靠 APP_ 这个名字）
//	http.addr                  -> HTTP_ADDR
//	database.dsn               -> DATABASE_DSN
//	cache.memory.save_interval -> CACHE_MEMORY_SAVE_INTERVAL
//
// 带前缀时加在最前：envName("ORDERS_", "http.addr") = ORDERS_HTTP_ADDR；
// app 段同样并成 APP_（ORDERS_APP_ENV），避免前缀把 app 段的归属抹掉。
//
// 名字是从路径「生成」的，不再反向解析回来，所以键名里的下划线（save_interval）
// 不会被误当成层级分隔。
func envName(prefix, key string) string {
	if rest, ok := strings.CutPrefix(key, "app."); ok {
		return prefix + "APP_" + strings.ToUpper(strings.ReplaceAll(rest, ".", "_"))
	}
	return prefix + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
}

// Validate 校验启动必需项，把配置问题暴露在启动阶段而不是首次请求。
func (c *Config) Validate() error {
	if err := c.Database.Validate(); err != nil {
		return err
	}
	if err := c.Cache.Validate(); err != nil {
		return err
	}

	if c.JWT.Secret == "" {
		// 基线 jwt.yml 里 secret 刻意留空（可用密钥不入库）。dev 下给一条指向 .env 的
		// 明确提示，比「jwt.secret 不能为空」更好落地；prod 下同样空则直接拒绝。
		return fmt.Errorf("jwt.secret 为空：本地请在 apps/server/.env 里设 JWT_SECRET（生产用 32 位以上随机串）")
	}
	if c.JWT.Expire <= 0 {
		return fmt.Errorf("jwt.expire 必须大于 0（单位小时）")
	}
	if c.JWT.MaxLoginFail < 0 {
		return fmt.Errorf("jwt.max_login_fail 不能为负（0 表示取默认值 5）")
	}
	if c.JWT.LoginFailWindow < 0 {
		return fmt.Errorf("jwt.login_fail_window 不能为负（0 表示取默认值 15，单位分钟）")
	}
	if c.HTTP.ShutdownTimeout <= 0 {
		return fmt.Errorf("http.shutdown_timeout 必须大于 0（单位秒）")
	}
	// 负数是笔误、0 是「用默认值」。放过去会在别处炸：负数交给 time.NewTicker
	// 是 panic，而报错信息里根本看不出是哪个配置项引起的。
	if c.Database.MaxLifetime < 0 {
		return fmt.Errorf("database.max_lifetime 不能为负（0 表示取默认值）")
	}
	if c.Cache.Memory.SaveInterval < 0 {
		return fmt.Errorf("cache.memory.save_interval 不能为负（0 表示取默认值）")
	}
	if c.Cache.Redis.DialTimeout < 0 {
		return fmt.Errorf("cache.redis.dial_timeout 不能为负（0 表示取默认值）")
	}
	if c.Plugin.ReloadInterval < 0 {
		return fmt.Errorf("plugin.reload_interval 不能为负（0 表示取默认值，单位秒）")
	}

	// 只认两个值：未知取值意味着下面所有生产校验都不会执行，
	// 而「env 写错了所以生产校验没生效」是最不该靠运气的事。
	switch c.App.Env {
	case "dev", "prod":
	default:
		return fmt.Errorf("app.env 只支持 dev / prod，实际 %q", c.App.Env)
	}

	if c.IsProd() {
		if len(c.JWT.Secret) < 32 {
			return fmt.Errorf("生产环境 jwt.secret 至少 32 位")
		}
		if c.Database.Seed {
			return fmt.Errorf("生产环境必须关闭 database.seed")
		}
		if c.Cache.FallbackToMemory {
			return fmt.Errorf("生产环境必须关闭 cache.fallback_to_memory：" +
				"静默退回进程内缓存会让多实例之间的会话与计数立刻不一致")
		}
		// 空名单在 CORS 中间件里的语义是「允许任意来源」——那是开发环境的顺手，
		// 不该成为生产的默认值。这里直接拒绝启动，而不是等某天发现任何站点都能读响应。
		if len(c.HTTP.CORSOrigins) == 0 {
			return fmt.Errorf("生产环境必须显式配置 http.cors_origins：" +
				"空列表会退化成允许任意来源")
		}
		// 生产不允许「连库时不加密」这种事悄悄发生：本地容器默认 disable 是合理的，
		// 但到了生产必须有人显式做这个决定，而不是继承开发环境的兜底。
		if c.Database.Driver == DriverPostgres && c.Database.DSN == "" {
			if _, ok := c.Database.Params["sslmode"]; !ok {
				return fmt.Errorf("生产环境必须显式配置 database.params.sslmode（如 require）")
			}
		}
	}
	return nil
}

// Validate 校验数据库配置是否足以建立连接。
func (d Database) Validate() error {
	switch d.Driver {
	case DriverSQLite:
		// sqlite 允许 dsn 与 name 都为空，此时走默认文件路径。
	case DriverPostgres, DriverMySQL:
		if d.DSN != "" {
			return nil
		}
		if d.Host == "" || d.Name == "" || d.User == "" {
			return fmt.Errorf("database.driver=%s 时需要 dsn，或同时配置 host / name / user", d.Driver)
		}
	default:
		return fmt.Errorf("不支持的 database.driver: %s（可选 %s / %s / %s）",
			d.Driver, DriverPostgres, DriverMySQL, DriverSQLite)
	}
	return nil
}

// Validate 校验缓存配置。
func (c Cache) Validate() error {
	switch c.Driver {
	case CacheMemory:
		if c.Memory.Persist != nil && *c.Memory.Persist && c.Memory.Path == "" {
			return fmt.Errorf("cache.driver=memory 且开启持久化时必须配置 cache.memory.path")
		}
	case CacheRedis:
		if c.Redis.Addr == "" {
			return fmt.Errorf("cache.driver=redis 时必须配置 cache.redis.addr")
		}
	default:
		return fmt.Errorf("不支持的 cache.driver: %s（可选 %s / %s）", c.Driver, CacheRedis, CacheMemory)
	}
	return nil
}

// ResolvedDSN 返回实际使用的连接串。
// 显式配置了 dsn 就用它；否则按驱动把拆分字段拼成该驱动认可的格式。
func (d Database) ResolvedDSN() string {
	if d.DSN != "" {
		return d.DSN
	}

	switch d.Driver {
	case DriverPostgres:
		kv := map[string]string{
			"host":   d.Host,
			"port":   strconv.Itoa(d.Port),
			"user":   d.User,
			"dbname": d.Name,
		}
		if d.Password != "" {
			kv["password"] = d.Password
		}
		// 只在非生产环境兜底成 disable：本地容器没有证书，不这样连不上。
		// 生产必须由配置显式声明（Validate 会强制），不在这里替人做「悄悄不加密」的决定。
		if _, ok := d.Params["sslmode"]; !ok && !d.prod {
			kv["sslmode"] = "disable"
		}
		for k, v := range d.Params {
			kv[k] = v
		}
		return postgresDSN(kv)

	case DriverMySQL:
		query := url.Values{}
		query.Set("charset", "utf8mb4")
		query.Set("parseTime", "True")
		query.Set("loc", "Local")
		// 让 UPDATE 返回「命中的行数」而不是「真正改动的行数」：
		// 仓储的乐观锁与 404 判断都建立在 RowsAffected 上，而 MySQL 默认语义
		// 是后者——值没变时返回 0，同一条 SQL 在 SQLite/Postgres 上是 200。
		query.Set("clientFoundRows", "true")
		for k, v := range d.Params {
			query.Set(k, v)
		}
		return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?%s",
			d.User, d.Password, d.Host, d.Port, d.Name, query.Encode())

	default:
		// sqlite：dsn 已在上方返回；走到这里说明只想给个文件名。
		name := d.Name
		if name == "" {
			name = "data/app.db"
		}
		// WAL 让读不阻塞写，busy_timeout 让并发写等锁而不是直接报错。
		return fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", name)
	}
}

// postgresDSN 拼 key=value 形式的连接串，含空格或引号的值需要加单引号。
func postgresDSN(kv map[string]string) string {
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := kv[k]
		if v == "" || strings.ContainsAny(v, " '\\") {
			v = "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
		}
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, " ")
}

// IsProd 判断是否生产环境。
func (c *Config) IsProd() bool { return c.App.Env == "prod" }

// ShutdownDuration 返回优雅退出的等待时长。
func (c *Config) ShutdownDuration() time.Duration {
	return time.Duration(c.HTTP.ShutdownTimeout) * time.Second
}

// ExpireDuration 返回令牌有效期。
func (j JWT) ExpireDuration() time.Duration {
	return time.Duration(j.Expire) * time.Hour
}

// LoginFailWindowDuration 返回登录失败计数窗口。
func (j JWT) LoginFailWindowDuration() time.Duration {
	return time.Duration(j.LoginFailWindow) * time.Minute
}

// PersistEnabled 判断内存缓存是否落盘。
func (m MemoryConfig) PersistEnabled() bool {
	return m.Persist != nil && *m.Persist && m.Path != ""
}

func boolPtr(b bool) *bool { return &b }

// normalizeList 去掉空项与首尾空格。
//
// 跨域白名单是精确匹配：APP_HTTP_CORS_ORIGINS="https://a, https://b" 按逗号拆出来
// 的第二项带着前导空格，永远命不中，表现为「浏览器里就是 CORS 报错，配置看着没错」。
func normalizeList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
