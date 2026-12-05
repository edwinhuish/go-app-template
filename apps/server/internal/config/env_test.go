package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 本文件守住「环境变量能覆盖任意配置项」这条承诺，以及方案 Z 的前缀语义：
//
//   - 默认无前缀：变量就是 yaml 路径的裸名（HTTP_ADDR、DATABASE_DSN）。
//   - ENV_PREFIX 只作用于**真实环境变量**；.env 永远用裸名。
//   - app.name 只是业务标识，不再推导前缀，可被 APP_NAME 覆盖。
//   - map（database.params）用 DATABASE_PARAMS="k=v,k2=v2" 覆盖。

// envFixture 拆成 6 个模块文件，覆盖各种类型（string/int/bool/*bool/map/[]string）。
func envFixture(t *testing.T) string {
	t.Helper()
	return writeModules(t, map[string]string{
		"app":  "app:\n  env: dev\n",
		"http": "http:\n  addr: \":9000\"\n  shutdown_timeout: 10\n",
		"database": "database:\n  driver: sqlite\n  seed: true\n" +
			"  params:\n    sslmode: disable\n",
		"cache": "cache:\n  driver: memory\n  memory:\n    persist: true\n",
		"jwt":   "jwt:\n  secret: from-file\n",
	})
}

func TestEnvOverridesEveryType(t *testing.T) {
	dir := envFixture(t)

	t.Setenv("HTTP_ADDR", ":18080")                                      // string
	t.Setenv("HTTP_SHUTDOWN_TIMEOUT", "30")                              // int
	t.Setenv("DATABASE_SEED", "false")                                   // bool
	t.Setenv("CACHE_MEMORY_PERSIST", "false")                            // *bool（三态开关）
	t.Setenv("DATABASE_PORT", "5433")                                    // 配置文件里没有的键
	t.Setenv("HTTP_CORS_ORIGINS", " https://a.test , https://b.test , ") // []string

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}

	if cfg.HTTP.Addr != ":18080" {
		t.Errorf("http.addr = %q，期望 :18080", cfg.HTTP.Addr)
	}
	if cfg.HTTP.ShutdownTimeout != 30 {
		t.Errorf("http.shutdown_timeout = %d，期望 30", cfg.HTTP.ShutdownTimeout)
	}
	if cfg.Database.Seed {
		t.Error("database.seed 仍为 true，期望被 DATABASE_SEED=false 覆盖")
	}
	if cfg.Cache.Memory.Persist == nil || *cfg.Cache.Memory.Persist {
		t.Errorf("cache.memory.persist = %v，期望被覆盖成 false", cfg.Cache.Memory.Persist)
	}
	if cfg.Database.Port != 5433 {
		t.Errorf("database.port = %d，期望 5433（文件里没有这个键也要能覆盖）", cfg.Database.Port)
	}
	// 跨域白名单是精确匹配：带空格或者整串当一个元素，都会静默失效。
	if want := []string{"https://a.test", "https://b.test"}; len(cfg.HTTP.CORSOrigins) != 2 ||
		cfg.HTTP.CORSOrigins[0] != want[0] || cfg.HTTP.CORSOrigins[1] != want[1] {
		t.Errorf("cors_origins = %v，期望 %v", cfg.HTTP.CORSOrigins, want)
	}
	// 配置文件的其余键不受影响。
	if cfg.JWT.Secret != "from-file" {
		t.Errorf("jwt.secret = %q，期望仍为文件里的 from-file", cfg.JWT.Secret)
	}
}

// TestEnvDatabaseParamsMap：DATABASE_PARAMS 用 key=value 逗号串覆盖 map。
func TestEnvDatabaseParamsMap(t *testing.T) {
	dir := envFixture(t)
	t.Setenv("DATABASE_PARAMS", "sslmode=require,TimeZone=Asia/Shanghai")

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if got := cfg.Database.Params["sslmode"]; got != "require" {
		t.Errorf("params.sslmode = %q，期望 require", got)
	}
	if got := cfg.Database.Params["TimeZone"]; got != "Asia/Shanghai" {
		t.Errorf("params.TimeZone = %q，期望 Asia/Shanghai", got)
	}
}

