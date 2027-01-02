// SPDX-License-Identifier: Elastic-2.0

/**
 * The control that opens a connection: its label in the graph, or Edit in the list. The list draws
 * a table and cards and hides one of them by CSS, so this takes the visible one.
 */
export function connectionControl(id: string): HTMLElement | null {
  const mark = `[data-connection="${CSS.escape(id)}"]`
  const buttons = document.querySelectorAll<HTMLElement>(`button${mark}, ${mark} button`)
  return [...buttons].find((button) => button.checkVisibility()) ?? null
}
