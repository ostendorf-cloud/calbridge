// SPDX-License-Identifier: Elastic-2.0

/**
 * Moves the focus only when nothing has it, so a person who has moved on is not pulled back. A dialog
 * that fades out still holds the focus and is about to drop it.
 */
export function focusIfLost(target: HTMLElement | null) {
  const active = document.activeElement
  if (!active || active === document.body || active.closest('[role$="dialog"][data-state="closed"]'))
    target?.focus()
}

/**
 * The browser drops the focus of a control that is disabled while its request runs. This runs the
 * request and then gives the focus back to the control.
 */
export async function keepFocus<T>(run: () => Promise<T>): Promise<T> {
  const control = document.activeElement
  try {
    return await run()
  } finally {
    await nextTick()
    if (control instanceof HTMLElement) focusIfLost(control)
  }
}

/** Gives a focus that was lost to the main heading, once the page shows its new state. */
export async function focusHeadingIfLost() {
  await nextTick()
  focusIfLost(document.querySelector('h1'))
}

/**
 * For a panel that closes: gives the focus to the control that stands for what the panel showed, or
 * to the main heading when it is gone. What opened the panel can be an address or another button.
 */
export function returnFocus(event: Event, control: () => HTMLElement | null) {
  event.preventDefault()
  const target = control() ?? document.querySelector('h1')
  target?.focus()
}
