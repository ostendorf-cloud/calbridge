// SPDX-License-Identifier: Elastic-2.0
export function settingsGroups(activity: string) {
  return [{ id: 'activity', label: activity, cards: ['activity-log'] }]
}
