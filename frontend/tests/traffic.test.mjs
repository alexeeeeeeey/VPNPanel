import test from 'node:test'
import assert from 'node:assert/strict'
import { formatBytes, userGB } from '../src/traffic.ts'

test('traffic values scale down for small amounts and use one fractional digit at most', () => {
  assert.equal(formatBytes(0), '0 Б')
  assert.equal(formatBytes(500), '500 Б')
  assert.equal(formatBytes(1536), '1,5 КБ')
  assert.equal(formatBytes(12345678), '11,8 МБ')
  assert.equal(formatBytes(20 * userGB), '20 ГБ')
  assert.equal(formatBytes(1024 * userGB), '1 ТБ')
  assert.equal(formatBytes(1.25e9, 1000), '1,3 ГБ')
})
