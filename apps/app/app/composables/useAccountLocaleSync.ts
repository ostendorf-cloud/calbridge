// SPDX-License-Identifier: Elastic-2.0

/** When a signed-in person changes the language, the account follows. */
export function useAccountLocaleSync() {
  const { locale, t } = useI18n()
  const session = useSessionStore()
  const notify = useNotify()
  const { updateAccount } = useMutations()
  watch(locale, (code) => {
    const account = session.user
    if (account && account.locale !== toApiLocale(code)) {
      void updateAccount
        .mutateAsync({ locale: toApiLocale(code) })
        .then(() => notify.success(t('accounts.success')), notify.failure)
    }
  })
}
