package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeModules 把若干模块配置写进同一个临时目录（键为模块名，如 "jwt"），返回目录。
// 多文件是本次改造的核心：每个用例只放它关心的模块，其余模块靠内置默认值。
func writeModules(t *testing.T, modules map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range modules {
		writeModuleFile(t, dir, name, content)
	}
	return dir
}

func writeModuleFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name+".yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入 %s.yml: %v", name, err)
	}
}

// TestLoadDefaults 用最小配置覆盖「缺省值补齐」这条路径：
// 只写 jwt.secret，其余字段都应落到默认值上。
func TestLoadDefaults(t *testing.T) {
	dir := writeModules(t, map[string]string{
		"jwt": "jwt:\n  secret: test-secret\n",
	})

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}

	if cfg.App.Name != "app" {
		t.Errorf("app.name 默认值 = %q，期望 app", cfg.App.Name)
	}
	if cfg.Database.Driver != DriverSQLite {
		t.Errorf("database.driver 默认值 = %q，期望 sqlite", cfg.Database.Driver)
	}
	if cfg.Cache.Driver != CacheMemory {
		t.Errorf("cache.driver 默认值 = %q，期望 memory", cfg.Cache.Driver)
	}
	if cfg.Cache.Prefix != "app:" {
		t.Errorf("cache.prefix 默认值 = %q，期望 app:", cfg.Cache.Prefix)
	}
	if cfg.JWT.ExpireDuration().Hours() != 24 {
		t.Errorf("jwt.expire 默认值 = %v，期望 24h", cfg.JWT.ExpireDuration())
	}
}

// TestLoadEnvOverride 验证环境变量优先级高于配置文件。
func TestLoadEnvOverride(t *testing.T) {
	dir := writeModules(t, map[string]string{
		"http": "http:\n  addr: \":9000\"\n",
		"jwt":  "jwt:\n  secret: from-file\n",
	})

	t.Setenv("APP_HTTP_ADDR", ":18080")
	t.Setenv("APP_LOG_LEVEL", "debug")

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}

	if cfg.HTTP.Addr != ":18080" {
		t.Errorf("http.addr = %q，期望被环境变量覆盖成 :18080", cfg.HTTP.Addr)
	}
	if cfg.Log.Level != "debug" {
		t.Errorf("log.level = %q，期望 debug", cfg.Log.Level)
	}
}

// TestLoadMissingDirFails：目录不存在要给明确错误，而不是安静地用默认值。
func TestLoadMissingDirFails(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "no-such-dir"), "")
	if err == nil || !strings.Contains(err.Error(), "配置目录") {
		t.Fatalf("err = %v，期望提示配置目录不存在", err)
	}
}

// TestProdGuards 覆盖生产环境的安全默认值。
//
// 这些校验的价值在于「配置写错就拒绝启动」：env 少一个字母会让后面每一条生产
// 校验都静默跳过，而那种错误在流水线里看不出来，只能等到线上才发现。
func TestProdGuards(t *testing.T) {
	const baseApp = "app:\n  env: prod\n"
	const baseHTTP = "http:\n  mode: release\n  cors_origins:\n    - https://app.example.com\n"
	const baseDB = "database:\n  driver: sqlite\n"
	const baseCache = "cache:\n  driver: memory\n"
	const baseJWT = "jwt:\n  secret: \"0123456789abcdef0123456789abcdef\"\n"

	type modules map[string]string
	base := func(overrides map[string]string) modules {
		m := modules{
			"app":      baseApp,
			"http":     baseHTTP,
			"database": baseDB,
			"cache":    baseCache,
			"jwt":      baseJWT,
		}
		for k, v := range overrides {
			m[k] = v
		}
		return m
	}

	cases := []struct {
		name    string
		modules modules
		wantErr string
	}{
		{
			name:    "生产基线通过",
			modules: base(nil),
		},
		{
			// 写成 " Prod " 时必须仍按生产校验，而不是绕过。
			name:    "env 大小写与空格归一化",
			modules: base(map[string]string{"app": "app:\n  env: \" Prod \"\n"}),
		},
		{
			name:    "未知 env 拒绝启动",
			modules: base(map[string]string{"app": "app:\n  env: production\n"}),
			wantErr: "app.env",
		},
		{
			name:    "生产禁止静默降级为内存缓存",
			modules: base(map[string]string{"cache": baseCache + "  fallback_to_memory: true\n"}),
			wantErr: "fallback_to_memory",
		},
		{
			// 空名单在中间件里的语义是「允许任意来源」：生产必须显式写清楚。
			name:    "生产必须配置 CORS 白名单",
			modules: base(map[string]string{"http": "http:\n  mode: release\n"}),
			wantErr: "cors_origins",
		},
		{
			// 负值放过去会在 time.NewTicker 里 panic，报错信息与配置项毫无关系。
			name:    "负数的落盘间隔拒绝启动",
			modules: base(map[string]string{"cache": baseCache + "  memory:\n    save_interval: -1\n"}),
			wantErr: "save_interval",
		},
		{
			// 同一类笔误的另外两项：0 是「用默认值」，只有负数要拒绝。
			name:    "负数的连接寿命拒绝启动",
			modules: base(map[string]string{"database": baseDB + "  max_lifetime: -1\n"}),
			wantErr: "max_lifetime",
		},
		{
			name:    "负数的 Redis 超时拒绝启动",
			modules: base(map[string]string{"cache": baseCache + "  redis:\n    dial_timeout: -1\n"}),
			wantErr: "dial_timeout",
		},
		{
			name:    "生产禁止种子账号",
			modules: base(map[string]string{"database": baseDB + "  seed: true\n"}),
			wantErr: "database.seed",
		},
		{
			// 生产不允许继承「本地容器没有证书」的 disable 兜底。
			name: "Postgres 生产必须显式声明 sslmode",
			modules: base(map[string]string{
				"database": "database:\n  driver: postgres\n  host: db\n  user: app\n  name: app\n",
			}),
			wantErr: "sslmode",
		},
		{
			name:    "生产密钥长度不足",
			modules: base(map[string]string{"jwt": "jwt:\n  secret: \"short\"\n"}),
			wantErr: "32",
		},
		{
			name:    "令牌有效期必须为正",
			modules: base(map[string]string{"jwt": baseJWT + "  expire: -1\n"}),
			wantErr: "jwt.expire",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(writeModules(t, c.modules), "")
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("期望加载成功，实际报错: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("期望报错包含 %q，实际加载成功", c.wantErr)
			}
			if !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("错误信息 = %q，期望包含 %q", err, c.wantErr)
			}
		})
	}
}

