package handler

import (
	"context"

	"example.com/app/internal/dto"
	"example.com/app/internal/server/humaframe"
)

// UserService 是本 handler 需要的账号目录能力：接口归调用方定义，
// service 包只提供实现与构造函数。
type UserService interface {
	List(ctx context.Context) ([]dto.UserItem, error)
}

// UserHandler 是账号目录的 HTTP 适配层。
//
// 解析与校验由 huma 按标签完成（本接口无参数）；信封、request_id、
// 状态码由 humaframe 统一处理，所以这里看不到 response.* 的痕迹。
type UserHandler struct {
	users UserService
}

// NewUserHandler 构造账号 handler。
func NewUserHandler(users UserService) *UserHandler {
	return &UserHandler{users: users}
}

type listUsersOutput struct {
	Body *humaframe.Envelope[[]dto.UserItem]
}

// List 处理 GET /users。路由上已挂了鉴权与 RequireAdmin，越权由中间件拦住。
func (h *UserHandler) List(ctx context.Context, _ *struct{}) (*listUsersOutput, error) {
	res, err := h.users.List(ctx)
	if err != nil {
		return nil, err
	}
	return &listUsersOutput{Body: humaframe.OK(res)}, nil
}
