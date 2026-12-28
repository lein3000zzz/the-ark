-- name: AddRecoveryCode :exec
INSERT INTO recovery_codes (id, user_id, code_hash)
VALUES ($1, $2, $3);

-- name: UseRecoveryCode :execrows
UPDATE recovery_codes
SET used_at = @now::timestamptz
WHERE user_id = @user_id AND code_hash = @code_hash AND used_at IS NULL;

-- name: CountRecoveryCodes :one
SELECT count(*) FROM recovery_codes
WHERE user_id = $1 AND used_at IS NULL;

-- name: DeleteRecoveryCodes :exec
DELETE FROM recovery_codes
WHERE user_id = $1;
