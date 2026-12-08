package handler

import (
	"context"

	"github.com/go-fuego/fuego"

	"example.com/app/internal/dto"
)

// UserService 是本 handler 需要的账号目录能力：接口归调用方定义，
// service 包只提供实现与构造函数。
type UserService interface {
	List(ctx context.Context) ([]dto.UserItem, error)
}

// UserHandler 是账号目录的 HTTP 适配层。
type UserHandler struct {
	users UserService
}

// NewUserHandler 构造账号 handler。
func NewUserHandler(users UserService) *UserHandler {
	return &UserHandler{users: users}
}

// List 处理 GET /users。路由上已挂了鉴权与 RequireAdmin，越权由中间件拦住。
func (h *UserHandler) List(c fuego.ContextNoBody) ([]dto.UserItem, error) {
	return h.users.List(c.Request().Context())
}
