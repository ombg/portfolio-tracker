-- Allocation targets (FR-11, D-42). Run in db.WithUser: RLS limits every query to the signed-in user's rows.

-- name: ListTargets :many
SELECT dimension, bucket, target_pct, updated_at
FROM core.allocation_targets
ORDER BY dimension, target_pct DESC, bucket;

-- name: DeleteTargets :exec
DELETE FROM core.allocation_targets WHERE dimension = @dimension;

-- name: InsertTarget :exec
INSERT INTO core.allocation_targets (user_id, dimension, bucket, target_pct)
VALUES (core.current_user_id(), @dimension, @bucket, @target_pct);
