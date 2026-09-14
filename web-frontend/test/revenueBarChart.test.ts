import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { RevenueBarChart } from '../src/RevenueBarChart'

test('bar chart exposes grouped amounts, a scroll viewport and zoom control', () => {
  const html = renderToStaticMarkup(createElement(RevenueBarChart, {
    title: '运营商收入比较',
    description: '按运营商比较确认收入和退款。',
    currency: 'CNY',
    points: [
      { id: 'south', label: '华南', grossMinor: 2500, refundMinor: 500 },
      { id: 'north', label: '华北', grossMinor: 1000, refundMinor: 0 },
    ],
  }))
  assert.match(html, /运营商收入比较/)
  assert.match(html, /aria-label="柱状图缩放比例"/)
  assert.match(html, /role="region" aria-label="运营商收入比较，可横向滚动"/)
  assert.match(html, /华南：收入.*25\.00.*退款.*5\.00/)
  assert.match(html, /收入.*退款/)
})
