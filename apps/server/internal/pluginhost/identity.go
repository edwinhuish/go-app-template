package pluginhost

import (
	"context"
	"net/http"
	"strconv"

	"example.com/app/internal/ctxs"
)

// 身份头：插件只认宿主注入的这一份。
//
// 客户端自带的同名头一律先剥掉——否则任何人只要在请求里塞一个
// X-User-Role: admin，就能在插件里看到「自己是管理员」。
const (
	// HeaderUserID 是登录账号 id。
	HeaderUserID = "X-User-Id"
	// HeaderUserName 是登录用户名。
	HeaderUserName = "X-User-Name"
	// HeaderUserRole 是登录角色。
	HeaderUserRole = "X-User-Role"
	// HeaderTeamID 是所属团队 id。
	HeaderTeamID = "X-Team-Id"
)

// identityHeaders 是上面四个头名的集合，剥离时逐个删。
var identityHeaders = []string{
	HeaderUserID,
	HeaderUserName,
	HeaderUserRole,
	HeaderTeamID,
}

// Identity 是注入给插件的可信身份。
type Identity struct {
	UserID   string
	UserName string
	Role     string
	TeamID   string
}

// stripIdentityHeaders 删掉客户端自带的身份头。
//
// 必须在读身份**之前**做：先剥，再注入，插件拿到的就只会是宿主给的那一份。
func stripIdentityHeaders(h http.Header) {
	for _, name := range identityHeaders {
		h.Del(name)
	}
}

// identityFrom 从请求上下文里取可信身份。
//
// 取不到就是没登录：字段留空，而不是从请求头里捞——那正是要剥掉的东西。
// 身份只存一份（ctxs.WithActor），这里是它的读取端。
func identityFrom(ctx context.Context) Identity {
	p, ok := ctxs.ActorFrom(ctx)
	if !ok || p == nil {
		return Identity{}
	}
	return Identity{
		UserID:   strconv.FormatUint(uint64(p.UserID), 10),
		UserName: p.Username,
		Role:     p.Role,
		// 团队：本模板没有团队模型，因此恒为空。
		// 与其塞一个假的（比如空串之外的默认值），不如留空——插件能明确知道
		//「没有团队」这件事，而不是拿到一个看着像真的值。
		TeamID: "",
	}
}

// apply 把可信身份写回头部，供插件按普通 HTTP 头的形式读取。
func (id Identity) apply(h map[string]string) {
	h[HeaderUserID] = id.UserID
	h[HeaderUserName] = id.UserName
	h[HeaderUserRole] = id.Role
	h[HeaderTeamID] = id.TeamID
}
