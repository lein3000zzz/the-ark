-- name: ListAlertChannels :many
SELECT * FROM alert_channels
ORDER BY created_at, id;

-- name: GetAlertChannel :one
SELECT * FROM alert_channels
WHERE id = $1;

-- name: CreateAlertChannel :exec
INSERT INTO alert_channels (
    id, kind, name, enabled, config, sealed_secret, last_error, last_sent_at, created_at, updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: UpdateAlertChannel :execrows
UPDATE alert_channels
SET name = $2, enabled = $3, config = $4, sealed_secret = $5, updated_at = $6
WHERE id = $1;

-- name: NoteAlertChannel :execrows
UPDATE alert_channels
SET last_error = @last_error, last_sent_at = COALESCE(sqlc.narg('sent_at')::timestamptz, last_sent_at)
WHERE id = @id;

-- name: DeleteAlertChannel :execrows
DELETE FROM alert_channels
WHERE id = $1;

-- name: ListAlertRules :many
SELECT * FROM alert_rules
ORDER BY created_at, id;

-- name: GetAlertRule :one
SELECT * FROM alert_rules
WHERE id = $1;

-- name: CreateAlertRule :exec
INSERT INTO alert_rules (
    id, name, enabled, severity, rule_type, target_scope, source_kind, connector_kind, source_id, signal_key,
    entity_pattern, config, channel_ids, starter_key, muted_until, mute_until_recovered, created_at, updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18);

-- name: UpdateAlertRule :execrows
UPDATE alert_rules
SET name = $2,
    enabled = $3,
    severity = $4,
    rule_type = $5,
    target_scope = $6,
    source_kind = $7,
    connector_kind = $8,
    source_id = $9,
    signal_key = $10,
    entity_pattern = $11,
    config = $12,
    channel_ids = $13,
    starter_key = $14,
    muted_until = $15,
    mute_until_recovered = $16,
    updated_at = $17
WHERE id = $1;

-- name: DeleteAlertRule :execrows
DELETE FROM alert_rules
WHERE id = $1;

-- name: ListAlertStates :many
-- The order must not depend on the language that the database was made for.
SELECT * FROM alert_states
ORDER BY rule_id, source_kind COLLATE "C", source_id, entity COLLATE "C";

-- name: ListAlertStatesOf :many
SELECT * FROM alert_states
WHERE source_kind = $1 AND source_id = $2
ORDER BY rule_id, entity COLLATE "C";

-- name: PutAlertState :batchexec
INSERT INTO alert_states (
    rule_id, source_kind, source_id, entity, state, first_bad_at, last_eval_at, bad_samples, last_value, last_label,
    last_reason, active_incident_id, muted_until, mute_until_recovered, last_notified_at, last_expiry_bucket
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
ON CONFLICT (rule_id, source_kind, source_id, entity) DO UPDATE
SET state = EXCLUDED.state,
    first_bad_at = EXCLUDED.first_bad_at,
    last_eval_at = EXCLUDED.last_eval_at,
    bad_samples = EXCLUDED.bad_samples,
    last_value = EXCLUDED.last_value,
    last_label = EXCLUDED.last_label,
    last_reason = EXCLUDED.last_reason,
    active_incident_id = EXCLUDED.active_incident_id,
    muted_until = EXCLUDED.muted_until,
    mute_until_recovered = EXCLUDED.mute_until_recovered,
    last_notified_at = EXCLUDED.last_notified_at,
    last_expiry_bucket = EXCLUDED.last_expiry_bucket;

-- name: DeleteAlertState :batchexec
DELETE FROM alert_states
WHERE rule_id = $1 AND source_kind = $2 AND source_id = $3 AND entity = $4;

-- name: GetAlertIncident :one
SELECT * FROM alert_incidents
WHERE id = $1;

-- name: ListAlertIncidents :many
SELECT * FROM alert_incidents
WHERE (@status::text = '' OR status = @status::text)
  AND (sqlc.narg('before')::timestamptz IS NULL OR started_at < sqlc.narg('before')::timestamptz)
ORDER BY started_at DESC, id DESC
LIMIT @max_rows;

-- name: CountAlertIncidents :one
SELECT count(*) FROM alert_incidents
WHERE status = $1;

-- name: CreateAlertIncident :exec
INSERT INTO alert_incidents (
    id, rule_id, rule_name, severity, source_kind, source_id, source_name, entity, entity_label, status, summary,
    detail, started_at, resolved_at, external_refs
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15);

-- name: UpdateAlertIncident :execrows
UPDATE alert_incidents
SET status = $2, summary = $3, detail = $4, resolved_at = $5
WHERE id = $1;

-- name: SetAlertRefs :execrows
-- Only the key of one channel is touched, as others may store theirs at the same time.
UPDATE alert_incidents
SET external_refs = external_refs || jsonb_build_object(@channel_id::text, @refs::jsonb)
WHERE id = @id;

-- name: AddAlertDelivery :batchexec
INSERT INTO alert_deliveries (
    id, incident_id, channel_id, event_type, severity, group_key, payload, status, attempts, next_attempt_at,
    last_error, created_at, sent_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13);

-- name: ListPendingAlertDeliveries :many
SELECT * FROM alert_deliveries
WHERE status = 'pending'
ORDER BY group_key = 'digest', attempts > 0, created_at, id
LIMIT @max_rows;

-- name: ListAlertDeliveriesOf :many
SELECT * FROM alert_deliveries
WHERE incident_id = @incident_id::uuid
ORDER BY created_at, id;

-- name: UpdateAlertDelivery :batchexec
UPDATE alert_deliveries
SET group_key = $2, status = $3, attempts = $4, next_attempt_at = $5, last_error = $6, sent_at = $7
WHERE id = $1;

-- name: ListAlertMutes :many
SELECT * FROM alert_mutes
WHERE until_at > @now
ORDER BY until_at, id;

-- name: AddAlertMute :exec
INSERT INTO alert_mutes (id, scope, source_kind, source_id, until_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: DeleteAlertMute :execrows
DELETE FROM alert_mutes
WHERE id = $1;

-- name: AddAlertLinkToken :exec
INSERT INTO telegram_link_tokens (token_hash, channel_id, created_at, expires_at)
VALUES ($1, $2, $3, $4);

-- name: UseAlertLinkToken :execrows
-- Of two at the same time, the second waits for the first, and then finds that the token was used.
UPDATE telegram_link_tokens
SET used_at = @now::timestamptz
WHERE token_hash = @token_hash AND channel_id = @channel_id AND used_at IS NULL AND expires_at > @now::timestamptz;

-- name: DeleteSettledAlertDeliveries :exec
-- When one failed is not noted, but it was no earlier than it was last to be tried.
DELETE FROM alert_deliveries
WHERE status <> 'pending' AND COALESCE(sent_at, next_attempt_at) < @before::timestamptz;

-- name: DeleteResolvedAlertIncidents :exec
DELETE FROM alert_incidents
WHERE status = 'resolved' AND resolved_at < @before::timestamptz;

-- name: DeleteEndedAlertMutes :exec
DELETE FROM alert_mutes
WHERE until_at < @before;

-- name: DeleteExpiredAlertLinkTokens :exec
DELETE FROM telegram_link_tokens
WHERE expires_at < @before;
