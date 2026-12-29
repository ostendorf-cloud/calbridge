-- SPDX-License-Identifier: Elastic-2.0

-- name: ListIdentitiesForExport :many
SELECT provider, email, created_at, last_used_at
FROM identities
WHERE account_id = @account_id
ORDER BY created_at, id;
