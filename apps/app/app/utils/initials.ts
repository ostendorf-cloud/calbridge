// SPDX-License-Identifier: Elastic-2.0

/**
 * Two letters for the mark of a person: the first ones of the first two words of a name, or the
 * first two of a single word. Of an address only the part before the @ counts.
 */
export function initialsOf(name: string): string {
  const words = (name.split('@')[0] ?? '').split(/[^\p{L}\p{N}]+/u).filter((word) => /^\p{L}/u.test(word))
  const [first = '', second = ''] = words
  const letters = second ? [[...first][0], [...second][0]] : [...first].slice(0, 2)
  return letters.join('').toUpperCase()
}
