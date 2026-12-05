// @vitest-environment jsdom
import * as Dialog from '@radix-ui/react-dialog'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { FloatingPanelContent, PanelFrame } from './floating-panel'

afterEach(cleanup)

it('keeps the sheet open for an intercepted divider press and dismisses on a backdrop press', async () => {
  const onOpenChange = vi.fn()
  render(
    <PanelFrame.Provider value={document.body}>
      <Dialog.Root open onOpenChange={onOpenChange}>
        <FloatingPanelContent record="trace" aria-describedby={undefined}>
          <Dialog.Title>Trace details</Dialog.Title>
          <div role="separator" />
        </FloatingPanelContent>
      </Dialog.Root>
    </PanelFrame.Provider>,
  )

  // Radix starts listening on the document on the next tick.
  await new Promise(resolve => setTimeout(resolve, 0))
  const divider = screen.getByRole('separator')
  // Deliver the document-level event as it arrives when the resize library
  // has handled the press before Radix's React capture handler.
  const press = new MouseEvent('pointerdown', { bubbles: true, button: 0 })
  Object.defineProperty(press, 'target', { value: divider })
  fireEvent(document, press)
  expect(onOpenChange).not.toHaveBeenCalled()

  fireEvent.pointerDown(document.body)
  expect(onOpenChange).toHaveBeenCalledWith(false)
})
