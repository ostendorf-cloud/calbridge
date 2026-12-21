// SPDX-License-Identifier: Elastic-2.0

package syncengine

import "github.com/ostendorf-cloud/calbridge/internal/connector"

// Key is the source_instance_key of a source event. It is the ID of the occurrence, which a
// connector reports for a single event as its ID and for an occurrence of a series as the ID
// of that occurrence. Google puts the original start into it (series ID, underscore, start),
// Graph gives each occurrence its own stable ID. A moved series has new occurrences, so it
// is a delete of the old copies and a create of the new ones.
func Key(e connector.Event) string { return e.ID }
