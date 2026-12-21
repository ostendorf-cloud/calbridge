-- SPDX-License-Identifier: Elastic-2.0

-- The role the API connects as in the local Compose setup. It owns nothing and has no BYPASSRLS,
-- so the row-level security policies bind it. The migrations grant it the rights it needs.
-- The password is for local use only.
CREATE ROLE calbridge_api LOGIN PASSWORD 'calbridge_api';