// TestCORSOriginsNormalized 验证环境变量里的白名单会被去掉空格与空项。
//
// 白名单是精确匹配，带空格的项永远命不中，而现象只是浏览器里一句 CORS 报错。
func TestCORSOriginsNormalized(t *testing.T) {
	t.Setenv("APP_HTTP_CORS_ORIGINS", " https://a.example.com , ,https://b.example.com ")

	cfg, err := Load(writeModules(t, map[string]string{"jwt": "jwt:\n  secret: test-secret\n"}), "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}

	want := []string{"https://a.example.com", "https://b.example.com"}
	if len(cfg.HTTP.CORSOrigins) != len(want) {
		t.Fatalf("cors_origins = %v，期望 %v", cfg.HTTP.CORSOrigins, want)
	}
	for i := range want {
		if cfg.HTTP.CORSOrigins[i] != want[i] {
			t.Errorf("cors_origins[%d] = %q，期望 %q", i, cfg.HTTP.CORSOrigins[i], want[i])
		}
	}
}

// TestExampleTemplatesLoad 守住仓库里的模块示例文件本身能被加载。
//
// 示例文件不参与编译，也不会被别的用例读到：新增一条校验/字段之后，最容易漏的就是它们。
// 每个模块取它用于生成的那份示例（database 有多份驱动示例，逐份都要能加载），
// 复制成 <module>.yml 后单独加载，断言能通过校验。
func TestExampleTemplatesLoad(t *testing.T) {
	// 生产需要密钥：示例里留的是开发用固定串，单独加载一个模块时其它模块走默认值。
	t.Setenv("APP_JWT_SECRET", strings.Repeat("k", 32))

	for _, module := range moduleFiles {
		for _, example := range exampleFiles(module) {
			path := filepath.Join("..", "..", "configs", example)
			if _, err := os.Stat(path); err != nil {
				t.Errorf("缺少示例文件 %s: %v", example, err)
				continue
			}
			t.Run(example, func(t *testing.T) {
				dir := t.TempDir()
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("读取示例: %v", err)
				}
				if err := os.WriteFile(filepath.Join(dir, module+".yml"), data, 0o600); err != nil {
					t.Fatalf("写临时配置: %v", err)
				}
				// postgres / mysql 示例连的是本地容器，只校验配置本身，不建立连接。
				if _, err := Load(dir, ""); err != nil {
					t.Fatalf("示例未通过校验: %v", err)
				}
			})
		}
	}
}

// TestGeneratesDatabaseFromSQLiteExample 钉住 database 的默认示例：
// 有多份驱动示例时，未指定驱动应生成 sqlite 那份（与内置默认驱动一致）。
func TestGeneratesDatabaseFromSQLiteExample(t *testing.T) {
	dir := t.TempDir()
	// jwt.secret 是必填项，与 database 无关也要给一份合法的。
	if err := os.WriteFile(filepath.Join(dir, "jwt.yml.example"), []byte("jwt:\n  secret: test-secret\n"), 0o600); err != nil {
		t.Fatalf("写 jwt 示例: %v", err)
	}
	for _, name := range databaseExamples {
		content := map[string]string{
			"database.sqlite.yml.example":   "database:\n  driver: sqlite\n  max_open: 7\n",
			"database.postgres.yml.example": "database:\n  driver: postgres\n  host: db\n  user: app\n  name: app\n",
			"database.mysql.yml.example":    "database:\n  driver: mysql\n  host: db\n  user: app\n  name: app\n",
		}[name]
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("写示例 %s: %v", name, err)
		}
	}

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.Database.Driver != DriverSQLite {
		t.Errorf("database.driver = %q，期望默认取 sqlite 示例", cfg.Database.Driver)
	}
	if cfg.Database.MaxOpen != 7 {
		t.Errorf("database.max_open = %d，期望来自 sqlite 示例的 7", cfg.Database.MaxOpen)
	}
	if _, err := os.Stat(filepath.Join(dir, "database.yml")); err != nil {
		t.Errorf("期望生成 database.yml: %v", err)
	}
}

// TestGeneratesFromExample：只有 .example 时，加载会自动生成同名 .yml（幂等）。
func TestGeneratesFromExample(t *testing.T) {
	dir := t.TempDir()
	example := "jwt:\n  secret: from-example\n"
	if err := os.WriteFile(filepath.Join(dir, "jwt.yml.example"), []byte(example), 0o600); err != nil {
		t.Fatalf("写示例: %v", err)
	}

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.JWT.Secret != "from-example" {
		t.Errorf("jwt.secret = %q，期望来自示例生成的 jwt.yml", cfg.JWT.Secret)
	}
	if _, err := os.Stat(filepath.Join(dir, "jwt.yml")); err != nil {
		t.Errorf("期望生成 jwt.yml: %v", err)
	}
}
