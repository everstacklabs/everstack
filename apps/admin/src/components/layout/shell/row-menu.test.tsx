// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { RowMenu, RowMenuItem } from './row-menu'

afterEach(() => { cleanup(); vi.unstubAllGlobals() })

it('keeps trigger and portaled action clicks from opening the record row', async () => {
  vi.stubGlobal('PointerEvent', MouseEvent)
  const openRecord = vi.fn()
  const confirmDelete = vi.fn()
  render(
    <div onClick={openRecord}>
      <RowMenu label="Record actions">
        <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={confirmDelete} />
      </RowMenu>
    </div>,
  )
  const trigger = screen.getByRole('button', { name: 'Record actions' })
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false })
  fireEvent.click(trigger)
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  expect(confirmDelete).toHaveBeenCalledOnce()
  expect(openRecord).not.toHaveBeenCalled()
})
