import test from 'node:test'
import assert from 'node:assert/strict'
import { formatJSON } from '../src/jsonFormat.ts'

test('formatting preserves large integers, duplicate fields and markers for backend validation', () => {
  const result = formatJSON('{"id":9007199254740993,"id":"&UUID","nested":[1e+20]}')
  assert.match(result, /"id": 9007199254740993/)
  assert.match(result, /"id": "&UUID"/)
  assert.match(result, /1e\+20/)
  assert.equal(formatJSON(result), result)
})

test('incomplete source cannot be reformatted', () => {
  assert.throws(() => formatJSON('{"key":'), SyntaxError)
})
