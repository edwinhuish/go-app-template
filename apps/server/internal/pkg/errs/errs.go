// Package errs 定义业务错误码与错误包装。
//
// 约定：错误码前三位与 HTTP 状态码对齐（40001 -> 400），
// handler 不必为每个错误单独挑状态码，前端也能按前三位做统一分支。
package errs

import (
	"errors"
	"fmt"
	"net/http"
)

// Code 是业务错误码。
type Code int

const (
	// CodeOK 表示成功。
	CodeOK Code = 0

	// CodeInvalidParam 参数错误（400）。业务侧主动判定的参数问题用这个。
	CodeInvalidParam Code = 40001
	// CodeUnprocessable 请求语义无法处理（422）：框架级校验失败——绑定/校验器
	// 在进入业务逻辑之前就把请求拒了（字段缺失、类型不符、path 参数非法等）。
	// 它与 40001 的分工：40001 是「业务规则说不行」，42201 是「请求本身格式就不对」，
	// 两者由不同层产生，前端都按「展示 message」处理。
	CodeUnprocessable Code = 42201
	// CodeUnauthorized 未登录或登录态失效（401）。
	CodeUnauthorized Code = 40101
	// CodeForbidden 已登录但无权限（403）。
	CodeForbidden Code = 40301
	// CodeNotFound 资源不存在（404）。
	CodeNotFound Code = 40401
	// CodeConflict 唯一约束或状态冲突（409）。
	CodeConflict Code = 40901
	// CodeTooManyRequests 请求过于频繁（429）。
	CodeTooManyRequests Code = 42901
	// CodeInternal 服务内部错误（500）。
	CodeInternal Code = 50001
	// CodeTimeout 请求处理超时（504）。
	CodeTimeout Code = 50401
	// CodePluginUnavailable 插件不可用（503）。
	//
	// 与 40401 分工明确：40401 是「这个插件没装 / 被禁用」——路由不存在；
	// 50301 是「插件装了，但装载失败或运行时炸了」——路由在，服务不可用。
	// 前端与监控据此区分「路径写错了」与「插件坏了」。
	CodePluginUnavailable Code = 50301
)

// HTTPStatus 把业务错误码映射为 HTTP 状态码。
func (c Code) HTTPStatus() int {
	switch c / 100 {
	case 400:
		return http.StatusBadRequest
	case 422:
		return http.StatusUnprocessableEntity
	case 401:
		return http.StatusUnauthorized
	case 403:
		return http.StatusForbidden
	case 404:
		return http.StatusNotFound
	case 409:
		return http.StatusConflict
	case 429:
		return http.StatusTooManyRequests
	case 504:
		return http.StatusGatewayTimeout
	case 503:
		return http.StatusServiceUnavailable
	case 500:
		return http.StatusInternalServerError
	}
	if c == CodeOK {
		return http.StatusOK
	}
	return http.StatusInternalServerError
}

// Error 是带业务码的错误。实现 Unwrap 后，errors.Is / errors.As 仍可判断底层错误。
type Error struct {
	Code Code
	Msg  string
	err  error
}

// New 构造一个只带业务码与文案的错误。
func New(code Code, msg string) *Error { return &Error{Code: code, Msg: msg} }

func (e *Error) Error() string {
	if e.err != nil {
		return fmt.Sprintf("%d: %s: %v", e.Code, e.Msg, e.err)
	}
	return fmt.Sprintf("%d: %s", e.Code, e.Msg)
}

// Unwrap 暴露底层错误，供 errors.Is 使用。
func (e *Error) Unwrap() error { return e.err }

// StatusCode 让 *Error 实现标准 HTTP 状态码接口。
//
// huma 的错误出口（humaframe.wrap）直接读它挑状态码：业务错误即使有人换掉
// wrap、回落到 huma 默认的那一个，状态码也不会一律变成 500。
func (e *Error) StatusCode() int { return e.Code.HTTPStatus() }

// WithMsg 返回替换文案后的副本，避免修改包级变量。
func (e *Error) WithMsg(msg string) *Error {
	cp := *e
	cp.Msg = msg
	return &cp
}

// Wrap 保留业务码并挂上底层错误，用于日志追溯。
func Wrap(err error, code Code, msg string) *Error {
	return &Error{Code: code, Msg: msg, err: err}
}

// From 尝试把任意错误还原成 *Error，非业务错误返回 ok=false。
func From(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// 常用错误。需要不同文案时用 WithMsg 复制一份，不要改这里的值。
var (
	ErrNotFound        = New(CodeNotFound, "资源不存在")
	ErrUnauthorized    = New(CodeUnauthorized, "未登录或登录状态已失效")
	ErrForbidden       = New(CodeForbidden, "没有操作权限")
	ErrConflict        = New(CodeConflict, "数据已存在或状态冲突")
	ErrTooManyRequests = New(CodeTooManyRequests, "请求过于频繁，请稍后再试")
	ErrTimeout         = New(CodeTimeout, "请求处理超时，请稍后重试")
	// ErrPluginUnavailable 的文案是插件不可用时的唯一对外说法：
	// 装不上、跑挂了、响应超限都归它，真实原因只进日志。
	ErrPluginUnavailable = New(CodePluginUnavailable, "插件不可用")
	// ErrInternal 的文案是**唯一**允许出现在 5xx 响应里的那句：具体原因进日志。
	// response.Fail 会用它覆盖任何映射到 500 的文案，所以业务侧写「查询账号失败」
	// 之类的细节也不会透到客户端。
	ErrInternal = New(CodeInternal, "服务器内部错误")
)

// BadRequest 构造参数错误（业务侧判定的 400）。
func BadRequest(msg string) *Error { return New(CodeInvalidParam, msg) }

// Unprocessable 构造框架级校验失败（422）。给 HTTP 层的绑定/校验管道用，
// service 的业务校验不该用它。
func Unprocessable(msg string) *Error { return New(CodeUnprocessable, msg) }

// FromStatus 把 HTTP 状态码翻成本项目对应的业务错误（文案取码表里的默认值）。
//
// 用于「框架或第三方库已经决定了状态码、但没给业务码」的场合（典型是 huma 的
// 绑定/校验错误）：按状态码映射比折成 500 更接近事实，也比把英文 title 透给前端好。
// 未知状态码一律当内部错误——宁可报 500，也不要凭空造一个码表里没有的业务码。
func FromStatus(status int) *Error {
	switch status {
	case http.StatusBadRequest:
		return BadRequest("请求参数格式不正确")
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusConflict:
		return ErrConflict
	case http.StatusTooManyRequests:
		return ErrTooManyRequests
	case http.StatusGatewayTimeout:
		return ErrTimeout
	case http.StatusServiceUnavailable:
		return ErrPluginUnavailable
	default:
		return ErrInternal
	}
}
