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
// 拆分的目的：换数据库只改 database.yml，改端口只改 http.yml，一份文件只讲一件事。
// 仓库提交这 6 份基线（正常 .yml），它们是「开箱即用」的默认值；本地把值改到 .env 里，
// 不改这几份文件——差异全走环境变量，基线才不会被本地改动污染。
var moduleFiles = []string{"app", "http", "database", "cache", "jwt", "log", "plugin"}

// Load 从 dir 解析配置，再叠加 .env 与环境变量，最后补默认值并校验。
//
// 加载源有三种，按以下顺序择一（命中即停）：
//
//  1. 单文件 dir/configs.yml 或 dir/configs.yaml  —— 显式选择单文件形态
//  2. dir/configs/ 目录（内含任意 *.yml）        —— 按模块拆分的形态
//  3. 都没有                                       —— 在 dir/configs/ 下生成基线，再按 2 加载
//
// dir 是「配置所在的那层目录」，默认是进程当前目录 "."：所以既支持 `./configs.yml`，
// 也支持 `./configs/*.yml`。传入其它路径也只是换一个查找基准。
//
// 优先级（从高到低）：
//
//	真实环境变量（可带 ENV_PREFIX 前缀） > .env（永远裸名） > 配置文件 > 内置默认值
//
// prefix 是编译期注入的环境变量前缀（如 "ORDERS"）；为空时**无前缀**，变量就是裸名
// （HTTP_ADDR、DATABASE_DSN）。prefix 只作用于真实环境变量，.env 永远按裸名读取——
// 否则每改一次前缀就得把 .env 里所有键重写一遍。
func load(dir, prefix string) (*Config, error) {
	src, files, err := resolveConfigSource(dir)
	if err != nil {
		return nil, err
	}

	// 项目根用于定位 .env：.env 约定放在含 go.mod 的那层目录。
	root := projectRoot(dir)

	// 环境变量优先级最高，先把真实环境变量拍快照，再加载 .env：
	// godotenv.Load 不覆盖已存在的变量，于是 .env 只会补齐缺的那些，
	// 天然实现「环境变量 > .env」。
	snapshot := snapshotEnv()

	v := viper.New()
	v.SetConfigType("yaml")
	if src == sourceSingle {
		v.SetConfigFile(files[0])
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("解析配置文件 %s: %w", files[0], err)
		}
	} else {
		for _, path := range files {
			v.SetConfigFile(path)
			if err := v.MergeInConfig(); err != nil {
				return nil, fmt.Errorf("解析配置文件 %s: %w", path, err)
			}
		}
	}

	dotenv := filepath.Join(root, ".env")
	if err := loadDotEnv(dotenv); err != nil {
		return nil, err
	}

	envPrefixName := envPrefix(prefix)

	applied := applyEnvOverrides(v, envPrefixName, snapshot)

	var cfg Config
	if err := v.Unmarshal(&cfg, viper.DecoderConfigOption(func(dc *mapstructure.DecoderConfig) {
		dc.TagName = "yaml"
		// 环境变量一律是字符串，int/bool/指针都要靠弱类型转换落地。
		dc.WeaklyTypedInput = true
		// 列表与 map 要单独处理：弱类型转换会把 "a,b" 整体塞成一个元素。
		dc.DecodeHook = mapstructure.ComposeDecodeHookFunc(stringToSlice, stringToMap)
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

// 加载源形态。
const (
	sourceSingle = "single" // 单文件：dir/configs.yml 或 dir/configs.yaml
	sourceDir    = "dir"    // 目录：dir/configs/*.yml
	sourceGen    = "gen"    // 缺省：生成 dir/configs/*.yml 后按目录加载
)

// resolveConfigSource 决定配置从哪儿读，返回形态与要加载的文件清单。
//
// 优先单文件：显式放了 configs.yml 就说明使用者想用一份文件，此时不再看 configs/ 目录
// （两处同时存在会让「改了在这儿、读的在那儿」这种事无法排查）。
func resolveConfigSource(dir string) (src string, files []string, err error) {
	for _, name := range []string{"configs.yml", "configs.yaml"} {
		path := filepath.Join(dir, name)
		if fi, statErr := os.Stat(path); statErr == nil && !fi.IsDir() {
			return sourceSingle, []string{path}, nil
		}
	}

	confDir := filepath.Join(dir, "configs")
	if matches, globErr := filepath.Glob(filepath.Join(confDir, "*.yml")); globErr == nil && len(matches) > 0 {
		return sourceDir, sortModuleFiles(confDir, matches), nil
	}

	// 都没有：在 configs/ 下生成基线。目录里有别的配置（如 configs.yaml）时也进来，
	// 但不视为「已配置」——只保证生成到 configs/ 内，且只生成一份形态。
	if err := generateBaseline(confDir); err != nil {
		return "", nil, err
	}
	matches, globErr := filepath.Glob(filepath.Join(confDir, "*.yml"))
	if globErr != nil {
		return "", nil, fmt.Errorf("枚举配置目录 %s: %w", confDir, globErr)
	}
	return sourceGen, sortModuleFiles(confDir, matches), nil
}

// sortModuleFiles 按 moduleFiles 的顺序返回存在的模块文件，保证合并顺序稳定。
func sortModuleFiles(dir string, found []string) []string {
	existing := make(map[string]string, len(found))
	for _, p := range found {
		existing[strings.TrimSuffix(filepath.Base(p), ".yml")] = p
	}
	out := make([]string, 0, len(existing))
	for _, m := range moduleFiles {
		if p, ok := existing[m]; ok {
			out = append(out, p)
			delete(existing, m)
		}
	}
	// 目录里不属于模块清单的 *.yml（自定义扩展）也一并加载，排在标准模块之后。
	for _, p := range found {
		if _, ok := existing[strings.TrimSuffix(filepath.Base(p), ".yml")]; ok {
			out = append(out, p)
		}
	}
	return out
}

// generateBaseline 在 confDir 下写入 6 份模块基线（内容同仓库内的 *_template 常量）。
// 已存在的文件不覆盖（幂等）。写失败不阻断启动：接下来的加载会退化到内置默认值。
func generateBaseline(confDir string) error {
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		return fmt.Errorf("创建配置目录 %s: %w", confDir, err)
	}
	for m, content := range baselineTemplates {
		path := filepath.Join(confDir, m+".yml")
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return fmt.Errorf("生成配置 %s: %w", path, err)
		}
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
//
// 前缀规则（方案 Z）：
//   - 真实环境变量：优先带前缀名（prefix 非空时，如 ORDERS_HTTP_ADDR），
//     再退化到裸名（HTTP_ADDR）——这样既支持「多套服务共用一台机器时加前缀隔离」，
//     又不要求每次部署都改前缀。
//   - .env：永远按裸名读取（HTTP_ADDR），prefix 不参与。
//
// 空串语义：真实环境变量为空串视为「未设置」，保持文件里（或 .env 补的）值；
// .env 里写了空串则等同于没写，同样保持文件值。
func applyEnvOverrides(v *viper.Viper, prefix string, snapshot map[string]string) []string {
	keys := envKeys()

	applied := make([]string, 0, len(keys))

	for _, key := range keys {
		// map 类型的键与列表分开处理：DATABASE_PARAMS 走字符串解析（见 stringToMap），
		// 其它叶子字段走普通覆盖。
		name, val, ok := pickEnv(key, prefix, snapshot)
		if !ok || val == "" {
			continue
		}
		// 以字符串写回，靠 Unmarshal 的 WeaklyTypedInput + DecodeHook 落地成目标类型。
		v.Set(key, val)
		applied = append(applied, name)
	}
	return applied
}

// pickEnv 为一个配置项找出该用哪个环境变量、以及它的值。
//
// 优先级：带前缀的真实环境变量 > 裸名真实环境变量 > .env 裸名。
func pickEnv(key, prefix string, snapshot map[string]string) (name, val string, ok bool) {
	bare := envName("", key)
	if prefix != "" {
		prefixed := envName(prefix, key)
		if v, found := snapshot[prefixed]; found {
			return prefixed, v, true
		}
	}
	if v, found := snapshot[bare]; found {
		return bare, v, true
	}
	// .env 补进来的值（godotenv 已写进进程环境，但不在快照里），只认裸名。
	if v, found := os.LookupEnv(bare); found {
		return bare, v, true
	}
	return "", "", false
}

// stringToSlice 让 `HTTP_CORS_ORIGINS=https://a,https://b` 覆盖成两项。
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

// stringToMap 让 `DATABASE_PARAMS="sslmode=require,TimeZone=UTC"` 覆盖成 map。
//
// 生产 PostgreSQL 必须设 sslmode，而 params 是 map、没有环境变量出口时只能改 yaml，
// 违背「差异全走 .env」。这里按逗号分项、按第一个等号分键值，值的空格保留
// （时区名里可能有空格，如 Asia/Shanghai 没有，但 search_path 之类可能有）。
func stringToMap(from, to reflect.Type, data any) (any, error) {
	if from.Kind() != reflect.String || to.Kind() != reflect.Map {
		return data, nil
	}
	if to.Key().Kind() != reflect.String || to.Elem().Kind() != reflect.String {
		return data, nil
	}
	raw, ok := data.(string)
	if !ok {
		return data, nil
	}

	out := make(map[string]string)
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, v, found := strings.Cut(item, "=")
		if !found {
			return nil, fmt.Errorf("映射项 %q 缺少 '='（期望 key=value，多项用逗号分隔）", item)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}
