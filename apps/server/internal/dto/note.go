package dto

import "time"

// NoteItem 是示例实体的响应体。
type NoteItem struct {
	ID        uint      `json:"id" required:"true"`
	Title     string    `json:"title" required:"true"`
	Content   string    `json:"content" required:"true"`
	OwnerID   uint      `json:"owner_id" required:"true"`
	CreatedAt time.Time `json:"created_at" required:"true"`
	UpdatedAt time.Time `json:"updated_at" required:"true"`
}

// NoteListQuery 是列表查询条件（service 视角）：嵌入 PageQuery，
// owner_id 用 LenientInt——非数字退化为 0（不过滤），与分页同一容错口径。
// query 解析在 handler 的 input 结构体上完成，这里只承接转换后的值。
type NoteListQuery struct {
	PageQuery
	OwnerID LenientInt
}

// NoteCreateRequest 是新建入参。
//
// 校验用 huma 的 schema 标签（required/minLength/maxLength），与 auth 组一致：
// Content 不是必填，所以加 omitempty 让文档里的 required 与校验语义一致。
// 这类只在请求方向使用的结构体不会被序列化成响应，omitempty 不改变对外线格式。
type NoteCreateRequest struct {
	Title   string `json:"title" required:"true" minLength:"1" maxLength:"128"`
	Content string `json:"content,omitempty" maxLength:"20000"`
}

// NoteUpdateRequest 是更新入参。
//
// 语义是**全量覆盖**（PUT）：`content` 省略等于把它清空，而不是「保持原值」。
// omitempty 只影响序列化，不影响反序列化，所以「没传」与「传空串」在这一层
// 无法区分。想要局部更新就得换成指针字段 + PATCH，那是另一种接口约定。
//
// UpdatedAt 是乐观锁版本：前端把读到这条记录时的 updated_at 原样回传，
// 服务端据此判断「你动手时看到的那份底稿，现在还是不是那份底稿」。
// 不传则退化为最后写入者获胜——要不要强制，由各业务自己定。
type NoteUpdateRequest struct {
	Title     string     `json:"title" required:"true" minLength:"1" maxLength:"128"`
	Content   string     `json:"content,omitempty" maxLength:"20000"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// NoteDeleted 是删除成功的响应体。
//
// 用具名类型而不是 map[string]any：map 在 OpenAPI 里只能生成一个空对象，
// 前端在文档里看不到 deleted 这个字段，也就没法据此写类型。
type NoteDeleted struct {
	Deleted bool `json:"deleted" required:"true"`
}
