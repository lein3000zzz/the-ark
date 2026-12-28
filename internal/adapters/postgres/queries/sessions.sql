-- name: CreateSession :exec
INSERT INTO sessions (
    id, user_id, token_hash, user_agent, ip_address, via_tailnet, expires_at, last_seen_at, created_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8);

-- name: GetSessionByToken :one
SELECT sqlc.embed(sessions), sqlc.embed(users)
FROM sessions
JOIN users ON users.id = sessions.user_id
WHERE sessions.token_hash = @token_hash AND sessions.expires_at > @now::timestamptz;

-- name: TouchSession :exec
UPDATE sessions
SET last_seen_at = @now::timestamptz, ip_address = @ip_address, via_tailnet = @via_tailnet
WHERE id = @id;

-- name: ListSessions :many
SELECT * FROM sessions
WHERE user_id = @user_id AND expires_at > @now::timestamptz
ORDER BY last_seen_at DESC, id;

-- name: DeleteSession :execrows
DELETE FROM sessions
WHERE id = $1 AND user_id = $2;

-- name: DeleteOtherSessions :execrows
-- With the nil UUID to keep, this deletes all of them.
DELETE FROM sessions
WHERE user_id = @user_id AND id <> @keep;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions
WHERE expires_at <= @now::timestamptz;
