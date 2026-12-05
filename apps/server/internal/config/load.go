package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

// moduleFiles 是 configs 目录下按模块拆分的配置文件名（不含扩展名）。
//
// 拆分的目的：换数据库只改 database.yml，改端口只改 http.yml，一份文件只讲一件事；
// 仓库里只提交 <module>.yml.example，运行用的 <module>.yml 由程序在缺失时从示例生成，
// 因此本地改默认值不会污染仓库。
var moduleFiles = []string{"app", "http", "database", "cache", "jwt", "log"}

// databaseExamples 是 database 模块的驱动专用示例，按「默认优先」排列。
//
// 键名在各驱动间一致（driver/dsn/host/port/user/password/name/params），差异在取值：
// sqlite 给文件路径、postgres 给 sslmode、mysql 给 charset/collation。因此分开示例，
// 换库时把对应那份复制成 database.yml 即可，不用逐项对照注释改。
//
// 默认取第一份（sqlite）：未指定驱动时项目本来就走 SQLite + 内存缓存。
var databaseExamples = []string{
	"database.sqlite.yml.example",
	"database.postgres.yml.example",
	"database.mysql.yml.example",
}

// exampleFiles 返回生成 <module>.yml 时可用的示例文件名（按优先级）。
//
// 只有 database 有多份；其余模块一份示例对应一个模块。
func exampleFiles(module string) []string {
	if module == "database" {
		return databaseExamples
	}
	return []string{module + ".yml.example"}
}

// Load 从 dir 目录加载各模块配置，再叠加 .env 与环境变量，最后补默认值并校验。
//
// 优先级（从高到低）：
//
//	环境变量 > dir 所在项目根的 .env 文件 > dir 下的 <module>.yml
//
// prefix 是编译期注入的环境变量前缀（如 "ORDERS_"）；为空时按 app.name 推导（见 envPrefixFor）。
// 空串环境变量视为「未设置」，保持文件值——容器编排里 `VAR=${VAR}` 展开成空串很常见，
// 那种情况不该把生产密钥清空。
// load 是 Load 的实际实现，独立一层是为了让 config.go 里的 Load 保持薄封装、便于阅读。
func load(dir, prefix string) (*Config, error) {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("配置目录 %s 不存在或不是目录", dir)
	}

	// 项目根用于定位 .env：.env 约定放在含 go.mod 的那层目录。
	root := projectRoot(dir)

	// 环境变量优先级最高，先把真实环境变量拍快照，再加载 .env：
	// godotenv.Load 不覆盖已存在的变量，于是 .env 只会补齐缺的那些，
	// 天然实现「环境变量 > .env」。
	snapshot := snapshotEnv()

	v := viper.New()
	v.SetConfigType("yaml")
	for _, m := range moduleFiles {
		path := filepath.Join(dir, m+".yml")
		if err := ensureFromExample(dir, m); err != nil {
			return nil, err
		}
		if _, err := os.Stat(path); err != nil {
			// 没有 .yml 也没有 .example：该模块全走内置默认值，不视为错误。
			continue
		}
		v.SetConfigFile(path)
		if err := v.MergeInConfig(); err != nil {
			return nil, fmt.Errorf("解析配置文件 %s: %w", path, err)
		}
	}

	dotenv := filepath.Join(root, ".env")
	if err := loadDotEnv(dotenv); err != nil {
		return nil, err
	}

	// 前缀优先级：编译期注入 > 文件里的 app.name。app.name 本身不读环境变量（自指），
	// 所以这里必须取「文件值」，即此刻 viper 里的 app.name。
	envPrefixName := envPrefix(prefix, v.GetString("app.name"))

	applied := applyEnvOverrides(v, envPrefixName, snapshot)

	var cfg Config
	if err := v.Unmarshal(&cfg, viper.DecoderConfigOption(func(dc *mapstructure.DecoderConfig) {
		dc.TagName = "yaml"
		// 环境变量一律是字符串，int/bool/指针都要靠弱类型转换落地。
		dc.WeaklyTypedInput = true
		// 列表要单独处理：弱类型转换会把 "a,b" 整体塞成一个元素。
		dc.DecodeHook = stringToSlice
	})); err != nil {
		return nil, fmt.Errorf("解码配置失败（本次应用的环境变量：%s）: %w",
			strings.Join(applied, " "), err)
	}

	cfg.applyDefaults()

	// 环境可能在 APP_ENV 里被改写，安全默认值要等两轮覆盖都结束再定。
	cfg.Database.prod = cfg.IsProd()

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ensureFromExample 在 dir/<m>.yml 缺失时，从该模块的示例复制一份。
//
// 只在缺失时写：幂等，且不会覆盖使用者已经改过的 .yml。示例也不存在时什么都不做。
// 生成失败（如只读文件系统）不阻断启动：接下来的加载会退化到「该模块全用默认值」，
// 比「配置文件明明在却因为写一个副本而拒绝启动」更合适。
//
// database 有多份驱动示例（见 databaseExamples），按顺序取第一份存在的：
// 默认是 sqlite 那份，与「未指定驱动即 SQLite」一致。
func ensureFromExample(dir, module string) error {
	dst := filepath.Join(dir, module+".yml")
	if _, err := os.Stat(dst); err == nil {
		return nil
	}

	for _, name := range exampleFiles(module) {
		src := filepath.Join(dir, name)
		data, err := os.ReadFile(src)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("读取配置示例 %s: %w", src, err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return fmt.Errorf("从示例生成配置 %s: %w", dst, err)
		}
		return nil
	}
	return nil
}

