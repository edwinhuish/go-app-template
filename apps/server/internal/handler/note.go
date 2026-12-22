package handler

import (
	"context"

	"example.com/app/internal/dto"
	"example.com/app/internal/pkg/errs"
	"example.com/app/internal/server/humaframe"
)

// NoteService 是本 handler 需要的示例实体能力：接口归调用方定义，
// service 包只提供实现与构造函数。
type NoteService interface {
	List(ctx context.Context, q dto.NoteListQuery) (*dto.PageResult[dto.NoteItem], error)
	Get(ctx context.Context, id uint) (*dto.NoteItem, error)
	Create(ctx context.Context, req dto.NoteCreateRequest) (*dto.NoteItem, error)
	Update(ctx context.Context, id uint, req dto.NoteUpdateRequest) (*dto.NoteItem, error)
	Delete(ctx context.Context, id uint) error
}

// NoteHandler 是示例实体的 HTTP 适配层。
//
// 每个方法只做两件事：调 service、返回业务数据或错误。参数解析与校验由 huma
// 按 input 结构体的标签完成（path:/query: + Body 字段）；信封、request_id、
// 状态码由 humaframe 统一处理，所以这里看不到 response.* 的痕迹。
type NoteHandler struct {
	notes NoteService
}

// NewNoteHandler 构造示例 handler。
func NewNoteHandler(notes NoteService) *NoteHandler {
	return &NoteHandler{notes: notes}
}

// ListInput 承载 GET /notes 的查询参数。
//
// 数字参数声明为 string 而不是 int：huma 对 int 参数按 strconv.ParseInt 解析，
// 非数字 query 会变成 422，而对外承诺是「非法值归默认」——所以解析在
// List 里经 dto.ParseLenientInt 收敛，容错只此一处。
// 导出是因为 server 测试直接读它的 query 标签做契约对照。
type ListInput struct {
	Page     string `query:"page"`
	PageSize string `query:"page_size"`
	Keyword  string `query:"keyword"`
	OwnerID  string `query:"owner_id"`
}

// listOutput 的 Body 是分页结果本体，信封由 humaframe 包装。
type listOutput struct {
	Body *humaframe.Envelope[dto.PageResult[dto.NoteItem]]
}

// List 处理 GET /notes。
func (h *NoteHandler) List(ctx context.Context, in *ListInput) (*listOutput, error) {
	q := dto.NoteListQuery{
		PageQuery: dto.PageQuery{
			Page:     dto.ParseLenientInt(in.Page),
			PageSize: dto.ParseLenientInt(in.PageSize),
			Keyword:  in.Keyword,
		},
		OwnerID: dto.ParseLenientInt(in.OwnerID),
	}
	q.Normalize()

	res, err := h.notes.List(ctx, q)
	if err != nil {
		return nil, err
	}
	return &listOutput{Body: humaframe.OK(*res)}, nil
}

// idInput 是带路径 id 的输入基座：id 由 huma 按路径参数解析，0 与负数
// 在 parsePathID 里当参数错误（查不存在的记录返回 404 会误导调用方）。
type idInput struct {
	ID uint `path:"id"`
}

type getOutput struct {
	Body *humaframe.Envelope[dto.NoteItem]
}

// Get 处理 GET /notes/{id}。
func (h *NoteHandler) Get(ctx context.Context, in *idInput) (*getOutput, error) {
	id, err := parsePathID(in.ID)
	if err != nil {
		return nil, err
	}
	res, err := h.notes.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return &getOutput{Body: humaframe.OK(*res)}, nil
}

type createInput struct {
	Body dto.NoteCreateRequest
}

type createOutput struct {
	Body *humaframe.Envelope[dto.NoteItem]
}

// Create 处理 POST /notes。状态码 201 由 operation 的 default 声明。
func (h *NoteHandler) Create(ctx context.Context, in *createInput) (*createOutput, error) {
	res, err := h.notes.Create(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &createOutput{Body: humaframe.OK(*res)}, nil
}

type updateInput struct {
	ID   uint `path:"id"`
	Body dto.NoteUpdateRequest
}

type updateOutput struct {
	Body *humaframe.Envelope[dto.NoteItem]
}

// Update 处理 PUT /notes/{id}。
func (h *NoteHandler) Update(ctx context.Context, in *updateInput) (*updateOutput, error) {
	id, err := parsePathID(in.ID)
	if err != nil {
		return nil, err
	}
	res, err := h.notes.Update(ctx, id, in.Body)
	if err != nil {
		return nil, err
	}
	return &updateOutput{Body: humaframe.OK(*res)}, nil
}

type deleteInput struct {
	ID uint `path:"id"`
}

type deleteOutput struct {
	Body *humaframe.Envelope[dto.NoteDeleted]
}

// Delete 处理 DELETE /notes/{id}（软删除）。
func (h *NoteHandler) Delete(ctx context.Context, in *deleteInput) (*deleteOutput, error) {
	id, err := parsePathID(in.ID)
	if err != nil {
		return nil, err
	}
	if err := h.notes.Delete(ctx, id); err != nil {
		return nil, err
	}
	return &deleteOutput{Body: humaframe.OK(dto.NoteDeleted{Deleted: true})}, nil
}

// parsePathID 是旧 parseID 的语义在 huma 形态下的延续：id 已由框架解析成
// uint（负数与非数字到不了这里），剩下要挡的是 0——「参数错误」而不是
// 「记录不存在」，后者会让人以为是数据没了。
func parsePathID(id uint) (uint, error) {
	if id == 0 {
		return 0, errs.BadRequest("无效的资源 ID")
	}
	return id, nil
}