// TestEnvEmptyValueKeepsFileValue：容器编排里 `VAR=${VAR}` 展开成空串很常见，
// 那种情况必须保持配置文件的值，不能把生产密钥清成空。
func TestEnvEmptyValueKeepsFileValue(t *testing.T) {
	dir := envFixture(t)
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("JWT_SECRET", "")

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.HTTP.Addr != ":9000" {
		t.Errorf("http.addr = %q，期望保持文件里的 :9000", cfg.HTTP.Addr)
	}
	if cfg.JWT.Secret != "from-file" {
		t.Errorf("jwt.secret = %q，期望保持文件里的 from-file", cfg.JWT.Secret)
	}
}

// TestEnvInvalidValueFailsFast：取值非法要拒绝启动并点名是哪个变量。
func TestEnvInvalidValueFailsFast(t *testing.T) {
	dir := envFixture(t)
	t.Setenv("HTTP_SHUTDOWN_TIMEOUT", "abc")

	_, err := Load(dir, "")
	if err == nil {
		t.Fatal("非法取值仍然加载成功，期望报错")
	}
	if !strings.Contains(err.Error(), "HTTP_SHUTDOWN_TIMEOUT") {
		t.Errorf("err = %v，期望点名出错的变量", err)
	}
}

// TestEnvAppEnvSwitchesToProd：APP_ENV 必须真的能切到生产校验。
//
// 这条线路决定「环境变量有没有生效」这件事本身：env 没切过去，后面每一条生产
// 校验都会静默跳过，看起来一切正常。
func TestEnvAppEnvSwitchesToProd(t *testing.T) {
	dir := envFixture(t) // jwt.secret 只有 9 字符，生产校验会拒绝
	t.Setenv("APP_ENV", "prod")

	_, err := Load(dir, "")
	if err == nil || !strings.Contains(err.Error(), "jwt.secret") {
		t.Fatalf("err = %v，期望按生产校验拒绝（jwt.secret 太短）", err)
	}
}

// TestEnvOverridesDotEnv 钉住三级优先级：环境变量 > 项目根 .env > 模块配置文件。
//
// .env 放在「项目根」，本项目里就是含 go.mod 的目录；测试里让临时目录本身充当它，
// 这样才能在 t.TempDir() 下同时放置 .yml 与 .env。
func TestEnvOverridesDotEnv(t *testing.T) {
	dir := writeModules(t, map[string]string{
		"http": "http:\n  addr: \":9000\"\n",
		"log":  "log:\n  level: warn\n",
		"jwt":  "jwt:\n  secret: from-file\n",
	})
	// godotenv 只会写进进程环境：测试结束要清掉，避免污染其它用例。
	t.Cleanup(func() {
		os.Unsetenv("HTTP_ADDR")
		os.Unsetenv("LOG_LEVEL")
	})

	dotenv := "HTTP_ADDR=:9200\nLOG_LEVEL=error\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotenv), 0o600); err != nil {
		t.Fatalf("写 .env: %v", err)
	}

	// 只有 .env：它应覆盖文件里没有的值（log.level）。
	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.HTTP.Addr != ":9200" {
		t.Errorf("http.addr = %q，期望被 .env 覆盖成 :9200", cfg.HTTP.Addr)
	}
	if cfg.Log.Level != "error" {
		t.Errorf("log.level = %q，期望被 .env 覆盖成 error", cfg.Log.Level)
	}

	// 真实环境变量应压过 .env。
	t.Setenv("HTTP_ADDR", ":8081")
	cfg, err = Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.HTTP.Addr != ":8081" {
		t.Errorf("http.addr = %q，期望环境变量压过 .env 成 :8081", cfg.HTTP.Addr)
	}
}

// TestEnvPrefixOnlyForRealEnv：ENV_PREFIX 只作用于真实环境变量，.env 仍用裸名。
func TestEnvPrefixOnlyForRealEnv(t *testing.T) {
	dir := writeModules(t, map[string]string{
		"http": "http:\n  addr: \":9000\"\n",
		"log":  "log:\n  level: warn\n",
		"jwt":  "jwt:\n  secret: from-file\n",
	})
	t.Cleanup(func() { os.Unsetenv("LOG_LEVEL") })

	// .env 用裸名，应生效（前缀不参与）。
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("LOG_LEVEL=error\n"), 0o600); err != nil {
		t.Fatalf("写 .env: %v", err)
	}

	t.Setenv("ORDERS_HTTP_ADDR", ":7000") // 带前缀的真实环境变量
	t.Setenv("HTTP_ADDR", ":9999")        // 裸名真实环境变量：带前缀存在时应让位

	cfg, err := Load(dir, "ORDERS")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.HTTP.Addr != ":7000" {
		t.Errorf("http.addr = %q，期望被 ORDERS_HTTP_ADDR 覆盖成 :7000", cfg.HTTP.Addr)
	}
	if cfg.Log.Level != "error" {
		t.Errorf("log.level = %q，期望 .env 裸名生效为 error", cfg.Log.Level)
	}
}

