package handler

import (
	"context"

	"github.com/go-fuego/fuego"

	"example.com/app/internal/ctxs"
	"example.com/app/internal/dto"
	"example.com/app/internal/pkg/errs"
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

// Login 处理 POST /auth/login。
//
// 请求体类型写在泛型参数上（ContextWithBody[dto.LoginRequest]）：文档的 requestBody
// schema 与运行时的解码/校验用的是同一份定义（readBody → c.Body()）。
//
// 返回值是业务数据本身：信封、request_id 与状态码由 server 层的序列化钩子统一处理。
func (h *AuthHandler) Login(
	c fuego.ContextWithBody[dto.LoginRequest],
) (*dto.LoginResponse, error) {
	req, err := readBody(c)
	if err != nil {
		return nil, err
	}
	return h.auth.Login(c.Request().Context(), req)
}

// Logout 处理 POST /auth/logout，删除服务端会话。
func (h *AuthHandler) Logout(c fuego.ContextNoBody) (dto.LogoutResult, error) {
	p, ok := ctxs.ActorFrom(c.Request().Context())
	if !ok {
		// 路由上挂了鉴权中间件，走到这里说明装配漏了 Authorization 之外的东西；
		// 仍然返回 401 而不是空结构体，免得一个配置错误变成「静默成功」。
		return dto.LogoutResult{}, errs.ErrUnauthorized
	}

	if err := h.auth.Logout(c.Request().Context(), p.TokenID); err != nil {
		return dto.LogoutResult{}, err
	}
	return dto.LogoutResult{LoggedOut: true}, nil
}

// Profile 处理 GET /auth/profile，返回当前登录身份。
func (h *AuthHandler) Profile(c fuego.ContextNoBody) (dto.UserInfo, error) {
	p, ok := ctxs.ActorFrom(c.Request().Context())
	if !ok {
		return dto.UserInfo{}, errs.ErrUnauthorized
	}

	return p.Info(), nil
}
