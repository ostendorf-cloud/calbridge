-- SPDX-License-Identifier: Elastic-2.0

-- name: LegacyPasskeyID :one
SELECT id FROM public.identities WHERE provider='passkey' AND account_id=$1 AND subject=$2;

-- name: SessionProof :one
SELECT csrf_hash FROM accounts_go.sessions WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now();

-- name: SharedAccountExists :one
SELECT EXISTS (SELECT FROM accounts_go.accounts WHERE id=$1);

-- name: PersonalOwnerName :one
SELECT coalesce(p.display_name,'')::text AS display_name FROM public.organization_members m
 LEFT JOIN accounts_go.account_profiles p ON p.account_id=m.account_id
 WHERE m.organization_id=$1 AND m.account_id=$2 AND m.role='owner';

-- name: OperatorInvitations :many
SELECT i.id, coalesce(i.email_key,'')::text AS email, coalesce(i.payload->>'note','')::text AS note, i.created_at,
 i.expires_at, i.revoked_at, a.created_at AS used_at FROM accounts_go.invitations i
 LEFT JOIN accounts_go.invitation_acceptances a ON a.invitation_id=i.id
 WHERE i.issuer_id IS NULL AND i.scope IS NULL
 UNION ALL SELECT id,email,note,created_at,expires_at,revoked_at,used_at FROM public.invitations
 ORDER BY created_at DESC,id;

-- name: OperatorInvitationState :one
SELECT uses>0 AS used,(revoked_at IS NOT NULL)::boolean AS revoked FROM accounts_go.invitations i
 WHERE i.id=$1 AND issuer_id IS NULL AND scope IS NULL
 UNION ALL SELECT used_at IS NOT NULL,true FROM public.invitations l WHERE l.id=$1;

-- name: PendingDeletion :one
SELECT (completed_at IS NULL)::boolean AS pending FROM accounts_go.account_deletions WHERE account_id=$1;

-- name: ExportProfile :one
SELECT a.email, coalesce(p.display_name,'')::text AS display_name, p.picture, greatest(a.updated_at,p.updated_at,@changed::timestamptz)::timestamptz AS updated_at
 FROM accounts_go.accounts a LEFT JOIN accounts_go.account_profiles p ON p.account_id=a.id WHERE a.id=$1;

-- name: ExportMethods :many
SELECT CASE WHEN o.issuer='https://accounts.google.com' THEN 'google'
 WHEN o.issuer='https://appleid.apple.com' THEN 'apple'
 WHEN o.issuer LIKE 'https://login.microsoftonline.com/%' THEN 'microsoft' ELSE 'oidc' END::text AS provider,
 coalesce(e.email,'')::text AS email,o.created_at,coalesce(e.updated_at,o.created_at)::timestamptz AS last_used_at
 FROM accounts_go.oidc_identities o LEFT JOIN accounts_go.oidc_identity_emails e USING(issuer,subject)
 WHERE o.account_id=$1 UNION ALL SELECT 'microsoft',coalesce(email,''),linked_at,linked_at
 FROM accounts_go.microsoft_identity_imports m WHERE m.account_id=$1
 UNION ALL SELECT 'passkey','',created_at,updated_at FROM accounts_go.passkey_credentials k WHERE k.account_id=$1 ORDER BY 3,1,2;

-- name: ExportAcceptedInvitations :many
SELECT coalesce(i.email_key,'')::text AS email,coalesce(i.payload->>'note','')::text AS note,i.created_at,i.expires_at,a.created_at AS used_at
 FROM accounts_go.invitation_acceptances a JOIN accounts_go.invitations i ON i.id=a.invitation_id
 WHERE a.account_id=$1::uuid ORDER BY a.created_at,i.id;

-- name: ImportComplete :one
SELECT complete::boolean FROM public.account_import_complete;

-- name: SharedName :one
SELECT coalesce(nullif(btrim(p.display_name), ''), split_part(a.email, '@', 1))::text AS name
FROM accounts_go.accounts a LEFT JOIN accounts_go.account_profiles p ON p.account_id=a.id
WHERE a.id=$1;
