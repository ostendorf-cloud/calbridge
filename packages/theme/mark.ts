// SPDX-License-Identifier: Elastic-2.0

// Two 7 by 14 calendar sheets with rounded corners in a 24 by 24 view box.
const sheet = (x: number) =>
  `M${x} 6.6a1.6 1.6 0 0 1 1.6-1.6h3.8a1.6 1.6 0 0 1 1.6 1.6v10.8a1.6 1.6 0 0 1-1.6 1.6h-3.8A1.6 1.6 0 0 1 ${x} 17.4ZM${x} 9h7`

export const calendarPath = `${sheet(1)}${sheet(16)}M9.5 14h4.5M12 12l2 2-2 2`
export const strokeWidth = 1.6
