<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  cloudflarePlaceholder,
  hetznerDatabaseBackupDaysPlaceholder,
  hetznerHostingPlaceholder,
  hetznerMailPlaceholder,
  operatorPlaceholders,
  selfHostingPlaceholder,
} from '#ui/operator'
import { browserStorage, privacySections } from '../legal/text'

// The shared blocks of the library with the sections of calbridge between them. The deployment
// chooses the blocks on hosting, Cloudflare and mail, and the days that the block on the copies
// of the database names. Without days that block is not shown.
const { t, locale } = useI18n()
const switchLocalePath = useSwitchLocalePath()
useLegalHead(
  '/privacy',
  () => t('privacy.title'),
  () => t('privacy.description'),
)
</script>

<template>
  <CustomLegalPage
    :title="t('privacy.title')"
    :locale="locale"
    :operator="operatorPlaceholders"
    :missing-label="t('legal.missing')"
    :german-to="switchLocalePath('de-DE')"
  >
    <LegalHosting
      :locale="locale"
      :self-hosting="selfHostingPlaceholder"
      :hetzner-hosting="hetznerHostingPlaceholder"
    />
    <LegalCloudflare :locale="locale" :cloudflare="cloudflarePlaceholder" />
    <LegalCopies :locale="locale" :database-backup-days="hetznerDatabaseBackupDaysPlaceholder" />
    <LegalController :locale="locale" :operator="operatorPlaceholders" />
    <LegalRights :locale="locale" />
    <LegalEncryption :locale="locale" :cloudflare="cloudflarePlaceholder" />
    <div :lang="locale" class="flex flex-col gap-8">
      <section
        v-for="section in privacySections[locale]"
        :id="section.id"
        :key="section.id"
        class="flex flex-col gap-3"
      >
        <h2 class="text-xl font-semibold">{{ section.title }}</h2>
        <p v-for="paragraph in section.paragraphs" :key="paragraph">{{ paragraph }}</p>
      </section>
    </div>
    <LegalLocalStorage :locale="locale">
      <p v-for="paragraph in browserStorage[locale]" :key="paragraph">{{ paragraph }}</p>
    </LegalLocalStorage>
    <LegalServerLogs
      :locale="locale"
      :self-hosting="selfHostingPlaceholder"
      :hetzner-hosting="hetznerHostingPlaceholder"
    />
    <LegalContact :locale="locale" :hetzner-mail="hetznerMailPlaceholder" />
  </CustomLegalPage>
</template>
