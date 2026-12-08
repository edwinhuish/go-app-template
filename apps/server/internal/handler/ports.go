package handler

import (
	"context"

	"example.com/app/internal/ctxs"
	"example.com/app/internal/dto"
)

// 本包消费的 service 能力都定义在这里（consumer-side interface）：
// 接口归调用方，service 包只提供实现与构造函数。handler 用到哪些方法，
// 接口里就只列哪些——service 加能力不必回头改这里，换实现/打桩也按
// 本包的真实需要来。

// AuthService 是 handler 需要的鉴权能力（登录、登出、身份校验、摘要）。
type AuthService interface {
	Login(ctx context.Context, req dto.LoginRequest) (*dto.LoginResponse, error)
	Logout(ctx context.Context, tokenID string) error
	Verify(ctx context.Context, token string) (*ctxs.Principal, error)
	HashPassword(plain string) (string, error)
}

// NoteService 是 handler 需要的示例实体能力。
type NoteService interface {
	List(ctx context.Context, q dto.NoteListQuery) (*dto.PageResult[dto.NoteItem], error)
	Get(ctx context.Context, id uint) (*dto.NoteItem, error)
	Create(ctx context.Context, req dto.NoteCreateRequest) (*dto.NoteItem, error)
	Update(ctx context.Context, id uint, req dto.NoteUpdateRequest) (*dto.NoteItem, error)
	Delete(ctx context.Context, id uint) error
}

// UserService 是 handler 需要的账号目录能力。
type UserService interface {
	List(ctx context.Context) ([]dto.UserItem, error)
}
