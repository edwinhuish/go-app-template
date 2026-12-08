package service

import (
	"context"

	"example.com/app/internal/model"
	"example.com/app/internal/repository"
)

// 本包用到的仓储接口都定义在这里（consumer-side interface）：接口归调用方，
// repository 包只提供实现。这样「service 需要哪些数据访问能力」在 service
// 一眼可见，repo 加方法不必回头改接口；测试里的假实现也按这里的形状打桩。

// UserStore 是账号的数据访问能力。
//
// 命名不带 Repository 后缀：包名 service.UserStore 已说明归属，
// service.UserRepository 反而像是从 repository 包来的。
type UserStore interface {
	Create(ctx context.Context, u *model.User) error
	FindByID(ctx context.Context, id uint) (*model.User, error)
	FindByUsername(ctx context.Context, username string) (*model.User, error)
	List(ctx context.Context) ([]model.User, error)
}

// NoteStore 是示例实体的数据访问能力。
type NoteStore interface {
	Create(ctx context.Context, m *model.Note) error
	FindByID(ctx context.Context, id uint) (*model.Note, error)
	UpdateFields(ctx context.Context, id uint, fields map[string]any) error
	DeleteByID(ctx context.Context, id uint) error
	Paginate(ctx context.Context, p repository.Pagination, f repository.NoteFilter) ([]model.Note, int64, error)
	ExistsByTitle(ctx context.Context, title string, excludeID uint) (bool, error)
}

// 编译期保证 repo 实现继续满足接口：repo 改了签名，这里先红，
// 不至于等到测试的假实现与真实现漂移才暴露。
var (
	_ UserStore = repository.NewUserRepository(nil)
	_ NoteStore = repository.NewNoteRepository(nil)
)
