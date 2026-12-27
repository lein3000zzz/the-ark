-- name: CreateChallenge :exec
INSERT INTO auth_challenges (id, user_id, token_hash, otp_hash, max_attempts, expires_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: GetChallenge :one
-- Only a challenge that can still be answered.
SELECT * FROM auth_challenges
WHERE token_hash = @token_hash
  AND used_at IS NULL
  AND attempts < max_attempts
  AND expires_at > @now::timestamptz;

-- name: CountAttempt :one
-- Takes one of the attempts before the answer is looked at, so that guesses sent at the
-- same time cannot get more of them.
UPDATE auth_challenges
SET attempts = attempts + 1
WHERE token_hash = @token_hash
  AND used_at IS NULL
  AND attempts < max_attempts
  AND expires_at > @now::timestamptz
RETURNING *;

-- name: UseChallenge :execrows
-- The code's hash is compared again: a resend may have replaced it in between.
UPDATE auth_challenges
SET used_at = @now::timestamptz
WHERE id = @id AND used_at IS NULL AND otp_hash = @otp_hash;

-- name: ReplaceChallengeCode :execrows
UPDATE auth_challenges
SET otp_hash = @otp_hash, expires_at = @expires_at
WHERE id = @id
  AND used_at IS NULL
  AND attempts < max_attempts
  AND expires_at > @now::timestamptz;

-- name: DeleteChallenges :execrows
DELETE FROM auth_challenges
WHERE user_id = $1;

-- name: DeleteExpiredChallenges :exec
DELETE FROM auth_challenges
WHERE expires_at <= @now::timestamptz;
