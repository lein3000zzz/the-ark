-- name: AddSnapshot :one
INSERT INTO telemetry_snapshots (source_kind, source_id, status, latency_ms, payload, metrics, recorded_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id;

-- name: LatestSnapshots :many
-- One look into the index for each source, rather than a walk through a week of snapshots.
SELECT * FROM telemetry_snapshots
WHERE telemetry_snapshots.id = ANY(ARRAY(
    SELECT (
        SELECT s.id FROM telemetry_snapshots s
        WHERE s.source_kind = @source_kind AND s.source_id = wanted.id
        ORDER BY s.recorded_at DESC, s.id DESC
        LIMIT 1
    )
    FROM unnest(@source_ids::uuid[]) AS wanted(id)
))
ORDER BY array_position(@source_ids::uuid[], source_id);

-- name: RecentSnapshots :many
SELECT id, source_id, status, latency_ms, metrics, recorded_at
FROM telemetry_snapshots
WHERE telemetry_snapshots.id = ANY(ARRAY(
    SELECT recent.id
    FROM unnest(@source_ids::uuid[]) AS wanted(id)
    CROSS JOIN LATERAL (
        SELECT s.id FROM telemetry_snapshots s
        WHERE s.source_kind = @source_kind AND s.source_id = wanted.id
        ORDER BY s.recorded_at DESC, s.id DESC
        LIMIT @max_each
    ) AS recent
))
ORDER BY recorded_at, id;

-- name: SnapshotsSince :many
SELECT id, source_id, status, latency_ms, metrics, recorded_at
FROM telemetry_snapshots
WHERE source_kind = @source_kind AND source_id = @source_id AND recorded_at >= @since::timestamptz
ORDER BY recorded_at, id;

-- name: SnapshotPage :many
SELECT * FROM telemetry_snapshots
WHERE source_kind = @source_kind AND source_id = @source_id
  AND (recorded_at, id) > (@after::timestamptz, @after_id::bigint)
ORDER BY recorded_at, id
LIMIT @max_rows;

-- name: AddToRollups :exec
-- The arrays have one element for each value. Values of the same metric and hour are put
-- together first, as one statement may touch a row only once.
INSERT INTO telemetry_rollups_hourly (
    source_kind, source_id, metric_key, bucket, avg_val, min_val, max_val, sample_count
)
SELECT @source_kind::text, @source_id::uuid, sample.metric_key, sample.bucket,
       avg(sample.val), min(sample.val), max(sample.val), count(*)::int
FROM (
    SELECT unnest(@metric_keys::text[]) AS metric_key,
           unnest(@buckets::timestamptz[]) AS bucket,
           unnest(@vals::double precision[]) AS val
) AS sample
GROUP BY sample.metric_key, sample.bucket
ORDER BY sample.metric_key, sample.bucket
ON CONFLICT (source_kind, source_id, metric_key, bucket) DO UPDATE
SET avg_val = telemetry_rollups_hourly.avg_val
        + (EXCLUDED.avg_val - telemetry_rollups_hourly.avg_val) * EXCLUDED.sample_count
        / (telemetry_rollups_hourly.sample_count + EXCLUDED.sample_count),
    min_val = LEAST(telemetry_rollups_hourly.min_val, EXCLUDED.min_val),
    max_val = GREATEST(telemetry_rollups_hourly.max_val, EXCLUDED.max_val),
    sample_count = telemetry_rollups_hourly.sample_count + EXCLUDED.sample_count;

-- name: RollupsSince :many
SELECT * FROM telemetry_rollups_hourly
WHERE source_kind = @source_kind AND source_id = @source_id AND bucket >= @since::timestamptz
ORDER BY bucket, metric_key;

-- name: RollupMeans :many
-- An hour counts for as much as was measured in it.
SELECT source_id, (sum(avg_val * sample_count) / sum(sample_count))::double precision AS mean
FROM telemetry_rollups_hourly
WHERE source_kind = @source_kind AND source_id = ANY(@source_ids::uuid[])
  AND metric_key = @metric_key AND bucket >= @since::timestamptz
GROUP BY source_id;

-- name: AddToUptime :exec
INSERT INTO uptime_daily (
    source_kind, source_id, day, samples_total, samples_ok, samples_degraded, samples_error, latency_sum_ms, latency_count
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (source_kind, source_id, day) DO UPDATE
SET samples_total = uptime_daily.samples_total + EXCLUDED.samples_total,
    samples_ok = uptime_daily.samples_ok + EXCLUDED.samples_ok,
    samples_degraded = uptime_daily.samples_degraded + EXCLUDED.samples_degraded,
    samples_error = uptime_daily.samples_error + EXCLUDED.samples_error,
    latency_sum_ms = uptime_daily.latency_sum_ms + EXCLUDED.latency_sum_ms,
    latency_count = uptime_daily.latency_count + EXCLUDED.latency_count;

-- name: UptimeDays :many
SELECT * FROM uptime_daily
WHERE source_kind = @source_kind AND source_id = @source_id AND day >= @since
ORDER BY day;

-- name: DeleteUptimeOf :exec
DELETE FROM uptime_daily
WHERE source_kind = $1 AND source_id = $2;

-- name: DeleteSnapshotsOf :exec
DELETE FROM telemetry_snapshots
WHERE source_kind = $1 AND source_id = $2;

-- name: DeleteRollupsOf :exec
DELETE FROM telemetry_rollups_hourly
WHERE source_kind = $1 AND source_id = $2;

-- name: DeleteSnapshotsBefore :execrows
-- A part of them at a time. What is locked is being deleted already, along with its source:
-- waiting for it could end in a deadlock.
DELETE FROM telemetry_snapshots
WHERE id = ANY(ARRAY(
    SELECT expired.id FROM telemetry_snapshots AS expired
    WHERE expired.recorded_at < @before::timestamptz
    ORDER BY expired.recorded_at
    LIMIT @max_rows
    FOR UPDATE SKIP LOCKED
));

-- name: DeleteRollupsBefore :execrows
WITH expired AS MATERIALIZED (
    SELECT r.source_kind, r.source_id, r.metric_key, r.bucket FROM telemetry_rollups_hourly AS r
    WHERE r.bucket < @before::timestamptz
    ORDER BY r.bucket
    LIMIT @max_rows
    FOR UPDATE SKIP LOCKED
)
DELETE FROM telemetry_rollups_hourly
USING expired
WHERE telemetry_rollups_hourly.source_kind = expired.source_kind
  AND telemetry_rollups_hourly.source_id = expired.source_id
  AND telemetry_rollups_hourly.metric_key = expired.metric_key
  AND telemetry_rollups_hourly.bucket = expired.bucket;
