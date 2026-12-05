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
	confDir := filepath.Join(dir, "configs")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatalf("创建配置目录: %v", err)
	}
	for name, content := range modules {
		writeModuleFile(t, confDir, name, content)
	}
	return dir
}

// writeModuleFile 在 dir 下写 <name>.yml（保证 dir 看起来像模块目录）。
func writeModuleFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".yml"), []byte(content), 0o600); err != nil {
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

// TestLoadEnvOverride 验证环境变量（裸名）优先级高于配置文件。
func TestLoadEnvOverride(t *testing.T) {
	dir := writeModules(t, map[string]string{
		"http": "http:\n  addr: \":9000\"\n",
		"jwt":  "jwt:\n  secret: from-file\n",
	})

	t.Setenv("HTTP_ADDR", ":18080")
	t.Setenv("LOG_LEVEL", "debug")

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

// TestLoadSingleFileWins：放了 configs.yml 就走单文件，且不再看 configs/ 目录。
func TestLoadSingleFileWins(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "configs.yml"),
		[]byte("jwt:\n  secret: from-single\nhttp:\n  addr: \":7000\"\n"), 0o600); err != nil {
		t.Fatalf("写 configs.yml: %v", err)
	}
	// 目录里放一份不同的 http，单文件优先时应被忽略。
	os.MkdirAll(filepath.Join(dir, "configs"), 0o755)
	writeModuleFile(t, filepath.Join(dir, "configs"), "http", "http:\n  addr: \":9999\"\n")

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.JWT.Secret != "from-single" {
		t.Errorf("jwt.secret = %q，期望来自 configs.yml", cfg.JWT.Secret)
	}
	if cfg.HTTP.Addr != ":7000" {
		t.Errorf("http.addr = %q，期望来自 configs.yml 的 :7000", cfg.HTTP.Addr)
	}
}

// TestLoadGeneratesBaseline：空目录下自动生成 configs/*.yml 并加载。
func TestLoadGeneratesBaseline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JWT_SECRET", strings.Repeat("k", 32))

	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.JWT.Secret != strings.Repeat("k", 32) {
		t.Errorf("jwt.secret = %q，期望来自 JWT_SECRET 覆盖", cfg.JWT.Secret)
	}
	if _, err := os.Stat(filepath.Join(dir, "configs", "app.yml")); err != nil {
		t.Errorf("期望生成 configs/app.yml: %v", err)
	}
}

// TestLoadMissingModulesUseDefaults：某个模块缺失不视为错误，全走内置默认值。
func TestLoadMissingModulesUseDefaults(t *testing.T) {
	dir := writeModules(t, map[string]string{"jwt": "jwt:\n  secret: test-secret\n"})
	cfg, err := Load(dir, "")
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if cfg.HTTP.Addr != ":8080" {
		t.Errorf("http.addr = %q，期望内置默认 :8080", cfg.HTTP.Addr)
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
	t.Setenv("HTTP_CORS_ORIGINS", " https://a.example.com , ,https://b.example.com ")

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

// TestBaselineMatchesRepo 守住「代码里的基线常量」与「仓库里的 configs/*.yml」一致。
//
// 生成用的是常量、入库的是文件，两处不同步会导致「本地建的目录和仓库拉下来的不一样」，
// 而且不会有任何编译或测试报错——只有这条比对能发现。
func TestBaselineMatchesRepo(t *testing.T) {
	if len(baselineTemplates) != len(moduleFiles) {
		t.Fatalf("基线常量数量 = %d，期望 %d", len(baselineTemplates), len(moduleFiles))
	}
	for _, module := range moduleFiles {
		repoPath := filepath.Join("..", "..", "configs", module+".yml")
		repo, err := os.ReadFile(repoPath)
		if err != nil {
			t.Errorf("读取仓库基线 %s: %v", repoPath, err)
			continue
		}
		if string(repo) != baselineTemplates[module] {
			t.Errorf("configs/%s.yml 与 baselineTemplates[%q] 不一致：请两处同步修改", module, module)
		}
	}
}

// TestExampleTemplatesLoad 守住仓库里的模块基线文件本身能被加载。
//
// 基线不参与编译：新增一条校验/字段之后，最容易漏的就是它们。每个模块把
// configs/<module>.yml 复制进临时目录单独加载，断言能通过校验。
func TestExampleTemplatesLoad(t *testing.T) {
	// 基线里 jwt.secret 留空，给个开发用密钥让单独加载能过校验。
	t.Setenv("JWT_SECRET", strings.Repeat("k", 32))

	for _, module := range moduleFiles {
		path := filepath.Join("..", "..", "configs", module+".yml")
		t.Run(module, func(t *testing.T) {
			dir := t.TempDir()
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("读取基线: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, module+".yml"), data, 0o600); err != nil {
				t.Fatalf("写临时配置: %v", err)
			}
			if _, err := Load(dir, ""); err != nil {
				t.Fatalf("基线未通过校验: %v", err)
			}
		})
	}
}
