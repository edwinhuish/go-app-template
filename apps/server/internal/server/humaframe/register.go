package humaframe

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/ctxs"
	"example.com/app/internal/pkg/errs"
)

// 这三个常量是对外行为的一部分，改任何一个都等于改对外行为，
// 要同步契约文档（请求体上限 8MB、单请求超时 30s）。
const (
	// MaxBodyBytes 逐操作声明：huma 不支持全局体限，每个带请求体的操作都要设。
	MaxBodyBytes = 8 << 20
	// MaxPageSize / DefaultPageSize 来自 dto.PageQuery.Normalize，这里只用于
	// 文档生成时描述上限，归一化仍在 dto。
	DefaultPageSize = 20
	MaxPageSize     = 200
)

// Config 构造手工 huma.Config。
//
// 不用 huma.DefaultConfig：它会注入 SchemaLinkTransformer，给每条成功响应
// 加 Link 头、给响应体加 $schema 字段——契约说响应体只有一种形状，这些注入
// 都是污染。SchemasPath 置空（不注册 /schemas 路由），Schemas 的 registry
// 手工给出（spec 仍需要它解析 $ref）。
//
// Transformers 必须在 humago.New 之前挂进 config：New 时快照，之后再 append 无效。
func Config(title, version, openapiPath, docsPath string) huma.Config {
	cfg := huma.Config{
		OpenAPI: &huma.OpenAPI{
			Info: &huma.Info{Title: title, Version: version},
			Components: &huma.Components{
				Schemas: huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer),
			},
		},
		// release 模式两个路径传空串：路由不注册，对外接口集合与无文档时一致。
		OpenAPIPath:   openapiPath,
		DocsPath:      docsPath,
		SchemasPath:   "",
		Formats:       huma.DefaultFormats,
		DefaultFormat: "application/json",
		// 未知请求字段放行、字段可选：放宽请求方向的严格性（请求字段不标
		// required 即可选）。这两个开关在 Config 内嵌的
		// registryConfig 上，NewAPI 时注入 registry，控制的是校验 schema 的生成。
		AllowAdditionalPropertiesByDefault: true,
		FieldsOptionalByDefault:            true,
	}
	cfg.Transformers = append(cfg.Transformers, requestIDTransformer())
	return cfg
}

// requestIDSetter 是成功信封写 request_id 的唯一入口。
//
// 断言这个接口而不是具体类型：信封是泛型的（Envelope[T]），
// transformer 手里的值是 any，按接口断言才能对上任意 T。
type requestIDSetter interface {
	SetRequestID(id string)
}

// requestIDTransformer 把 request_id 写进成功信封。
//
// transformer 收到的是 Output.Body 字段的值：成功响应的 Body 都是 *Envelope
// （register 约束），断言改写即可。失败响应不经过 transformer——envelopeError
// 的 rid 已在 installErrorMapping 里填。
func requestIDTransformer() huma.Transformer {
	return func(hctx huma.Context, status string, v any) (any, error) {
		if m, ok := v.(requestIDSetter); ok {
			m.SetRequestID(ctxs.RequestID(hctx.Context()))
			return v, nil
		}
		return v, nil
	}
}

// Register 是本项目所有 huma 路由的唯一注册入口。
//
// 它做三件事，都是「漏一条就是对外事故」的约定：
//   - 挂 8MB 体限（huma 不支持全局，逐操作声明）；
//   - 包 handler 的错误出口：*errs.Error 原样翻成信封错误，普通 error 交回
//     huma（走 installErrorMapping 的 500/504 折叠）；
//   - 强制 Output.Body 是 *Envelope：签名上写死，文档 schema 与真实响应才
//     不会漂移（schema 与真实响应同源，不需要事后补 schema）。
//
// I 是输入结构体（path:/query:/header: 标签 + Body 字段），O 的 Body 字段
// 必须是 *Envelope——用接口约束在编译期钉住，而不是靠 code review。
func Register[I any, O any](api huma.API, op huma.Operation,
	handler func(context.Context, *I) (*O, error)) {

	if op.MaxBodyBytes == 0 && op.Method != http.MethodGet && op.Method != http.MethodDelete &&
		op.Method != http.MethodHead && op.Method != http.MethodOptions {
		op.MaxBodyBytes = MaxBodyBytes
	}
	huma.Register(api, op, wrap[I, O](handler))
}

// errStatusCoder 是 handler 直接挑状态码的逃生口：返回实现它的错误即可。
// 常规业务错误一律 *errs.Error（状态码由码表推导），不鼓励用这个接口。
type errStatusCoder interface {
	error
	GetStatus() int
}

// wrap 统一 handler 的错误出口。
//
// *errs.Error 带 Code（HTTP 状态码由 code/100 推导）与文案：翻成 envelopeError
// 显式返回，huma 按 GetStatus() 写状态码，不再折 500。
// 其他错误原样返回：huma 把普通 error 折 500 并把原始 error 传给
// NewErrorWithContext（超时 → 504 的识别在那里做）。
func wrap[I any, O any](h func(context.Context, *I) (*O, error)) func(context.Context, *I) (*O, error) {
	return func(ctx context.Context, in *I) (*O, error) {
		out, err := h(ctx, in)
		if err == nil {
			return out, nil
		}

		// 已经是信封/状态错误（handler 显式挑了状态码）：原样透传。
		var sc errStatusCoder
		if errors.As(err, &sc) {
			return nil, err
		}

		if e, ok := errs.From(err); ok {
			return nil, &envelopeError{
				status:  e.Code.HTTPStatus(),
				Code:    int(e.Code),
				Message: e.Msg,
				// 失败信封的 request_id 在 installErrorMapping 里没有机会填
				//（这条错误不经它），从 ctx 直接取。
				RequestID: ctxs.RequestID(ctx),
			}
		}
		return nil, err
	}
}
