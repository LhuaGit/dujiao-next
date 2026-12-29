import test from 'node:test'
import assert from 'node:assert/strict'
import {
  filterVisiblePersonalSections,
  isAffiliateAvailableOnSite,
  isPersonalSectionHidden,
} from '../src/utils/tenantFeature.ts'

const sections = [
  { key: 'overview' },
  { key: 'orders' },
  { key: 'wallet' },
  { key: 'affiliate' },
  { key: 'reseller' },
  { key: 'giftCard' },
  { key: 'security' },
  { key: 'api' },
  { key: 'profile' },
]

test('main site hides reseller, giftCard, and api entries while exposing remaining sections', () => {
  const visible = filterVisiblePersonalSections(sections, {
    isResellerTenant: false,
    canAccessResellerConsole: true,
  })
  assert.deepEqual(
    visible.map((item) => item.key),
    ['overview', 'orders', 'wallet', 'affiliate', 'security', 'profile'],
  )
})

test('reseller subsite hides affiliate as well as temporarily hidden entries', () => {
  const visible = filterVisiblePersonalSections(sections, {
    isResellerTenant: true,
    canAccessResellerConsole: false,
  })
  assert.deepEqual(
    visible.map((item) => item.key),
    ['overview', 'orders', 'wallet', 'security', 'profile'],
  )
})

test('non-reseller users still see affiliate while hidden entries remain filtered', () => {
  const visible = filterVisiblePersonalSections(sections, {
    isResellerTenant: false,
    canAccessResellerConsole: false,
  })
  assert.equal(visible.some((item) => item.key === 'reseller'), false)
  assert.equal(visible.some((item) => item.key === 'giftCard'), false)
  assert.equal(visible.some((item) => item.key === 'api'), false)
  assert.equal(visible.some((item) => item.key === 'affiliate'), true)
})

test('isPersonalSectionHidden marks reseller, giftCard, and api as hidden', () => {
  assert.equal(isPersonalSectionHidden('reseller'), true)
  assert.equal(isPersonalSectionHidden('giftCard'), true)
  assert.equal(isPersonalSectionHidden('api'), true)
  assert.equal(isPersonalSectionHidden('overview'), false)
  assert.equal(isPersonalSectionHidden('security'), false)
})

test('affiliate availability is the inverse of reseller tenant', () => {
  assert.equal(isAffiliateAvailableOnSite(false), true)
  assert.equal(isAffiliateAvailableOnSite(true), false)
})