// projectRoot 从 dir 向上找到含 go.mod 的目录；找不到时退回 dir 本身。
func projectRoot(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	for d := abs; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return abs
		}
	}
}

// loadDotEnv 读取 .env；文件不存在时忽略，其余错误（格式非法等）原样上报。
func loadDotEnv(path string) error {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("读取 .env %s: %w", path, err)
	}
	if err := godotenv.Load(path); err != nil {
		return fmt.Errorf("解析 .env %s: %w", path, err)
	}
	return nil
}

// snapshotEnv 记录加载 .env 之前的进程环境变量。
//
// 用它区分「来自真实环境变量」与「由 .env 补进来」的值：只有前者在为空串时才代表
// 显式清空，后者为空串等同于未设置。
func snapshotEnv() map[string]string {
	env := os.Environ()
	out := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// applyEnvOverrides 把环境变量写进 viper，返回本次真正生效的变量名（用于报错时给线索）。
//
// 变量名不是手写的清单，而是从结构体推导（envKeys）：加一个字段就自动多一个环境变量。
// 前缀已在调用方解析好（编译期注入 > app.name 推导）；app.name 决定前缀本身，
// 不能走环境变量（自指）；map 类型的键（database.params）没有出口——按驱动解释，
// 硬塞一个字符串会拼出非法连接串。
//
// 空串语义：真实环境变量为空串视为「未设置」，保持文件里（或 .env 补的）值；
// .env 里写了空串则等同于没写，同样保持文件值。
func applyEnvOverrides(v *viper.Viper, prefix string, snapshot map[string]string) []string {
	keys := envKeys()

	applied := make([]string, 0, len(keys))

	for _, key := range keys {
		if key == "app.name" {
			// 自指：它决定前缀，再让它走环境变量就没有答案了。重命名请改配置文件。
			continue
		}

		name := envName(prefix, key)
		val, ok := lookupEnvironment(snapshot, name)
		if !ok || val == "" {
			// 空串保持文件值；文件里也没有时用内置默认值。
			continue
		}
		// 以字符串写回，靠 Unmarshal 的 WeaklyTypedInput 落地成目标类型。
		v.Set(key, val)
		applied = append(applied, name)
	}
	return applied
}

// lookupEnvironment 优先取快照（真实环境变量），快照里没有再读进程环境（.env 补齐的值）。
func lookupEnvironment(snapshot map[string]string, name string) (string, bool) {
	if val, ok := snapshot[name]; ok {
		return val, true
	}
	return os.LookupEnv(name)
}

// stringToSlice 让 `APP_HTTP_CORS_ORIGINS=https://a,https://b` 覆盖成两项。
//
// 弱类型转换只会把整串塞进一个元素（于是跨域全部失效且不报错），必须显式按逗号拆，
// 并顺手去掉首尾空格与空项——环境变量里带空格是最常见的手滑。
func stringToSlice(from, to reflect.Type, data any) (any, error) {
	if from.Kind() != reflect.String || to.Kind() != reflect.Slice {
		return data, nil
	}
	raw, ok := data.(string)
	if !ok {
		return data, nil
	}

	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out, nil
}
