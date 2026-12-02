-- Allocation targets (FR-11, D-42). Run in db.WithUser: RLS limits every query to the signed-in user's rows.

-- name: ListTargets :many
-- The active targets.
SELECT dimension, bucket, target_pct, created_at
FROM core.allocation_targets
WHERE superseded_at IS NULL
ORDER BY dimension, target_pct DESC, bucket;

-- name: SupersedeTargets :exec
-- Saving a dimension's set retires its active rows (never deleted, NFR-3).
UPDATE core.allocation_targets SET superseded_at = now()
WHERE dimension = @dimension AND superseded_at IS NULL;

-- name: InsertTarget :exec
INSERT INTO core.allocation_targets (user_id, dimension, bucket, target_pct)
VALUES (core.current_user_id(), @dimension, @bucket, @target_pct);
