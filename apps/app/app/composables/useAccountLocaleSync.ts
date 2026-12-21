// SPDX-License-Identifier: Elastic-2.0

/** When a signed-in person changes the language, the account follows. */
export function useAccountLocaleSync() {
  const { locale } = useI18n()
  const session = useSessionStore()
  const { updateAccount } = useMutations()
  watch(locale, (code) => {
    const account = session.user
    if (account && account.locale !== toApiLocale(code)) {
      updateAccount.mutate({ locale: toApiLocale(code) })
    }
  })
}
