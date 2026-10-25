import assert from 'node:assert/strict'
import test from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { ActionButton } from '../src/ActionButton'

test('compact actions keep their full meaning and native form behavior', () => {
  const html = renderToStaticMarkup(createElement(ActionButton, { type: 'submit', disabled: true, name: 'action', value: 'refund' }, '申请退款'))
  assert.match(html, /type="submit"/)
  assert.match(html, /disabled=""/)
  assert.match(html, /name="action" value="refund"/)
  assert.match(html, /title="申请退款" aria-label="申请退款"/)
  assert.match(html, /<span>退款<\/span><svg/)
  assert.match(html, /aria-hidden="true" focusable="false"/)
})

test('shortened names remain usable by voice control and retain contextual hints', () => {
  const html = renderToStaticMarkup(createElement(ActionButton, { title: '请先选择运营商', 'aria-label': '为当前运营商创建成员' }, '创建成员'))
  assert.match(html, /title="请先选择运营商"/)
  assert.match(html, /aria-label="新增：为当前运营商创建成员"/)
  assert.match(html, /<span>新增<\/span>/)
})

test('pending actions expose busy state without expanding the button label', () => {
  const html = renderToStaticMarkup(createElement(ActionButton, { disabled: true }, '保存中…'))
  assert.match(html, /aria-busy="true"/)
  assert.match(html, /aria-label="保存中…"/)
  assert.match(html, /<span>保存<\/span>/)
})

test('structured children and custom controls are preserved', () => {
  const html = renderToStaticMarkup(createElement(ActionButton, { 'aria-label': '关闭窗口' }, createElement('span', null, '×')))
  assert.match(html, /aria-label="关闭窗口"/)
  assert.match(html, /<span>×<\/span>/)
  assert.doesNotMatch(html, /<svg/)
})

test('dialog close glyphs use the shared icon treatment', () => {
  const html = renderToStaticMarkup(createElement(ActionButton, { className: 'text-button', 'aria-label': '关闭窗口' }, '×'))
  assert.match(html, /class="text-button icon-button"/)
  assert.match(html, /aria-label="关闭窗口"/)
  assert.match(html, /<svg[^>]*aria-hidden="true"/)
  assert.doesNotMatch(html, />×</)
})
