package repository

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"example.com/app/internal/model"
	"example.com/app/internal/pkg/errs"
)

// UserRepository 与 NoteRepository 已搬到 service 包：接口归调用方定义
//（consumer-side interface），repository 只提供实现与构造函数。
// 依赖方向见 service 包注释——service 声明自己需要什么，repo 照着实现。

type userRepository struct {
	*Base[model.User]
}

// NewUserRepository 构造账号仓储。返回具体类型：接口由调用方按需声明，
// 这里返回接口会迫使调用方依赖本包的类型选择。
func NewUserRepository(db *gorm.DB) *userRepository {
	return &userRepository{Base: NewBase[model.User](db)}
}

func (r *userRepository) FindByUsername(ctx context.Context, username string) (*model.User, error) {
	var u model.User
	err := r.conn(ctx).Where("username = ?", username).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按用户名查询账号 %s: %w", username, err)
	}
	return &u, nil
}

func (r *userRepository) List(ctx context.Context) ([]model.User, error) {
	var list []model.User
	if err := r.conn(ctx).Order("id ASC").Find(&list).Error; err != nil {
		return nil, fmt.Errorf("查询账号列表: %w", err)
	}
	return list, nil
}
