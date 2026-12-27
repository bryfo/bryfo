package mail

import (
	"context"
	"strings"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

func escapeLikeValue(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func inUUIDClause(d dbx.Dialect, col string, startIdx int, ids []uuid.UUID) (string, []any, int) {
	clause, nextIdx := d.InClause(col, startIdx, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return clause, args, nextIdx
}

func inStringClause(d dbx.Dialect, col string, startIdx int, vals []string) (string, []any, int) {
	clause, nextIdx := d.InClause(col, startIdx, len(vals))
	args := make([]any, len(vals))
	for i, v := range vals {
		args[i] = v
	}
	return clause, args, nextIdx
}

// collectReferencedUploadBlobIDsTx returns the set of upload_blob UUIDs currently referenced in
// messages.attachment_ids for userID, optionally skipping rows matching excludedMsgIDs,
// excludedThreadIDs, or excludedAccountID.
func collectReferencedUploadBlobIDsTx(
	ctx context.Context,
	tx dbx.Tx,
	userID uuid.UUID,
	excludedMsgIDs map[uuid.UUID]struct{},
	excludedThreadIDs map[uuid.UUID]struct{},
	excludedAccountID uuid.UUID,
) map[uuid.UUID]struct{} {
	ref := make(map[uuid.UUID]struct{})
	rows, err := tx.Query(ctx, `
		SELECT id, thread_id, account_id, attachment_ids
		FROM messages
		WHERE user_id = $1
		  AND attachment_ids IS NOT NULL
		  AND CAST(attachment_ids AS TEXT) NOT IN ('', '[]', '{}')
	`, userID)
	if err != nil {
		return ref
	}
	defer rows.Close()

	for rows.Next() {
		var mid, tid, aid uuid.UUID
		var attIDs []uuid.UUID
		if err := rows.Scan(&mid, &tid, &aid, &attIDs); err != nil {
			continue
		}
		if excludedAccountID != uuid.Nil && aid == excludedAccountID {
			continue
		}
		if len(excludedMsgIDs) > 0 {
			if _, skip := excludedMsgIDs[mid]; skip {
				continue
			}
		}
		if len(excludedThreadIDs) > 0 {
			if _, skip := excludedThreadIDs[tid]; skip {
				continue
			}
		}
		for _, id := range attIDs {
			if id != uuid.Nil {
				ref[id] = struct{}{}
			}
		}
	}
	return ref
}

// deleteUnreferencedUploadBlobsTx deletes candidate upload_blobs rows for userID that are no longer
// referenced by any message's attachment_ids (after applying optional exclusions), returning their
// physical blob_keys and total freed size_bytes.
func deleteUnreferencedUploadBlobsTx(
	ctx context.Context,
	tx dbx.Tx,
	userID uuid.UUID,
	candidates []uuid.UUID,
	excludedMsgIDs map[uuid.UUID]struct{},
	excludedThreadIDs map[uuid.UUID]struct{},
	excludedAccountID uuid.UUID,
) ([]string, int64) {
	if len(candidates) == 0 {
		return nil, 0
	}
	stillRef := collectReferencedUploadBlobIDsTx(ctx, tx, userID, excludedMsgIDs, excludedThreadIDs, excludedAccountID)
	toDelete := make([]uuid.UUID, 0, len(candidates))
	seen := make(map[uuid.UUID]struct{}, len(candidates))
	for _, cid := range candidates {
		if cid == uuid.Nil {
			continue
		}
		if _, dup := seen[cid]; dup {
			continue
		}
		seen[cid] = struct{}{}
		if _, used := stillRef[cid]; !used {
			toDelete = append(toDelete, cid)
		}
	}
	if len(toDelete) == 0 {
		return nil, 0
	}

	clause, idArgs, _ := inUUIDClause(tx.Dialect(), "id", 2, toDelete)
	args := append([]any{userID}, idArgs...)
	rows, err := tx.Query(ctx, `
		DELETE FROM upload_blobs
		WHERE user_id = $1 AND `+clause+`
		RETURNING blob_key, size_bytes
	`, args...)
	if err != nil {
		return nil, 0
	}
	defer rows.Close()

	var keys []string
	var freed int64
	for rows.Next() {
		var k string
		var sz int64
		if rows.Scan(&k, &sz) == nil {
			if k != "" {
				keys = append(keys, k)
			}
			freed += sz
		}
	}
	return keys, freed
}

func deductUserStorageTx(ctx context.Context, tx dbx.Tx, userID uuid.UUID, freedBytes int64) error {
	if freedBytes <= 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `
		UPDATE users
		SET storage_used_bytes = CASE
			WHEN COALESCE(storage_used_bytes, 0) - $2 > 0 THEN COALESCE(storage_used_bytes, 0) - $2
			ELSE 0
		END
		WHERE id = $1
	`, userID, freedBytes)
	return err
}
