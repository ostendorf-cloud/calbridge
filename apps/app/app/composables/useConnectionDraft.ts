// SPDX-License-Identifier: Elastic-2.0

import { computed, ref, toValue, watch, type MaybeRefOrGetter } from 'vue'
import type { Schemas } from '@calbridge/api-client'
import {
  draftOf,
  isDirty,
  isValid,
  moveRule,
  newRule,
  removeRule,
  requestOf,
  validate,
  type Draft,
} from '../utils/connection-draft'

/**
 * The editable copy of a connection for the panel. It starts again when another connection or a
 * saved one arrives, and keeps the input of a person while a save fails.
 */
export function useConnectionDraft(source: MaybeRefOrGetter<Schemas['ConnectionDetail'] | null | undefined>) {
  const draft = ref<Draft>({ level: 'busy', maxLevel: 'busy', rules: [] })
  let loaded: string | null = null

  function reset() {
    const connection = toValue(source)
    if (connection) draft.value = draftOf(connection)
  }

  // A refresh of the same connection with the same content must not wipe an edit, so the draft
  // starts again only for another connection or after a save (a new `updated_at`).
  watch(
    () => toValue(source),
    (connection) => {
      if (!connection) {
        loaded = null
        return
      }
      const marker = `${connection.id}@${connection.updated_at}`
      if (marker === loaded) return
      const same = loaded?.startsWith(`${connection.id}@`)
      loaded = marker
      const next = draftOf(connection)
      // The fields of a rule follow its key. The same keys keep the fields on the page, and the focus in them.
      if (same) {
        const before = draft.value.rules
        next.rules = next.rules.map((rule, index) => ({ ...rule, key: before[index]?.key ?? rule.key }))
      }
      draft.value = next
    },
    { immediate: true },
  )

  const dirty = computed(() => {
    const connection = toValue(source)
    return connection ? isDirty(draft.value, connection) : false
  })
  const errors = computed(() => validate(draft.value))
  const valid = computed(() => isValid(errors.value))

  function setLevel(level: Schemas['ConnectionLevel']) {
    draft.value.level = level
    // The highest level never stays below the level.
    if (rankOf(draft.value.maxLevel) < rankOf(level)) draft.value.maxLevel = level
  }
  function addRule() {
    draft.value.rules.push(newRule())
  }
  function remove(key: number) {
    draft.value.rules = removeRule(draft.value.rules, key)
  }
  function move(key: number, by: -1 | 1) {
    draft.value.rules = moveRule(draft.value.rules, key, by)
  }

  return {
    draft,
    dirty,
    errors,
    valid,
    reset,
    setLevel,
    addRule,
    remove,
    move,
    request: () => requestOf(draft.value),
  }
}

function rankOf(level: Schemas['ConnectionLevel']): number {
  return level === 'busy' ? 0 : level === 'title' ? 1 : 2
}
