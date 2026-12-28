import assert from 'node:assert/strict'
import test from 'node:test'
import { resolveCheckoutChannel } from '../src/utils/checkoutChannel.ts'

const options = {
  channels: [{ id: 1 }, { id: 2 }],
  online: true,
  defaultId: 2,
  manual: false,
  current: null,
  disabled: (_channel: { id: number }) => false,
}

test('prefers configured default channel and falls back to highest-priority enabled channel', () => {
  assert.equal(resolveCheckoutChannel({ ...options, channels: [] }), null)
  assert.equal(resolveCheckoutChannel(options), 2)
  assert.deepEqual(options.channels.map(c => c.id), [1, 2])
  assert.equal(resolveCheckoutChannel({ ...options, defaultId: undefined }), 1)
  assert.equal(resolveCheckoutChannel({ ...options, defaultId: 0, channels: [{ id: 5 }, { id: 1 }] }), 5)
})

test('falls back to highest-priority enabled channel when default is unavailable or disabled', () => {
  assert.equal(resolveCheckoutChannel({ ...options, channels: [{ id: 1 }] }), 1)
  assert.equal(resolveCheckoutChannel({ ...options, disabled: c => c.id === 2 }), 1)
  assert.equal(resolveCheckoutChannel({ ...options, defaultId: 0, disabled: c => c.id === 1 }), 2)
  assert.equal(resolveCheckoutChannel({ ...options, disabled: () => true }), null)
  assert.equal(resolveCheckoutChannel({ ...options, current: 2, online: false }), null)
})

test('keeps valid manual choices through refreshes and falls back when invalidated', () => {
  const manual = { ...options, current: 1, manual: true }
  assert.equal(resolveCheckoutChannel(manual), 1)
  assert.equal(resolveCheckoutChannel({ ...manual, disabled: c => c.id === 1 }), 2)
  assert.equal(resolveCheckoutChannel({ ...manual, channels: [{ id: 2 }] }), 2)
  assert.equal(resolveCheckoutChannel({ ...manual, current: null }), 1)
  assert.equal(resolveCheckoutChannel({ ...manual, disabled: () => true }), null)
})
