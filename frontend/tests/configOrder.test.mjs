import test from 'node:test'
import assert from 'node:assert/strict'
import { dropIndex } from '../src/configOrder.ts'

const rows = [22, 70, 118, 166, 214, 262]

test('release beyond a scrolled viewport selects the ends of the full list', () => {
  assert.equal(dropIndex(rows, -1000, 100, 240, 48), 0)
  assert.equal(dropIndex(rows, 2000, 100, 240, 48), 5)
})

test('release beside a list uses the nearest row after scrolling', () => {
  assert.equal(dropIndex(rows, 122, 100, 240, 48), 1)
  assert.equal(dropIndex(rows, 122, 100, 240, 96), 2)
  assert.equal(dropIndex(rows, 147, 100, 240, 0), 1)
})
