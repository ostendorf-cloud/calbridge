// SPDX-License-Identifier: Elastic-2.0

package google

// MarkerKey is the name of the private extended property that holds the copy ID of decision
// 0002. It is a constant of calbridge: never change it, or copies lose their marker. Google
// returns private extended properties with the event, so reading the marker costs no call.
const MarkerKey = "calbridgeCopyId"
