import test from 'node:test'
import assert from 'node:assert/strict'
import { mergeDraft } from '../src/mergeDraft.ts'
import { encodeRequest, fitName, nameTooLong, requestLimit } from '../src/validation.ts'

test('poll merges untouched fields and preserves edits and connection code until saved', () => {
  const draft = { name: 'local', url: 'old', code: 'pending' }
  const conflicts = new Set()
  const original = { name: 'start', url: 'old' }
  const first = { name: 'start', url: 'new' }
  mergeDraft(draft, original, first, conflicts)
  assert.deepEqual(draft, { name: 'local', url: 'new', code: 'pending' })
  assert.equal(conflicts.size, 0)
  const next = { ...first, name: 'remote' }
  mergeDraft(draft, first, next, conflicts)
  mergeDraft(draft, next, next, conflicts)
  assert.equal(draft.name, 'local')
  assert.deepEqual([...conflicts], ['name'])
  mergeDraft(draft, next, { ...next, name: 'local' }, conflicts)
  assert.equal(conflicts.size, 0)
})

test('quota, expiration and Sub ID merge independently, including zeros', () => {
  const original = { limited_bytes: 10, expires_at: 20, sub_id: 'a' }
  const draft = { ...original, limited_bytes: 0, sub_id: 'b' }
  const conflicts = new Set()
  mergeDraft(draft, original, { limited_bytes: 1, expires_at: 0, sub_id: 'c' }, conflicts)
  assert.deepEqual(draft, { limited_bytes: 0, expires_at: 0, sub_id: 'b' })
  assert.deepEqual([...conflicts], ['limited_bytes', 'sub_id'])
})

test('UTF-8 name limits preserve whole code points and suffixes', () => {
  assert.equal(nameTooLong('Я'.repeat(60)), false)
  assert.equal(nameTooLong('Я'.repeat(61)), true)
  assert.equal(fitName('🚀'.repeat(31)), '🚀'.repeat(30))
  const copy = fitName('Я'.repeat(60), ' (копия)')
  assert.equal(nameTooLong(copy), false)
  assert.ok(copy.endsWith(' (копия)'))
})

test('encoded request limit includes metadata, UTF-8 and escaping', () => {
  const room = requestLimit - JSON.stringify({ body: '' }).length
  assert.equal(encodeRequest({ body: 'a'.repeat(room) }).length, requestLimit)
  for (const body of [' '.repeat(requestLimit), 'Я'.repeat(room / 2 + 1), '"'.repeat(requestLimit / 2)]) {
    assert.throws(() => encodeRequest({ body }), /2 МиБ/)
  }
})
