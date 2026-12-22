// Package pluginhost 是 QuickJS 插件宿主：把插件产物装载进受限的 JS 运行时，
// 并把 HTTP 请求桥接成插件能理解的结构。
//
// 这一包是宿主侧的唯一入口，也是安全边界的所在：VM 生命周期、单 goroutine 亲和、
// 超时中断、能力判权、身份注入、响应上限都收在这里。业务包不 import QuickJS，
// 出问题只查这一处。
package pluginhost

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

//go:embed capabilities.json
var capabilitiesJSON []byte

// Capability 是一个能力：名字 + 允许的动作 + 限制。
type Capability struct {
	Name    string   `json:"name"`
	Summary string   `json:"summary"`
	Actions []string `json:"actions"`
	Limits  Limits   `json:"limits"`
}

// Limits 是能力自身的限制项。
type Limits struct {
	// MaxValueBytes 是单个存储值的字节上限，0 表示不限制。
	MaxValueBytes int `json:"max_value_bytes"`
}

// Action 是能力目录里已登记的一个动作，路径形如 "storage.read"。
type Action struct {
	// Path 是完整路径，插件声明的权限与它逐字相同。
	Path string
	// Capability 是所属能力名。
	Capability string
	// Name 是动作名。
	Name string
	// Limits 是所属能力的限制。
	Limits Limits
}

// DenyReason 说明一次能力查找为什么没通过。
type DenyReason int

const (
	// DenyNone 表示查找成功。
	DenyNone DenyReason = iota
	// DenyUnknownPath：路径没有登记（能力名或动作名不认识，含通配符写法）。
	DenyUnknownPath
	// DenyReserved：路径命中保留字。保留字是「将来也许会开」的能力名，
	// 现在没有登记任何动作，因此一律拒绝而不是放行。
	DenyReserved
)

func (r DenyReason) String() string {
	switch r {
	case DenyNone:
		return "none"
	case DenyReserved:
		return "reserved"
	default:
		return "unknown_path"
	}
}

// Catalog 是能力目录的查询视图。
//
// 目录是**唯一事实来源**：宿主按它判权，插件侧的类型定义也由它生成
// （根目录 `task types:sync`）。改能力只改这一份，两边同时变——
// 手写两份必然漂移，而漂移的方向通常是「宿主放行了插件没声明的东西」。
type Catalog struct {
	version  int
	caps     map[string]Capability
	reserved map[string]struct{}
}

// Version 返回目录版本号。
func (c *Catalog) Version() int { return c.version }

// Lookup 按精确路径查找一个已登记的动作。
//
// 精确匹配，不支持通配符："storage.*"、"*" 这类路径一律按未登记处理。
// 「声明即接口」要求目录里的路径与插件声明的路径逐字相同；
// 有了通配符，「只声明了 storage.read 却拿到 storage.write」就看不出来了。
func (c *Catalog) Lookup(path string) (Action, DenyReason) {
	name, action, ok := strings.Cut(path, ".")
	if !ok || name == "" || action == "" || strings.Contains(action, ".") {
		return Action{}, DenyUnknownPath
	}
	if _, isReserved := c.reserved[name]; isReserved {
		return Action{}, DenyReserved
	}
	cap, ok := c.caps[name]
	if !ok {
		return Action{}, DenyUnknownPath
	}
	for _, a := range cap.Actions {
		if a == action {
			return Action{Path: path, Capability: name, Name: action, Limits: cap.Limits}, DenyNone
		}
	}
	return Action{}, DenyUnknownPath
}

// Paths 返回目录里已登记的全部路径，按字典序排好。
func (c *Catalog) Paths() []string {
	out := make([]string, 0, len(c.caps)*2)
	for name, cap := range c.caps {
		for _, action := range cap.Actions {
			out = append(out, name+"."+action)
		}
	}
	sort.Strings(out)
	return out
}

// Filter 把插件声明的权限收敛成目录里登记过的路径。
//
// 这是**挂载期过滤**：未登记的路径（含保留字、通配符、拼错的路径）一律丢弃，
// 由调用方记一条警告。插件声明了 fs.read 也不会因此拿到能力。
func (c *Catalog) Filter(declared []string) (granted, rejected []string) {
	for _, path := range declared {
		if _, reason := c.Lookup(path); reason != DenyNone {
			rejected = append(rejected, path)
			continue
		}
		granted = append(granted, path)
	}
	sort.Strings(granted)
	sort.Strings(rejected)
	return granted, rejected
}

// DefaultCatalog 解析随包嵌入的能力目录。
//
// 目录是编译期嵌进来的静态文件，解析失败说明包本身坏了——直接返回错误，
// 不在这里兜一个「空目录」：空目录会让所有能力调用静默失败，比启动失败难查得多。
func DefaultCatalog() (*Catalog, error) {
	return ParseCatalog(capabilitiesJSON)
}

// catalogFile 是能力目录 JSON 的结构。
type catalogFile struct {
	Version      int          `json:"version"`
	Capabilities []Capability `json:"capabilities"`
	Reserved     []string     `json:"reserved"`
}

// ParseCatalog 解析并校验能力目录。
func ParseCatalog(data []byte) (*Catalog, error) {
	var f catalogFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("解析能力目录: %w", err)
	}
	if f.Version != 1 {
		return nil, fmt.Errorf("能力目录版本 %d 不受支持（当前支持 1）", f.Version)
	}

	c := &Catalog{
		version:  f.Version,
		caps:     make(map[string]Capability, len(f.Capabilities)),
		reserved: make(map[string]struct{}, len(f.Reserved)),
	}

	for _, cap := range f.Capabilities {
		if err := validateName(cap.Name); err != nil {
			return nil, fmt.Errorf("能力 %q: %w", cap.Name, err)
		}
		if len(cap.Actions) == 0 {
			return nil, fmt.Errorf("能力 %q 没有登记任何动作", cap.Name)
		}
		seen := make(map[string]struct{}, len(cap.Actions))
		for _, action := range cap.Actions {
			if err := validateName(action); err != nil {
				return nil, fmt.Errorf("能力 %q 的动作 %q: %w", cap.Name, action, err)
			}
			if _, dup := seen[action]; dup {
				return nil, fmt.Errorf("能力 %q 的动作 %q 重复登记", cap.Name, action)
			}
			seen[action] = struct{}{}
		}
		if _, dup := c.caps[cap.Name]; dup {
			return nil, fmt.Errorf("能力 %q 重复登记", cap.Name)
		}
		c.caps[cap.Name] = cap
	}

	for _, name := range f.Reserved {
		if err := validateName(name); err != nil {
			return nil, fmt.Errorf("保留字 %q: %w", name, err)
		}
		if _, clash := c.caps[name]; clash {
			return nil, fmt.Errorf("保留字 %q 与已登记能力重名", name)
		}
		c.reserved[name] = struct{}{}
	}

	return c, nil
}

// validateName 校验能力名与动作名。
//
// 只允许小写字母、数字与下划线：路径按 "." 分段，名字里再带 "." 或 "*"
// 就会让「精确匹配」这条规则出现第二种解释方式。
func validateName(name string) error {
	if name == "" {
		return fmt.Errorf("名字为空")
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '_':
		default:
			return fmt.Errorf("名字 %q 含非法字符 %q（只允许小写字母、数字与下划线）", name, r)
		}
	}
	return nil
}
