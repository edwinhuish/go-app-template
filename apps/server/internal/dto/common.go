// Package dto 定义应用层的数据传输契约（请求 / 响应 / 查询条件）。
//
// service 层只依赖 dto，不感知 HTTP 框架；handler 只做转发。
// dto 刻意不 import model：契约层与持久化层解耦，改表结构不会连带改接口。
// 唯一的框架依赖是 huma 的 Schema 类型（LenientInt 的参数 schema 声明），
// 校验标签本身是框架中立的 schema 约束。
package dto

import (
	"strconv"
	"strings"
)

const (
	// DefaultPageSize 是未指定 page_size 时的每页条数。
	DefaultPageSize = 20
	// MaxPageSize 是每页条数上限，防止一次拉全表。
	MaxPageSize = 200
)

// LenientInt 是「宽松整数」：解析失败退化为 0，交给 Normalize 兜底。
//
// 为什么不用 huma 的参数解析直接吃数字：huma 对 int 类型参数按 strconv.ParseInt
// 解析（huma.go parseInto 的 built-in 分支先于 TextUnmarshaler 命中），非数字
// query 会变成 422，而对外承诺是「非法值归 1 / 归默认」。所以 query 侧声明为
// string（见 handler 的 input 结构体），用 ParseLenientInt 收敛到这个类型，
// 容错收在一处，Normalize 仍然只管范围。
type LenientInt int

// ParseLenientInt 把字符串收敛成整数，非法输入返回 0。
func ParseLenientInt(s string) LenientInt {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return LenientInt(v)
}

// PageQuery 是通用分页查询条件。解析结构体（带 query 标签）在 handler 侧，
// 这里是 service 用的纯条件对象，Normalize 只管范围。
type PageQuery struct {
	Page     LenientInt
	PageSize LenientInt
	// Keyword 是否使用由各资源自己决定；用到时按字面包含匹配，% 与 _ 不是通配符。
	Keyword string
}

// Normalize 修正非法分页参数，避免越界与全表扫描。
func (q *PageQuery) Normalize() {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize <= 0 {
		q.PageSize = DefaultPageSize
	}
	if q.PageSize > MaxPageSize {
		q.PageSize = MaxPageSize
	}
}

// PageResult 是分页响应体。
type PageResult[T any] struct {
	List     []T   `json:"list" required:"true"`
	Total    int64 `json:"total" required:"true"`
	Page     int   `json:"page" required:"true"`
	PageSize int   `json:"page_size" required:"true"`
}

// NewPageResult 构造分页响应；list 为 nil 时序列化成 []，前端不必判空。
func NewPageResult[T any](list []T, total int64, page, pageSize int) *PageResult[T] {
	if list == nil {
		list = make([]T, 0)
	}
	return &PageResult[T]{List: list, Total: total, Page: page, PageSize: pageSize}
}

// HealthStatus 是存活检查的响应体。
//
// Time 用字符串而不是 time.Time：健康检查是给机器看的，
// RFC3339 的字符串比再引入一层时间序列化规则更省事。
type HealthStatus struct {
	Status string `json:"status" required:"true"`
	Time   string `json:"time" required:"true"`
}
