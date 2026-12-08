package service

import (
	"context"

	"example.com/app/internal/dto"
	"example.com/app/internal/model"
	"example.com/app/internal/repository"
)

// 本文件里的接口按 consumer-side interface 定义：接口归调用方，repository 包
// 只提供实现。「service 需要哪些数据访问能力」在使用它的文件里一眼可见，
// repo 加方法不必回头改接口；测试里的假实现也按这里的形状打桩。
//
// 命名不带 Repository 后缀：包名 service.UserStore 已说明归属，
// service.UserRepository 反而像是从 repository 包来的。

// UserStore 是账号的数据访问能力。鉴权（auth.go）与账号目录（本文件）共用。
type UserStore interface {
	Create(ctx context.Context, u *model.User) error
	FindByID(ctx context.Context, id uint) (*model.User, error)
	FindByUsername(ctx context.Context, username string) (*model.User, error)
	List(ctx context.Context) ([]model.User, error)
}

// 编译期保证 repo 实现继续满足接口：repo 改了签名，这里先红，
// 不至于等到测试的假实现与真实现漂移才暴露。
var _ UserStore = repository.NewUserRepository(nil)

// UserService 接口由调用方（handler 包）定义；本包只提供实现与构造函数。
// 只读是有意的：账号的创建与改密属于「系统设置」，先由种子数据补齐；
// 等真的有运营需求时再单独开一个写接口，而不是让只读接口承担两种职责。

// userService 没有 logger 字段：这一层只做查询与转换，没有需要记的运行时事件。
// 「先留一个字段以后用」的结果是它永远没被用到，却让人以为这里会写日志。
type userService struct {
	users UserStore
}

// NewUserService 构造账号服务。返回具体类型：接口归调用方定义。
func NewUserService(users UserStore) *userService {
	return &userService{users: users}
}

func (s *userService) List(ctx context.Context) ([]dto.UserItem, error) {
	list, err := s.users.List(ctx)
	if err != nil {
		return nil, err
	}

	items := make([]dto.UserItem, len(list))
	for i := range list {
		items[i] = dto.UserItem{
			UserInfo: toUserInfo(&list[i]),
			Status:   int8(list[i].Status),
		}
	}
	return items, nil
}

// toUserInfo 是账号模型到对外形状的唯一映射，登录响应与账号列表都走这里。
//
// 放在 service 而不是 dto：dto 不 import model（对外形状不跟着持久化模型走），
// 互转是这一层的活。两个调用点各写一遍的话，加字段时总有一处漏改。
func toUserInfo(u *model.User) dto.UserInfo {
	return dto.UserInfo{
		ID:       u.ID,
		Username: u.Username,
		Nickname: u.Nickname,
		Role:     u.Role,
	}
}
