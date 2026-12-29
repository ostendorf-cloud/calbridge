-- SPDX-License-Identifier: Elastic-2.0

-- name: DeleteSessionsOfAccount :execrows
DELETE FROM sessions WHERE account_id = @account_id;
