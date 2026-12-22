import { api, unwrap } from './client'
import type { components } from './schema'

export type NoteItem = components['schemas']['NoteItem']
export type NoteList = components['schemas']['PageResultNoteItem']
export type NoteCreateInput = components['schemas']['NoteCreateRequest']
export type NoteUpdateInput = components['schemas']['NoteUpdateRequest']

/** 列表查询条件。与后端的分页约定一致：page 从 1 开始，page_size 有上限。 */
export interface NoteListQuery {
  page?: number
  page_size?: number
  keyword?: string
}

/**
 * 分页列表。
 *
 * 查询参数按后端的约定传字符串：后端把 page / page_size 声明成 string，
 * 非法值在服务端归一化（归默认、截断上限），所以前端传什么都不会 422。
 */
export async function listNotes(query: NoteListQuery = {}): Promise<NoteList> {
  return unwrap<NoteList>(
    await api.GET('/api/v1/notes', {
      params: {
        query: {
          page: query.page === undefined ? undefined : String(query.page),
          page_size: query.page_size === undefined ? undefined : String(query.page_size),
          keyword: query.keyword,
        },
      },
    }),
  )
}

/** 单条查询。 */
export async function getNote(id: number): Promise<NoteItem> {
  return unwrap<NoteItem>(await api.GET('/api/v1/notes/{id}', { params: { path: { id } } }))
}

/** 新建。 */
export async function createNote(body: NoteCreateInput): Promise<NoteItem> {
  return unwrap<NoteItem>(await api.POST('/api/v1/notes', { body }))
}

/** 更新（PUT 全量覆盖：content 省略等于清空）。 */
export async function updateNote(id: number, body: NoteUpdateInput): Promise<NoteItem> {
  return unwrap<NoteItem>(await api.PUT('/api/v1/notes/{id}', { params: { path: { id } }, body }))
}

/** 删除（软删除）。 */
export async function deleteNote(id: number): Promise<void> {
  unwrap<components['schemas']['NoteDeleted']>(
    await api.DELETE('/api/v1/notes/{id}', { params: { path: { id } } }),
  )
}
