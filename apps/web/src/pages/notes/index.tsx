import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createColumnHelper, tableFeatures, useTable } from '@tanstack/react-table'
import { Pencil, Plus, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
import { toast } from 'sonner'
import { z } from 'zod'

import { ApiError } from '@/api/client'
import * as notesApi from '@/api/notes'
import type { NoteItem } from '@/api/notes'
import { PageHeader } from '@/components/page/PageHeader'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { formatDateTime } from '@/utils/format'

const PAGE_SIZE = 10

const noteSchema = z.object({
  title: z.string().min(1, '请输入标题').max(128, '标题最长 128 字'),
  content: z.string().max(20000, '正文最长 20000 字'),
})

type NoteValues = z.infer<typeof noteSchema>

const features = tableFeatures({})
const helper = createColumnHelper<typeof features, NoteItem>()

/**
 * 示例列表页。
 *
 * 三块状态各管各的：查询条件（页码 / 关键字）、react-query 的数据、
 * 弹窗三件套（表单 + 开关 + 正在编辑的那条）。提交成功后失效列表查询，
 * 不做本地乐观更新——服务端已经算好分页与总数，本地改一遍反而对不上。
 */
export function NotesPage() {
  const queryClient = useQueryClient()
  const [page, setPage] = useState(1)
  const [keyword, setKeyword] = useState('')
  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<NoteItem | null>(null)
  const [pendingDelete, setPendingDelete] = useState<NoteItem | null>(null)

  const listQuery = useQuery({
    queryKey: ['notes', page, keyword],
    queryFn: () =>
      notesApi.listNotes({ page, page_size: PAGE_SIZE, keyword: keyword || undefined }),
  })

  const saveMutation = useMutation({
    mutationFn: async (values: NoteValues) => {
      if (editing) {
        // PUT 是全量覆盖：content 也要带上，漏了等于清空正文。
        // updated_at 是乐观锁版本：带上它，后端才能判断有没有人改过。
        return notesApi.updateNote(editing.id, {
          title: values.title,
          content: values.content,
          updated_at: editing.updated_at,
        })
      }
      return notesApi.createNote({ title: values.title, content: values.content })
    },
    onSuccess: () => {
      toast.success(editing ? '已保存' : '已创建')
      setFormOpen(false)
      setEditing(null)
      void queryClient.invalidateQueries({ queryKey: ['notes'] })
    },
    onError: (error) => {
      toast.error(error instanceof ApiError ? error.message : '操作失败，请稍后重试')
    },
  })

  const deleteMutation = useMutation({
    mutationFn: (id: number) => notesApi.deleteNote(id),
    onSuccess: () => {
      toast.success('已删除')
      setPendingDelete(null)
      void queryClient.invalidateQueries({ queryKey: ['notes'] })
    },
    onError: (error) => {
      toast.error(error instanceof ApiError ? error.message : '删除失败，请稍后重试')
    },
  })

  const form = useForm<NoteValues>({
    resolver: zodResolver(noteSchema),
    defaultValues: { title: '', content: '' },
  })

  const data = useMemo(() => listQuery.data?.list ?? [], [listQuery.data])

  const columns = useMemo(
    () =>
      helper.columns([
        helper.accessor('title', { header: '标题' }),
        helper.accessor('content', {
          header: '正文',
          cell: (info) => (
            <span className="line-clamp-2 block max-w-xl text-muted-foreground">
              {info.getValue() || '—'}
            </span>
          ),
        }),
        helper.accessor('updated_at', {
          header: '更新时间',
          cell: (info) => formatDateTime(info.getValue()),
        }),
        helper.display({
          id: 'actions',
          header: '操作',
          cell: (info) => {
            const row = info.row.original
            return (
              <div className="flex gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setEditing(row)
                    form.reset({ title: row.title, content: row.content ?? '' })
                    setFormOpen(true)
                  }}
                >
                  <Pencil className="size-4" />
                  编辑
                </Button>
                <Button variant="ghost" size="sm" onClick={() => setPendingDelete(row)}>
                  <Trash2 className="size-4" />
                  删除
                </Button>
              </div>
            )
          },
        }),
      ]),
    [form],
  )

  const table = useTable({ features, columns, data })
  const total = listQuery.data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <div>
      <PageHeader
        title="示例数据"
        description="后端 /api/v1/notes 的分页列表：字段与类型由 types:sync 生成，前端不手写。"
        actions={
          <Button
            onClick={() => {
              setEditing(null)
              form.reset({ title: '', content: '' })
              setFormOpen(true)
            }}
          >
            <Plus className="size-4" />
            新建
          </Button>
        }
      />

      <Card>
        <CardContent className="space-y-4">
          <div className="flex gap-2">
            <Input
              className="max-w-xs"
              placeholder="按标题 / 正文包含匹配"
              value={keyword}
              onChange={(event) => {
                setKeyword(event.target.value)
                setPage(1)
              }}
            />
          </div>

          {listQuery.isPending ? (
            <div className="space-y-2">
              {Array.from({ length: 3 }).map((_, index) => (
                <Skeleton key={index} className="h-10 w-full" />
              ))}
            </div>
          ) : listQuery.isError ? (
            <p className="py-8 text-center text-sm text-destructive">
              {listQuery.error instanceof ApiError
                ? listQuery.error.message
                : '加载失败，请稍后重试'}
            </p>
          ) : data.length === 0 ? (
            <p className="py-12 text-center text-sm text-muted-foreground">没有数据</p>
          ) : (
            <Table>
              <TableHeader>
                {table.getHeaderGroups().map((group) => (
                  <TableRow key={group.id}>
                    {group.headers.map((header) => (
                      <TableHead key={header.id}>
                        {header.isPlaceholder ? null : <table.FlexRender header={header} />}
                      </TableHead>
                    ))}
                  </TableRow>
                ))}
              </TableHeader>
              <TableBody>
                {table.getRowModel().rows.map((row) => (
                  <TableRow key={row.id}>
                    {row.getAllCells().map((cell) => (
                      <TableCell key={cell.id}>
                        <table.FlexRender cell={cell} />
                      </TableCell>
                    ))}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}

          <div className="flex items-center justify-between text-sm text-muted-foreground">
            <span>共 {total} 条</span>
            <div className="flex gap-2">
              <Button
                variant="outline"
                size="sm"
                disabled={page <= 1}
                onClick={() => setPage((value) => Math.max(1, value - 1))}
              >
                上一页
              </Button>
              <span className="flex items-center">
                第 {page} / {totalPages} 页
              </span>
              <Button
                variant="outline"
                size="sm"
                disabled={page >= totalPages}
                onClick={() => setPage((value) => value + 1)}
              >
                下一页
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>

      <Dialog open={formOpen} onOpenChange={setFormOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{editing ? '编辑' : '新建'}</DialogTitle>
            <DialogDescription>
              标题必填；正文留空表示空正文（PUT 是全量覆盖，不是局部更新）。
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={form.handleSubmit((values) => saveMutation.mutate(values))}
          >
            <div className="space-y-2">
              <Label htmlFor="note-title">标题</Label>
              <Input id="note-title" {...form.register('title')} />
              {form.formState.errors.title && (
                <p className="text-xs text-destructive">{form.formState.errors.title.message}</p>
              )}
            </div>
            <div className="space-y-2">
              <Label htmlFor="note-content">正文</Label>
              <Textarea id="note-content" rows={6} {...form.register('content')} />
              {form.formState.errors.content && (
                <p className="text-xs text-destructive">{form.formState.errors.content.message}</p>
              )}
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setFormOpen(false)}>
                取消
              </Button>
              <Button type="submit" disabled={saveMutation.isPending}>
                {saveMutation.isPending ? '保存中…' : '保存'}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog
        open={pendingDelete !== null}
        onOpenChange={(open) => {
          if (!open) setPendingDelete(null)
        }}
      >
        <DialogContent className="max-w-sm">
          <DialogHeader>
            <DialogTitle>确认删除</DialogTitle>
            <DialogDescription>
              删除「{pendingDelete?.title}」后不可见（服务端是软删除）。
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              取消
            </Button>
            <Button
              variant="destructive"
              disabled={deleteMutation.isPending}
              onClick={() => {
                if (pendingDelete) deleteMutation.mutate(pendingDelete.id)
              }}
            >
              删除
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