// TestEnvBareFallbackWithPrefix：带前缀变量缺失时，真实环境变量的裸名仍生效。
func TestEnvBareFallbackWithPrefix(t *testing.T) {
	dir := writeModules(t, map[string]string{
		"http": "http:\n  addr: \":9000\"\n",
		"jwt":  "jwt:\n  secret: from-file\n",
	})
	t.Setenv("HTTP_ADDR", ":6000") // 只有裸名

	cfg, err := Load(dir, "ORDERS")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.HTTP.Addr != ":6000" {
		t.Errorf("http.addr = %q，期望裸名 HTTP_ADDR 生效为 :6000", cfg.HTTP.Addr)
	}
}

// TestEnvName 钉住命名规则：无前缀时 app 段并进名字，其余按路径拼接。
func TestEnvName(t *testing.T) {
	cases := map[string]string{
		"app.env":                    "APP_ENV",
		"app.name":                   "APP_NAME",
		"http.addr":                  "HTTP_ADDR",
		"database.dsn":               "DATABASE_DSN",
		"cache.redis.addr":           "CACHE_REDIS_ADDR",
		"cache.memory.save_interval": "CACHE_MEMORY_SAVE_INTERVAL",
	}
	for key, want := range cases {
		if got := envName("", key); got != want {
			t.Errorf("envName(\"\", %q) = %q，期望 %q", key, got, want)
		}
	}
	// 带前缀时统一加在最前面。
	if got := envName("ORDERS_", "http.addr"); got != "ORDERS_HTTP_ADDR" {
		t.Errorf("envName(ORDERS_, http.addr) = %q，期望 ORDERS_HTTP_ADDR", got)
	}
}

// TestEnvPrefix 钉住前缀解析：默认无前缀，注入则补结尾下划线。
func TestEnvPrefix(t *testing.T) {
	if got := envPrefix(""); got != "" {
		t.Errorf("无注入时 = %q，期望空（无前缀）", got)
	}
	if got := envPrefix("ORDERS"); got != "ORDERS_" {
		t.Errorf("注入 ORDERS = %q，期望 ORDERS_", got)
	}
	if got := envPrefix("ORDERS_"); got != "ORDERS_" {
		t.Errorf("注入带下划线 ORDERS_ = %q，期望不重复补 ORDERS_", got)
	}
}

// TestEnvAppNameOverridable：app.name 只是业务标识，可被 APP_NAME 覆盖，且不影响前缀。
func TestEnvAppNameOverridable(t *testing.T) {
	dir := envFixture(t) // app.name 没写，落默认 app
	t.Setenv("APP_NAME", "orders")

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.App.Name != "orders" {
		t.Errorf("app.name = %q，期望被 APP_NAME 覆盖成 orders", cfg.App.Name)
	}
	// 名字变了也不改变量命名空间：http.addr 仍读裸名。
	if cfg.HTTP.Addr != ":9000" {
		t.Errorf("http.addr = %q，期望仍是文件里的 :9000", cfg.HTTP.Addr)
	}
}

// TestDevEmptySecretMessage：基线 secret 为空时，dev 下报错要点名 .env / JWT_SECRET。
//
// .env 放在临时目录（projectRoot 回退到 dir 本身），显式写空串等同于未设置，
// 于是 jwt.secret 缺省为空，应触发 dev 下的明确提示。
func TestDevEmptySecretMessage(t *testing.T) {
	dir := writeModules(t, map[string]string{"app": "app:\n  env: dev\n"})
	t.Cleanup(func() { os.Unsetenv("JWT_SECRET") })
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("JWT_SECRET=\n"), 0o600); err != nil {
		t.Fatalf("写 .env: %v", err)
	}

	_, err := Load(dir, "")
	if err == nil || !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Fatalf("err = %v，期望提示在 .env 里设 JWT_SECRET", err)
	}
}
