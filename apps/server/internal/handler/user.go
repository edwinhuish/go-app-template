package handler

import (
	"github.com/go-fuego/fuego"

	"example.com/app/internal/dto"
)

// UserHandler 是账号目录的 HTTP 适配层。
// UserService 是本包定义的消费接口（见 ports.go），不是 service 包导出的。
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
