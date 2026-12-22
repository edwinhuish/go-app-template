package handler

import (
	"context"

	"example.com/app/internal/ctxs"
	"example.com/app/internal/dto"
	"example.com/app/internal/pkg/errs"
	"example.com/app/internal/server/humaframe"
)

// AuthService 是本 handler 需要的鉴权能力：接口归调用方定义，
// service 包只提供实现与构造函数。middleware.Auth 只要 Verify 一项，
// 那边自己声明更小的 TokenVerifier，不共用这份大接口。
type AuthService interface {
	Login(ctx context.Context, req dto.LoginRequest) (*dto.LoginResponse, error)
	Logout(ctx context.Context, tokenID string) error
	Verify(ctx context.Context, token string) (*ctxs.Principal, error)
	HashPassword(plain string) (string, error)
}

// AuthHandler 处理登录、登出与当前身份查询。
type AuthHandler struct {
	auth AuthService
}

// NewAuthHandler 构造鉴权 handler。
func NewAuthHandler(auth AuthService) *AuthHandler {
	return &AuthHandler{auth: auth}
}

// loginInput 是登录请求的 huma 输入结构：请求体必须挂在名为 Body 的字段上，
// huma 只对 Input.Body 生成 requestBody 并做 schema 校验。
type loginInput struct {
	Body dto.LoginRequest
}

// loginOutput / logoutOutput / profileOutput：成功响应必须挂在名为 Body 的
// *humaframe.Envelope 上——信封由 server 层统一构造（见 server/humaframe），
// handler 的业务数据塞进 Data 字段，签名约束在编译期钉住这个形状。
type loginOutput struct {
	Body *humaframe.Envelope[dto.LoginResponse]
}

type logoutOutput struct {
	Body *humaframe.Envelope[dto.LogoutResult]
}

type profileOutput struct {
	Body *humaframe.Envelope[dto.UserInfo]
}

// Login 处理 POST /auth/login。
//
// 输入是平铺结构体（Body 字段 + path/query/header 参数），输出业务数据本体；
// 信封、request_id 与状态码由 humaframe.Register 统一处理，handler 不关心。
// 校验（huma schema 标签）在 huma 的解析阶段完成，到不了这里的输入
// 一定是合法的。
func (h *AuthHandler) Login(
	ctx context.Context, in *loginInput,
) (*loginOutput, error) {
	res, err := h.auth.Login(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &loginOutput{Body: humaframe.OK(*res)}, nil
}

// logoutInput / profileInput 没有请求体字段，只占位让签名成对。
type logoutInput struct{}

// Logout 处理 POST /auth/logout，删除服务端会话。
func (h *AuthHandler) Logout(
	ctx context.Context, _ *logoutInput,
) (*logoutOutput, error) {
	p, ok := ctxs.ActorFrom(ctx)
	if !ok {
		// 路由上挂了鉴权中间件，走到这里说明装配漏了 Authorization 之外的东西；
		// 仍然返回 401 而不是空结构体，免得一个配置错误变成「静默成功」。
		return nil, errs.ErrUnauthorized
	}

	if err := h.auth.Logout(ctx, p.TokenID); err != nil {
		return nil, err
	}
	return &logoutOutput{Body: humaframe.OK(dto.LogoutResult{LoggedOut: true})}, nil
}

type profileInput struct{}

// Profile 处理 GET /auth/profile，返回当前登录身份。
func (h *AuthHandler) Profile(
	ctx context.Context, _ *profileInput,
) (*profileOutput, error) {
	p, ok := ctxs.ActorFrom(ctx)
	if !ok {
		return nil, errs.ErrUnauthorized
	}

	info := p.Info()
	return &profileOutput{Body: humaframe.OK(info)}, nil
}
