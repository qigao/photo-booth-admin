import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { Pagination } from '../src/PaginationControl'
import { collectAllPages, pageCount, paginatedPath, paginationMeta, paginationQuery } from '../src/pagination'

test('pagination helpers clamp pages and serialize a bounded backend query', () => {
  assert.equal(pageCount(23, 10), 3)
  assert.equal(pageCount(0, 20), 0)
  assert.equal(paginationQuery(2, 20), 'page=2&page_size=20')
  assert.equal(paginationQuery(-3, 500), 'page=1&page_size=100')
})

test('pagination control exposes total, page size and navigation semantics', () => {
  const html = renderToStaticMarkup(createElement(Pagination, { label: '图片分页', page: 2, pageSize: 10, total: 23, loading: false, onPageChange: () => undefined, onPageSizeChange: () => undefined }))
  assert.match(html, /aria-label="图片分页"/)
  assert.match(html, /第 2 \/ 3 页，共 23 条/)
  assert.match(html, /每页/)
  assert.match(html, /上一页/)
  assert.match(html, /下一页/)
})

test('pagination metadata falls back safely when an endpoint omits fields', () => {
  assert.deepEqual(paginationMeta({ total: 42, page: 2, page_size: 10 }, 3), { total: 42, page: 2, pageSize: 10, pages: 5 })
  assert.deepEqual(paginationMeta({}, 3), { total: 3, page: 1, pageSize: 20, pages: 1 })
})

test('collects every bounded backend page and preserves existing filters', async () => {
  const calls: number[] = []
  const items = await collectAllPages(async page => {
    calls.push(page)
    return { values: [page], total: 3, page, page_size: 1, pages: 3 }
  }, payload => (payload as { values: number[] }).values)
  assert.deepEqual(items, [1, 2, 3])
  assert.deepEqual(calls, [1, 2, 3])
  assert.equal(paginatedPath('/stations?scope=all', 2, 100), '/stations?scope=all&page=2&page_size=100')
})
