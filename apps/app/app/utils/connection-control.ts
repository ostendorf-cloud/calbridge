// SPDX-License-Identifier: Elastic-2.0

/** The button that opens the tile of an account or a person, and no action in its footer. */
export function tileControl(key: string): HTMLElement | null {
  return document.querySelector<HTMLElement>(`[data-tile="${CSS.escape(key)}"] [data-tile-open]`)
}

/** The control that opens a connection: its label in the graph, or the button that covers its tile. */
export function connectionControl(id: string): HTMLElement | null {
  const mark = `[data-connection="${CSS.escape(id)}"]`
  return document.querySelector<HTMLElement>(`button${mark}, ${mark} [data-tile-open]`)
}
