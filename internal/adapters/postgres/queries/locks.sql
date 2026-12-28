-- name: TakeLock :exec
-- Whoever takes the same lock waits until this transaction ends.
SELECT pg_advisory_xact_lock(@lock_id::bigint);
