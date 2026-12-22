// Package humaframe 是 huma 与本项目约定之间的接缝层。
//
// 本包收口 huma 一侧的全部「项目约定」：统一信封、业务码映射、
// 中文校验文案、request_id 注入——handler 只返回业务数据，形状由这里统一。
//
// 依赖方向：humaframe -> errs / ctxs / response / huma。
// 它是 server 的子包，不是 internal/pkg 叶子（需要读 ctxs 取 request_id），
// 也不被 handler 之外的层 import。
package humaframe

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/pkg/errs"
)

// Envelope 是成功响应的线格式。
//
// 成功响应的 Output.Body 直接用它（指针 *Envelope[T]）：huma 的 transformer
// 收到的是 Output.Body 字段本身的值，指针才能被 transformer 原地改写
// request_id（值字段改的是副本，改了也写不进响应）。
//
// Data 刻意不给 omitempty：空切片不能被省略（契约「list 空是 []」）。
// RequestID 也不给：契约说成功体与失败体都带 request_id，字段不留缺省。
//
// 四个字段都显式 required：注册侧开了 FieldsOptionalByDefault（放宽请求体
// 的必填要求），但这条放宽不该漏到响应 schema——
// 成功响应恒带全四个字段，文档里写成可选会让前端照着写防御代码。
//
// T 是载荷类型，必须写具体类型（Envelope[dto.NoteItem]）而不是 any：
// huma 反射 Output 类型生成响应 schema，写 any 会让文档里的 data 变成
// 无类型对象，前端拿不到字段形状——那等于把契约挪到前端手写一遍。
type Envelope[T any] struct {
	Code      int    `json:"code" required:"true"`
	Message   string `json:"message" required:"true"`
	Data      T      `json:"data" required:"true"`
	RequestID string `json:"request_id" required:"true"`
}

// OK 构造成功信封。成功文案恒为 ok：201 与 200 的区别看状态码，不看文案。
func OK[T any](data T) *Envelope[T] {
	return &Envelope[T]{Code: 0, Message: "ok", Data: data}
}

// SetRequestID 让 transformer 往信封里写 request_id。
//
// 用方法而不是让 transformer 认具体类型：信封是泛型的，
// transformer 拿到的值是 any，只能按接口断言——具体类型在编译期已定，
// 接口是唯一能同时覆盖 Envelope[NoteItem] 与 Envelope[PageResult] 的写法。
func (e *Envelope[T]) SetRequestID(id string) {
	e.RequestID = id
}

// envelopeError 是失败响应体：实现 huma.StatusError，GetStatus() 决定
// 最终写出的 HTTP 状态码。字段与 response.ErrorBody 完全一致：成功与失败
// 两条管道必须产出同一种形状。
type envelopeError struct {
	status    int
	Code      int    `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func (e *envelopeError) Error() string  { return e.Message }
func (e *envelopeError) GetStatus() int { return e.status }

// businessCode 把状态码翻成业务码。与 errs.FromStatus 同一意图，但 huma
// 抛的状态码集合更宽（422 校验、413 超限、415 非 JSON），且这些码不占 errs
// 码表的常量（它们由框架产生，不是业务侧构造的）。
func businessCode(status int) (errs.Code, bool) {
	switch status {
	case http.StatusBadRequest:
		return errs.CodeInvalidParam, true
	case http.StatusUnauthorized:
		return errs.CodeUnauthorized, true
	case http.StatusForbidden:
		return errs.CodeForbidden, true
	case http.StatusNotFound:
		return errs.CodeNotFound, true
	case http.StatusConflict:
		return errs.CodeConflict, true
	case http.StatusRequestEntityTooLarge:
		// 413 复用 40001：HTTP 状态码已把「太大」说清，契约如此约定。
		return errs.CodeInvalidParam, true
	case http.StatusUnprocessableEntity:
		return errs.CodeUnprocessable, true
	}
	return 0, false
}

// InstallErrorMapping 覆写 huma.NewErrorWithContext：huma 内生的一切错误
// （校验 422、绑定 400、未知路径 404、超限 413、非 JSON 415、handler 普通
// error 折成的 500）都经这一个函数翻成本项目的失败信封。
//
// 必须在注册任何路由之前调用（包级变量，晚改没有意义——错误路径第一次
// 请求就走）。文案统一中文：这些错误是给最终用户看的，hum 的英文 title
// （如 "Unprocessable Entity"）不该透出去。
//
// handler 返回的业务错误（*errs.Error）不走这里——register 的 wrap 里
// 已把它转成显式信封错误；只有「huma 自己产生的错误」和「handler 返回的
// 普通 error」进这个入口。
func InstallErrorMapping() {
	huma.NewErrorWithContext = func(hctx huma.Context, status int, msg string, detailErrs ...error) huma.StatusError {
		rid := ridFrom(hctx)

		// 超时不是「服务自己错了」：与 response.Fail 同一判断——报 500 会让人
		// 去翻代码。handler 返回的普通 error 被 huma 折成 500 时，原始 error
		// 附在 detailErrs 里，errors.Is 能穿透识别。
		if status == http.StatusInternalServerError {
			for _, e := range detailErrs {
				if errors.Is(e, context.DeadlineExceeded) {
					return &envelopeError{status: http.StatusGatewayTimeout,
						Code: int(errs.CodeTimeout), Message: errs.ErrTimeout.Msg, RequestID: rid}
				}
			}
		}

		// 非 JSON Content-Type（415）保持现状语义：400/40001。GetStatus()
		// 决定最终状态码，改 status 即改写响应。
		if status == http.StatusUnsupportedMediaType {
			status = http.StatusBadRequest
		}

		// 5xx 的文案无条件折叠（真实原因只进日志，response.Fail 同一规则）；
		// 401/403/404 有码表默认文案，英文 title 不透出。
		code, ok := businessCode(status)
		if !ok || status >= http.StatusInternalServerError {
			if status >= http.StatusInternalServerError {
				return &envelopeError{status: status, Code: int(errs.CodeInternal),
					Message: errs.ErrInternal.Msg, RequestID: rid}
			}
			// 码表外的 4xx（理论到不了这里，防御性兜底）：折成 500。
			return &envelopeError{status: http.StatusInternalServerError,
				Code: int(errs.CodeInternal), Message: errs.ErrInternal.Msg, RequestID: rid}
		}

		message := zhMessage(status, msg, detailErrs)
		if message == "" {
			message = defaultMessage(status)
		}
		return &envelopeError{status: status, Code: int(code), Message: message, RequestID: rid}
	}
}

// defaultMessage 是码表对应状态码的默认中文文案，取自 errs 的码表错误，
// 与 response.Fail 产出的一致。
func defaultMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "请求参数格式不正确"
	case http.StatusUnauthorized:
		return errs.ErrUnauthorized.Msg
	case http.StatusForbidden:
		return errs.ErrForbidden.Msg
	case http.StatusNotFound:
		return errs.ErrNotFound.Msg
	case http.StatusConflict:
		return errs.ErrConflict.Msg
	case http.StatusRequestEntityTooLarge:
		// 与既有 413 文案保持同一口径。
		return "请求体过大"
	case http.StatusUnprocessableEntity:
		return "请求参数格式不正确"
	}
	return errs.ErrInternal.Msg
}
