<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A labeled text input with a hint and the error of its field. The error is a message key.
const props = withDefaults(
  defineProps<{
    label: string
    error?: string
    hint?: string
    type?: string
    maxlength?: number
    required?: boolean
    disabled?: boolean
    mono?: boolean
    min?: number
    max?: number
    autocomplete?: string
    readonly?: boolean
    spellcheck?: boolean
  }>(),
  {
    error: undefined,
    hint: undefined,
    type: 'text',
    maxlength: undefined,
    required: false,
    disabled: false,
    mono: false,
    min: undefined,
    max: undefined,
    autocomplete: 'off',
    readonly: false,
    spellcheck: undefined,
  },
)

const model = defineModel<string>({ required: true })
const { t } = useI18n()
const id = useId()
const describedBy = computed(
  () =>
    [props.hint ? `${id}-hint` : '', props.error ? `${id}-error` : ''].filter(Boolean).join(' ') || undefined,
)
</script>

<template>
  <UiField :data-invalid="!!error">
    <UiFieldLabel :for="id">{{ label }}</UiFieldLabel>
    <UiInput
      :id="id"
      :model-value="model"
      :type="type"
      :maxlength="maxlength"
      :min="min"
      :max="max"
      :disabled="disabled"
      :readonly="readonly"
      :spellcheck="spellcheck"
      :class="mono ? 'font-mono' : undefined"
      :autocomplete="autocomplete"
      :aria-required="required ? 'true' : undefined"
      :aria-invalid="!!error"
      :aria-describedby="describedBy"
      @update:model-value="model = String($event ?? '')"
    />
    <UiFieldDescription v-if="hint" :id="`${id}-hint`">{{ hint }}</UiFieldDescription>
    <UiFieldError :id="`${id}-error`" :errors="error ? [t(error)] : []" />
  </UiField>
</template>
