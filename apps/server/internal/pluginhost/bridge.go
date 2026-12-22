package pluginhost

import (
	"encoding/json"
	"errors"
	"fmt"
)

// capResult 是能力调用返回给插件的结构。
//
// 「被拒绝」不用异常表达：插件可以自己捕获并降级（例如回一个默认值），
// 而宿主仍然记下了这次拒绝（i.denied），据此决定最终给客户端什么状态码。
// 异常留给「宿主自己出错了」——那种情况插件处理不了。
type capResult struct {
	OK      bool   `json:"ok"`
	Kind    string `json:"kind,omitempty"`
	Message string `json:"message,omitempty"`
	Value   any    `json:"value"`
}

// 能力结果的 kind。插件按它分支，宿主按它判权。
const (
	kindPermission = "permission"
	kindBadRequest = "bad_request"
	kindError      = "error"
)

// bridge 是插件调用宿主能力的唯一入口。
//
// **二次判权**发生在这里：挂载期过滤决定「这个插件能拿到哪些能力」，
// 这里再按同一份能力目录逐条精确匹配一次。插件自己改了 permissions、
// 或者直接调了没声明的能力，都在这里被挡住——挂载期那道只是第一道防线。
func (i *Instance) bridge(args []any) (any, error) {
	if len(args) < 2 {
		return capFail(kindBadRequest, "能力调用参数不足"), nil
	}
	path, ok := args[0].(string)
	if !ok || path == "" {
		return capFail(kindBadRequest, "能力调用缺少路径"), nil
	}
	raw, _ := args[1].(string)

	action, reason := i.catalog.Lookup(path)
	if reason != DenyNone {
		msg := denyMessage(path, reason)
		i.denied = &Denied{Path: path, Reason: reason, Message: msg}
		return capFail(kindPermission, msg), nil
	}
	if !i.granted[path] {
		msg := "插件未声明该能力：" + path
		i.denied = &Denied{Path: path, Reason: DenyUnknownPath, Message: msg}
		return capFail(kindPermission, msg), nil
	}

	// 位置参数：payload 是 {"args":[...]}，与插件侧生成的类型签名一一对应。
	var payload struct {
		Args []any `json:"args"`
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			return capFail(kindBadRequest, "能力参数不是合法 JSON"), nil
		}
	}

	value, err := i.invoke(action, payload.Args)
	if err != nil {
		return capFail(kindError, err.Error()), nil
	}
	return capOK(value), nil
}

// invoke 执行一个已登记的动作。
//
// 新增能力时在这里加一条分支，同时在能力目录里登记它的动作与限制——
// 两处缺一不可：目录决定「能不能调」，这里决定「调了做什么」。
func (i *Instance) invoke(a Action, args []any) (any, error) {
	switch a.Capability {
	case "storage":
		return i.storage(a, args)
	default:
		return nil, fmt.Errorf("能力 %s 尚未实现", a.Path)
	}
}

// storage 是 storage 能力的实现：按插件隔离的键值存储。
//
// 隔离靠实例自身的 map——每个插件一份，插件之间看不到彼此的键。
// 单值上限来自能力目录（目录里没写时用兜底值）。
func (i *Instance) storage(a Action, args []any) (any, error) {
	key, _ := argString(args, 0)
	if key == "" {
		return nil, errors.New("storage 需要 key")
	}

	switch a.Name {
	case "read":
		value, ok := i.storageValues[key]
		if !ok {
			return nil, nil
		}
		return string(value), nil
	case "write":
		value, _ := argString(args, 1)
		limit := a.Limits.MaxValueBytes
		if limit <= 0 {
			limit = defaultMaxValueBytes
		}
		if len(value) > limit {
			return nil, fmt.Errorf("storage 单值 %d 字节，超过上限 %d 字节", len(value), limit)
		}
		if i.storageValues == nil {
			i.storageValues = map[string][]byte{}
		}
		i.storageValues[key] = []byte(value)
		return nil, nil
	default:
		return nil, fmt.Errorf("能力动作未实现：%s", a.Path)
	}
}

// argString 取位置参数里的第 n 个字符串。
func argString(args []any, n int) (string, bool) {
	if n >= len(args) {
		return "", false
	}
	s, ok := args[n].(string)
	return s, ok
}

// denyMessage 给出能力被拒的中文说明。
func denyMessage(path string, reason DenyReason) string {
	switch reason {
	case DenyReserved:
		return "能力 " + path + " 是保留字，当前未开放"
	default:
		return "能力 " + path + " 未登记"
	}
}

// capOK 构造成功结果。
func capOK(value any) capResult {
	return capResult{OK: true, Value: value}
}

// capFail 构造失败结果。
func capFail(kind, message string) capResult {
	return capResult{OK: false, Kind: kind, Message: message}
}
