import { expect, it } from 'vitest'
import { gatewayImageAddress } from './hosting-address'

const gateway = 'https://admin.test:8089'

it('resolves root-relative and absolute image addresses against the exact gateway origin', () => {
  expect(gatewayImageAddress('/cover.png', gateway + '/api')).toBe(gateway + '/cover.png')
  expect(gatewayImageAddress(gateway + '/one.webp', gateway)).toBe(gateway + '/one.webp')
  expect(gatewayImageAddress('/image', 'http://localhost:8089')).toBe('http://localhost:8089/image')
})

it.each([
  undefined, null, {}, '', 'relative.png', 'http://admin.test:8089/path', 'https://admin.test/path',
  'https://child.admin.test:8089/image', 'https://admin.test.other:8089/path', '//admin.test:8089/path',
  '/\\other.test/a', 'https://bad.test@admin.test:8089/path', 'https://user:password@admin.test:8089/image',
  'data:image/svg+xml,hi', 'blob:https://admin.test:8089/image', 'javascript:alert(1)', 'file:///image',
  '/asset?id=private', '/asset#private', '/asset\n.png', 'https://[broken/path',
])('rejects untrusted or credential-bearing image addresses %j', (value) => {
  expect(gatewayImageAddress(value, gateway)).toBeUndefined()
})

it('fails closed for an invalid gateway or a switch of instance', () => {
  expect(gatewayImageAddress('/file', 'bad')).toBeUndefined()
  expect(gatewayImageAddress(gateway + '/file', 'https://other.test')).toBeUndefined()
})
