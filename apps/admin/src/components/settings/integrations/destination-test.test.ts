import { expect, it } from 'vitest'
import { redactUrls, safeErrorMessage, testErrorMessage } from './destination-test'

it('keeps only the host of any URL a provider answer quotes', () => {
  expect(redactUrls('Post "https://hooks.slack.com/services/T0/B0/secret": 404')).toBe('Post "hooks.slack.com/…": 404')
  expect(redactUrls('no link here')).toBe('no link here')
})

it('reads a transport error without a server sentence as a plain failure', () => {
  expect(testErrorMessage(new Error('[unknown] missing trailer'))).toBe('The request did not complete. Check the details and try again.')
  expect(testErrorMessage(new Error('[invalid_argument] enter an HTTPS incoming webhook URL'))).toBe('enter an HTTPS incoming webhook URL')
})

it('cuts URLs out of any server error before it is shown or toasted', () => {
  expect(safeErrorMessage(new Error('[invalid_argument] webhook https://hooks.example.com/abc/secret refused'))).toBe('webhook hooks.example.com/… refused')
})
