<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

// The sign-in methods of the account. Only a passkey has a button that removes it, and the list
// offers to add one when the browser can make it.
const props = defineProps<{
  items: Schemas['Identity'][]
  /** Whether the browser makes passkeys. Without it the button and the hint stay away. */
  passkeysSupported: boolean
  busy?: boolean
}>()
const emit = defineEmits<{ add: []; remove: [id: string] }>()

const { t } = useI18n()
const { formatDate } = useFormat()

const asking = ref<Schemas['Identity'] | null>(null)
const confirmOpen = computed({
  get: () => asking.value !== null,
  set: (open: boolean) => {
    // The dialog closes before the parent clears the choice, so the text stays while it fades.
    if (!open) setTimeout(() => (asking.value = null), 200)
  },
})
const needsSecond = computed(() => props.passkeysSupported && needsSecondPasskey(props.items))

function removeChosen() {
  if (asking.value) emit('remove', asking.value.id)
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <ul class="divide-y rounded-md border">
      <li v-for="item in items" :key="item.id" class="flex items-center justify-between gap-3 p-3">
        <div>
          <p class="font-medium">{{ t(`settings.identityProvider.${item.provider}`) }}</p>
          <p v-if="item.provider === passkeyProvider" class="text-sm text-muted-foreground">
            {{
              t('settings.passkeyDates', {
                added: formatDate(item.created_at),
                used: formatDate(item.last_used_at),
              })
            }}
          </p>
          <p v-else class="text-sm text-muted-foreground">
            {{ item.email }} · {{ t('settings.lastUsed', { date: formatDate(item.last_used_at) }) }}
          </p>
        </div>
        <UiButton
          v-if="item.provider === passkeyProvider"
          variant="outline"
          size="sm"
          :aria-label="t('settings.removePasskeyLabel', { date: formatDate(item.created_at) })"
          @click="asking = item"
        >
          {{ t('settings.removePasskey') }}
        </UiButton>
      </li>
    </ul>
    <p v-if="needsSecond" class="text-sm text-muted-foreground">{{ t('settings.passkeyHint') }}</p>
    <div v-if="passkeysSupported">
      <UiButton variant="outline" :disabled="busy" @click="emit('add')"
        ><Plus />{{ t('settings.addPasskey') }}</UiButton
      >
    </div>
    <ConfirmDialog
      v-model:open="confirmOpen"
      :title="t('settings.removePasskeyTitle')"
      :description="t('settings.removePasskeyText', { date: asking ? formatDate(asking.created_at) : '' })"
      :confirm-label="t('settings.removePasskeyConfirm')"
      :cancel-label="t('dialog.cancel')"
      @confirm="removeChosen"
    />
  </div>
</template>
