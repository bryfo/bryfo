package queue

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"time"

	"bryfo/internal/billing"
	"bryfo/internal/dbx"
	"bryfo/internal/storage"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	TaskMaintenanceGC = "maintenance:gc"

	defaultTrashSpamRetention = 30 * 24 * time.Hour
	defaultUploadBlobTTL      = 24 * time.Hour
	defaultOrphanBlobMinAge   = 24 * time.Hour
	defaultTempFileMinAge     = 1 * time.Hour
)

type GCStats struct {
	ExpiredTrashSpamThreads   int `json:"expired_trash_spam_threads"`
	DeletedUploadBlobs        int `json:"deleted_upload_blobs"`
	ExpiredMCPActions         int `json:"expired_mcp_actions"`
	ExpiredBIMICache          int `json:"expired_bimi_cache"`
	ExpiredEphemeralCache     int `json:"expired_ephemeral_cache"`
	ExpiredRawCache           int `json:"expired_raw_cache"`
	ExpiredVerificationTokens int `json:"expired_verification_tokens"`
	ExpiredUserSessions       int `json:"expired_user_sessions"`
	SweptZeroedBlobs          int `json:"swept_zeroed_blobs"`
	ReconciledBlobRefs        int `json:"reconciled_blob_refs"`
	OrphanDiskBlobs           int `json:"orphan_disk_blobs"`
	FreedBlobs                int `json:"freed_blobs"`
}

// SetOnPlanChanged registers a callback invoked when periodic billing maintenance downgrades an expired subscription.
func (w *Worker) SetOnPlanChanged(fn func(ctx context.Context, userID uuid.UUID, newPlanID string)) {
	if w == nil {
		return
	}
	w.errMu.Lock()
	w.onPlanChanged = fn
	w.errMu.Unlock()
}

func (w *Worker) getOnPlanChanged() func(ctx context.Context, userID uuid.UUID, newPlanID string) {
	if w == nil {
		return nil
	}
	w.errMu.RLock()
	fn := w.onPlanChanged
	w.errMu.RUnlock()
	return fn
}

// RunMaintenanceGC cleans expired trash/spam mail (>30d), unreferenced upload_blobs (>24h),
// expired mcp_pending_actions, expired bimi_cache records & files, and orphan blobs on disk.
func RunMaintenanceGC(ctx context.Context, pool *pgxpool.Pool, blobs storage.Store, logger *slog.Logger) (*GCStats, error) {
	return RunMaintenanceGCWithHook(ctx, pool, blobs, logger, nil)
}

// RunMaintenanceGCWithHook runs full maintenance GC on PostgreSQL and forwards onPlanChanged to billing maintenance.
func RunMaintenanceGCWithHook(ctx context.Context, pool *pgxpool.Pool, blobs storage.Store, logger *slog.Logger, onPlanChanged func(ctx context.Context, userID uuid.UUID, newPlanID string)) (*GCStats, error) {
	var database dbx.DB
	if pool != nil {
		database = dbx.WrapPG(pool)
	}
	return RunMaintenanceGCWithDB(ctx, database, blobs, logger, onPlanChanged)
}

// RunMaintenanceGCWithDB executes maintenance garbage collection on either PostgreSQL or SQLite via dbx.DB.
func RunMaintenanceGCWithDB(ctx context.Context, database dbx.DB, blobs storage.Store, logger *slog.Logger, onPlanChanged func(ctx context.Context, userID uuid.UUID, newPlanID string)) (*GCStats, error) {
	stats := &GCStats{}
	now := dbx.NowUTC()
	trashCutoff := now.Add(-defaultTrashSpamRetention)

	if database != nil {
		// 1. 清理超过 30 天的回收站/垃圾箱会话及关联 Blob
		tRows, err := database.Query(ctx, `
			SELECT id FROM threads
			WHERE primary_role IN ('trash', 'spam') AND updated_at < $1
			LIMIT 500
		`, trashCutoff)
		if err != nil {
			return stats, fmt.Errorf("gc.trash_spam: query threads: %w", err)
		}
		expiredThreadIDs := make([]uuid.UUID, 0)
		for tRows.Next() {
			var tid uuid.UUID
			if tRows.Scan(&tid) == nil {
				expiredThreadIDs = append(expiredThreadIDs, tid)
			}
		}
		tRows.Close()

		if len(expiredThreadIDs) > 0 {
			blobKeys := collectBlobKeysForThreadsDB(ctx, database, expiredThreadIDs)
			inExpr, inArgs := uuidInClause(database.Dialect(), "id", 1, expiredThreadIDs)
			tag, err := database.Exec(ctx, `DELETE FROM threads WHERE `+inExpr, inArgs...)
			if err != nil {
				return stats, fmt.Errorf("gc.trash_spam: delete threads: %w", err)
			}
			stats.ExpiredTrashSpamThreads = int(tag.RowsAffected())
			stats.FreedBlobs += deleteBlobsBestEffort(blobs, blobKeys, logger)
		}

		// 2. 清理超过 24h 且未被任何消息引用的 upload_blobs
		uploadCutoff := now.Add(-defaultUploadBlobTTL)
		deletedUploads, uploadKeys, err := sweepUnreferencedUploadBlobsDB(ctx, database, uploadCutoff)
		if err != nil {
			return stats, fmt.Errorf("gc.upload_blobs: %w", err)
		}
		stats.DeletedUploadBlobs = deletedUploads
		stats.FreedBlobs += deleteBlobsBestEffort(blobs, uploadKeys, logger)

		// 3. 标记已过期的 pending MCP 审批，并清理超过 30 天的历史过期/已处理审批
		_, _ = database.Exec(ctx, `
			UPDATE mcp_pending_actions
			SET status = 'expired'
			WHERE status = 'pending' AND expires_at < $1
		`, now)
		mcpTag, err := database.Exec(ctx, `
			DELETE FROM mcp_pending_actions
			WHERE status IN ('expired', 'rejected', 'executed', 'failed')
			  AND created_at < $1
		`, trashCutoff)
		if err != nil {
			return stats, fmt.Errorf("gc.mcp_pending_actions: %w", err)
		}
		stats.ExpiredMCPActions = int(mcpTag.RowsAffected())

		// 4. 清理已过期的 bimi_cache 及对应磁盘文件
		bimiCutoff := now.Add(-24 * time.Hour)
		bRows, err := database.Query(ctx, `
			SELECT domain, COALESCE(blob_key, '') FROM bimi_cache
			WHERE expires_at < $1
		`, bimiCutoff)
		if err != nil {
			return stats, fmt.Errorf("gc.bimi_cache: %w", err)
		}
		bimiDomains := make([]string, 0)
		bimiKeys := make([]string, 0)
		for bRows.Next() {
			var dom, k string
			if bRows.Scan(&dom, &k) == nil {
				bimiDomains = append(bimiDomains, dom)
				if k != "" {
					bimiKeys = append(bimiKeys, k)
				}
			}
		}
		bRows.Close()
		if len(bimiDomains) > 0 {
			inExpr, inArgs := stringInClause(database.Dialect(), "domain", 1, bimiDomains)
			if tag, dErr := database.Exec(ctx, `DELETE FROM bimi_cache WHERE `+inExpr, inArgs...); dErr == nil {
				stats.ExpiredBIMICache = int(tag.RowsAffected())
			}
			stats.FreedBlobs += deleteBlobsBestEffort(blobs, bimiKeys, logger)
		}

		// 4b. 清理过期的按需拉取临时缓存附件（7 天 TTL）并释放其底层缓存 Blob
		if eRows, eErr := database.Query(ctx, `
			SELECT id, blob_key FROM attachments
			WHERE stored_remotely = TRUE AND cached_until IS NOT NULL AND cached_until < $1 AND COALESCE(blob_key, '') <> ''
			LIMIT 500
		`, now); eErr == nil {
			expiredAttIDs := make([]uuid.UUID, 0)
			ephemeralKeys := make([]string, 0)
			for eRows.Next() {
				var id uuid.UUID
				var k string
				if eRows.Scan(&id, &k) == nil && k != "" {
					expiredAttIDs = append(expiredAttIDs, id)
					ephemeralKeys = append(ephemeralKeys, k)
				}
			}
			eRows.Close()
			if len(expiredAttIDs) > 0 {
				inExpr, inArgs := uuidInClause(database.Dialect(), "id", 1, expiredAttIDs)
				if _, uErr := database.Exec(ctx, `
					UPDATE attachments
					SET blob_key = '', blob_sha256 = NULL, cached_until = NULL
					WHERE `+inExpr, inArgs...); uErr == nil {
					stats.ExpiredEphemeralCache = len(expiredAttIDs)
					stats.FreedBlobs += deleteBlobsBestEffort(blobs, ephemeralKeys, logger)
				}
			}
		}

		// 4b-2. 清理过期的按需拉取原始邮件临时缓存（messages.raw_cached_until，7 天 TTL）并释放其底层缓存 Blob
		if rRows, rErr := database.Query(ctx, `
			SELECT id, raw_blob_key FROM messages
			WHERE COALESCE(raw_stored_remotely, FALSE) = TRUE
			  AND raw_cached_until IS NOT NULL
			  AND raw_cached_until < $1
			  AND COALESCE(raw_blob_key, '') <> ''
			LIMIT 500
		`, now); rErr == nil {
			expiredMsgIDs := make([]uuid.UUID, 0)
			rawEphemeralKeys := make([]string, 0)
			for rRows.Next() {
				var id uuid.UUID
				var k string
				if rRows.Scan(&id, &k) == nil && k != "" {
					expiredMsgIDs = append(expiredMsgIDs, id)
					rawEphemeralKeys = append(rawEphemeralKeys, k)
				}
			}
			rRows.Close()
			if len(expiredMsgIDs) > 0 {
				inExpr, inArgs := uuidInClause(database.Dialect(), "id", 1, expiredMsgIDs)
				if _, uErr := database.Exec(ctx, `
					UPDATE messages
					SET raw_blob_key = NULL, raw_blob_sha256 = NULL, raw_cached_until = NULL
					WHERE `+inExpr, inArgs...); uErr == nil {
					stats.ExpiredRawCache = len(expiredMsgIDs)
					stats.FreedBlobs += deleteBlobsBestEffort(blobs, rawEphemeralKeys, logger)
				}
			}
		}

		// 4b-3 & 4b-4: PostgreSQL multi-tenant auth tables (not present in SQLite local mode).
		if !database.Dialect().IsSQLite() {
			verifyCutoff := now.Add(-7 * 24 * time.Hour)
			if vTag, vErr := database.Exec(ctx, `
				DELETE FROM auth_verification_tokens
				WHERE (consumed_at IS NOT NULL AND consumed_at < $1)
				   OR (expires_at < $1)
			`, verifyCutoff); vErr == nil {
				stats.ExpiredVerificationTokens = int(vTag.RowsAffected())
			} else if logger != nil {
				logger.Warn("gc auth_verification_tokens failed", "err", vErr)
			}

			sessCutoff := now.Add(-90 * 24 * time.Hour)
			if sTag, sErr := database.Exec(ctx, `
				DELETE FROM user_sessions
				WHERE (revoked_at IS NOT NULL AND revoked_at < $1)
				   OR (expires_at < $1)
			`, sessCutoff); sErr == nil {
				stats.ExpiredUserSessions = int(sTag.RowsAffected())
			} else if logger != nil {
				logger.Warn("gc user_sessions failed", "err", sErr)
			}
		}

		// 4c. 校准每用户 storage_used_bytes（排除 stored_remotely 的远端大附件）
		_, _ = database.Exec(ctx, `
			UPDATE users
			SET storage_used_bytes =
				  COALESCE((SELECT SUM(a.size_bytes) FROM attachments a WHERE a.user_id = users.id AND COALESCE(a.stored_remotely, FALSE) = FALSE), 0)
				+ COALESCE((SELECT SUM(m.raw_size_bytes) FROM messages m WHERE m.user_id = users.id AND m.raw_blob_key IS NOT NULL AND m.raw_blob_key <> '' AND COALESCE(m.raw_stored_remotely, FALSE) = FALSE), 0)
				+ COALESCE((SELECT SUM(ub.size_bytes) FROM upload_blobs ub WHERE ub.user_id = users.id), 0)
		`)

		// 4d. 两阶段墓碑物理清理：清理归零超过 1 小时的 blob_objects（先删行并成功删除底层对象后再提交）
		swept, sErr := SweepZeroedBlobsDB(ctx, database, blobs, logger)
		if sErr != nil {
			return stats, fmt.Errorf("gc.sweep_zeroed_blobs: %w", sErr)
		}
		stats.SweptZeroedBlobs = swept
		stats.FreedBlobs += swept

		// 4e. 周期核验并修复 blob_objects.ref_count 与业务表的引用一致性
		reconciled, rErr := ReconcileBlobRefCountsDB(ctx, database, logger)
		if rErr != nil {
			if logger != nil {
				logger.Warn("gc reconcile blob ref_counts failed", "err", rErr)
			}
		} else {
			stats.ReconciledBlobRefs = reconciled
		}
	}

	// 5. 清理孤儿磁盘 Blob（仅删除早于 24h 且数据库零引用的文件，以及早于 1h 的残余 .tmp-* 临时文件）
	if walkable, ok := blobs.(storage.WalkableStore); ok && database != nil {
		referenced, err := loadReferencedBlobKeysDB(ctx, database)
		if err != nil {
			return stats, fmt.Errorf("gc.orphans: load references: %w", err)
		}
		n, err := SweepOrphanBlobs(walkable, referenced, now, defaultOrphanBlobMinAge, defaultTempFileMinAge, logger)
		if err != nil {
			return stats, fmt.Errorf("gc.orphans: sweep: %w", err)
		}
		stats.OrphanDiskBlobs = n
		stats.FreedBlobs += n
	}

	if logger != nil {
		logger.Info("maintenance gc completed",
			"expired_trash_spam_threads", stats.ExpiredTrashSpamThreads,
			"deleted_upload_blobs", stats.DeletedUploadBlobs,
			"expired_mcp_actions", stats.ExpiredMCPActions,
			"expired_bimi_cache", stats.ExpiredBIMICache,
			"expired_ephemeral_cache", stats.ExpiredEphemeralCache,
			"expired_raw_cache", stats.ExpiredRawCache,
			"expired_verification_tokens", stats.ExpiredVerificationTokens,
			"expired_user_sessions", stats.ExpiredUserSessions,
			"swept_zeroed_blobs", stats.SweptZeroedBlobs,
			"reconciled_blob_refs", stats.ReconciledBlobRefs,
			"orphan_disk_blobs", stats.OrphanDiskBlobs,
			"freed_blobs", stats.FreedBlobs,
		)
	}

	if database != nil && !database.Dialect().IsSQLite() {
		if pool, ok := database.UnderlyingPG().(*pgxpool.Pool); ok && pool != nil {
			if bStats, bErr := billing.RunBillingMaintenanceWithOptions(ctx, pool, logger, billing.MaintenanceOptions{
				OnPlanChanged: onPlanChanged,
			}); bErr != nil {
				if logger != nil {
					logger.Warn("billing maintenance failed", "err", bErr)
				}
			} else if logger != nil && (bStats.ExpiredOrders > 0 || bStats.DowngradedSubs > 0 || bStats.ZeroedCreditBuckets > 0 || bStats.ReconciledWallets > 0 || bStats.MonthlyBonusesGranted > 0) {
				logger.Info("billing maintenance completed",
					"expired_orders", bStats.ExpiredOrders,
					"downgraded_subs", bStats.DowngradedSubs,
					"zeroed_credit_buckets", bStats.ZeroedCreditBuckets,
					"reconciled_wallets", bStats.ReconciledWallets,
					"monthly_bonuses_granted", bStats.MonthlyBonusesGranted,
				)
			}
		}
	}

	return stats, nil
}

func sweepUnreferencedUploadBlobsDB(ctx context.Context, database dbx.DB, uploadCutoff time.Time) (int, []string, error) {
	rows, err := database.Query(ctx, `
		SELECT id, blob_key FROM upload_blobs
		WHERE created_at < $1
	`, uploadCutoff)
	if err != nil {
		return 0, nil, err
	}
	type candidate struct {
		id      uuid.UUID
		blobKey string
	}
	candidates := make([]candidate, 0)
	for rows.Next() {
		var c candidate
		if rows.Scan(&c.id, &c.blobKey) == nil {
			candidates = append(candidates, c)
		}
	}
	if rErr := rows.Err(); rErr != nil {
		rows.Close()
		return 0, nil, rErr
	}
	rows.Close()
	if len(candidates) == 0 {
		return 0, nil, nil
	}

	referenced := make(map[uuid.UUID]struct{})
	refQuery := `SELECT attachment_ids FROM messages WHERE attachment_ids IS NOT NULL AND cardinality(attachment_ids) > 0`
	if database.Dialect().IsSQLite() {
		refQuery = `SELECT attachment_ids FROM messages WHERE attachment_ids IS NOT NULL AND attachment_ids <> '' AND attachment_ids <> '[]'`
	}
	if mRows, mErr := database.Query(ctx, refQuery); mErr == nil {
		for mRows.Next() {
			var ids []uuid.UUID
			if mRows.Scan(&ids) == nil {
				for _, id := range ids {
					referenced[id] = struct{}{}
				}
			}
		}
		mRows.Close()
	}

	delIDs := make([]uuid.UUID, 0, len(candidates))
	delKeys := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if _, used := referenced[c.id]; used {
			continue
		}
		delIDs = append(delIDs, c.id)
		if c.blobKey != "" {
			delKeys = append(delKeys, c.blobKey)
		}
	}
	if len(delIDs) == 0 {
		return 0, nil, nil
	}
	inExpr, inArgs := uuidInClause(database.Dialect(), "id", 1, delIDs)
	tag, err := database.Exec(ctx, `DELETE FROM upload_blobs WHERE `+inExpr, inArgs...)
	if err != nil {
		return 0, nil, err
	}
	return int(tag.RowsAffected()), delKeys, nil
}

// SweepZeroedBlobs 执行两阶段墓碑物理回收（PostgreSQL 兼容封装）。
func SweepZeroedBlobs(ctx context.Context, pool *pgxpool.Pool, blobs storage.Store, logger *slog.Logger) (int, error) {
	if pool == nil || blobs == nil {
		return 0, nil
	}
	return SweepZeroedBlobsDB(ctx, dbx.WrapPG(pool), blobs, logger)
}

// SweepZeroedBlobsDB 执行双数据库两阶段墓碑物理回收：
// 按批锁定 ref_count <= 0 且 zeroed_at 超过 1 小时的记录，先在事务/保存点内删 blob_objects 行，
// 成功删除底层物理对象后才保留该删除提交；若物理删除失败则回滚该保存点等待下次重试。
func SweepZeroedBlobsDB(ctx context.Context, database dbx.DB, blobs storage.Store, logger *slog.Logger) (int, error) {
	if database == nil || blobs == nil {
		return 0, nil
	}
	deletePhysical := func(backend, key string) error {
		if bdd, ok := blobs.(storage.BackendDirectDeleteStore); ok {
			return bdd.DeleteDirectFromBackend(backend, key)
		}
		if ba, ok := blobs.(storage.BackendAwareStore); ok && strings.TrimSpace(backend) != "" {
			return ba.DeleteFromBackend(backend, key)
		}
		if dd, ok := blobs.(storage.DirectDeleteStore); ok {
			return dd.DeleteDirect(key)
		}
		return blobs.Delete(key)
	}

	type zeroedTarget struct {
		key     string
		backend string
	}

	const maxBatches = 5
	totalDeleted := 0
	graceCutoff := dbx.NowUTC().Add(-time.Hour)
	for batch := 0; batch < maxBatches; batch++ {
		tx, err := database.BeginWrite(ctx)
		if err != nil {
			return totalDeleted, err
		}

		query := `
			SELECT storage_key, COALESCE(storage_backend, '')
			FROM blob_objects
			WHERE ref_count <= 0
			  AND zeroed_at IS NOT NULL
			  AND zeroed_at < $1
			ORDER BY zeroed_at ASC
			LIMIT 200` + tx.Dialect().ForUpdateSkipLocked()
		rows, err := tx.Query(ctx, query, graceCutoff)
		if err != nil {
			_ = tx.Rollback(ctx)
			return totalDeleted, err
		}
		targets := make([]zeroedTarget, 0, 200)
		for rows.Next() {
			var t zeroedTarget
			if rows.Scan(&t.key, &t.backend) == nil && t.key != "" {
				targets = append(targets, t)
			}
		}
		if rErr := rows.Err(); rErr != nil {
			rows.Close()
			_ = tx.Rollback(ctx)
			return totalDeleted, rErr
		}
		rows.Close()

		if len(targets) == 0 {
			_ = tx.Rollback(ctx)
			break
		}

		batchDeleted := 0
		for _, t := range targets {
			sp, spErr := tx.Begin(ctx)
			if spErr != nil {
				_ = tx.Rollback(ctx)
				return totalDeleted, spErr
			}
			if _, err := sp.Exec(ctx, `DELETE FROM blob_objects WHERE storage_key = $1 AND ref_count <= 0`, t.key); err != nil {
				_ = sp.Rollback(ctx)
				if logger != nil {
					logger.Warn("gc sweep zeroed blob delete row failed", "storage_key", t.key, "err", err)
				}
				continue
			}
			if err := deletePhysical(t.backend, t.key); err != nil {
				_ = sp.Rollback(ctx)
				if logger != nil {
					logger.Warn("gc sweep zeroed blob delete object failed, will retry", "storage_key", t.key, "backend", t.backend, "err", err)
				}
				continue
			}
			if err := sp.Commit(ctx); err != nil {
				_ = tx.Rollback(ctx)
				return totalDeleted, err
			}
			batchDeleted++
		}

		if err := tx.Commit(ctx); err != nil {
			return totalDeleted, err
		}
		totalDeleted += batchDeleted
		if len(targets) < 200 || batchDeleted == 0 {
			break
		}
	}
	return totalDeleted, nil
}

// ReconcileBlobRefCounts 核验并修正稳定期 blob_objects 的引用计数（PostgreSQL 兼容封装）。
func ReconcileBlobRefCounts(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) (int, error) {
	if pool == nil {
		return 0, nil
	}
	return ReconcileBlobRefCountsDB(ctx, dbx.WrapPG(pool), logger)
}

// ReconcileBlobRefCountsDB 核验并修正稳定期（创建与最近访问均超过 10 分钟）blob_objects 的引用计数（双库标准 SQL）。
func ReconcileBlobRefCountsDB(ctx context.Context, database dbx.DB, logger *slog.Logger) (int, error) {
	if database == nil {
		return 0, nil
	}
	now := dbx.NowUTC()
	stableCutoff := now.Add(-10 * time.Minute)

	actualRefs := make(map[string]int)
	refQueries := []string{
		`SELECT raw_blob_key FROM messages WHERE raw_blob_key IS NOT NULL AND raw_blob_key <> ''`,
		`SELECT blob_key FROM attachments WHERE blob_key <> ''`,
		`SELECT blob_key FROM upload_blobs WHERE blob_key <> ''`,
		`SELECT blob_key FROM bimi_cache WHERE blob_key IS NOT NULL AND blob_key <> ''`,
	}
	for _, q := range refQueries {
		rows, err := database.Query(ctx, q)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				actualRefs[k]++
			}
		}
		if rErr := rows.Err(); rErr != nil {
			rows.Close()
			return 0, rErr
		}
		rows.Close()
	}

	type blobRow struct {
		sha256     string
		storageKey string
		refCount   int
		zeroedAt   *time.Time
	}
	rows, err := database.Query(ctx, `
		SELECT sha256, storage_key, ref_count, zeroed_at
		FROM blob_objects
		WHERE created_at < $1 AND last_accessed_at < $1
	`, stableCutoff)
	if err != nil {
		return 0, err
	}
	mismatches := make([]struct {
		sha256    string
		actualCnt int
		zeroedAt  *time.Time
	}, 0)
	for rows.Next() {
		var r blobRow
		if rows.Scan(&r.sha256, &r.storageKey, &r.refCount, &r.zeroedAt) != nil {
			continue
		}
		actual := actualRefs[r.storageKey]
		needsFix := r.refCount != actual || (actual > 0 && r.zeroedAt != nil) || (actual <= 0 && r.zeroedAt == nil)
		if !needsFix {
			continue
		}
		var nextZeroed *time.Time
		if actual <= 0 {
			if r.zeroedAt != nil {
				nextZeroed = r.zeroedAt
			} else {
				z := now
				nextZeroed = &z
			}
		}
		mismatches = append(mismatches, struct {
			sha256    string
			actualCnt int
			zeroedAt  *time.Time
		}{sha256: r.sha256, actualCnt: actual, zeroedAt: nextZeroed})
		if len(mismatches) >= 1000 {
			break
		}
	}
	if rErr := rows.Err(); rErr != nil {
		rows.Close()
		return 0, rErr
	}
	rows.Close()

	if len(mismatches) == 0 {
		return 0, nil
	}

	tx, err := database.BeginWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	fixed := 0
	for _, m := range mismatches {
		tag, err := tx.Exec(ctx, `
			UPDATE blob_objects
			SET ref_count = $1, zeroed_at = $2
			WHERE sha256 = $3
		`, m.actualCnt, m.zeroedAt, m.sha256)
		if err != nil {
			return fixed, err
		}
		fixed += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	if fixed > 0 && logger != nil {
		logger.Info("gc reconciled blob ref_counts", "fixed", fixed)
	}
	return fixed, nil
}

// SweepOrphanBlobs walks a WalkableStore and removes any blob not in referenced that is older than minAge
// (or temp files older than tempMinAge). Pure helper so orphan cleanup is directly unit-testable.
func SweepOrphanBlobs(
	store storage.WalkableStore,
	referenced map[string]struct{},
	now time.Time,
	minAge time.Duration,
	tempMinAge time.Duration,
	logger *slog.Logger,
) (int, error) {
	orphans := make([]string, 0)
	err := store.Walk(func(key string, modTime time.Time, _ int64) error {
		base := path.Base(key)
		if strings.HasPrefix(base, ".tmp-") {
			if now.Sub(modTime) >= tempMinAge {
				orphans = append(orphans, key)
			}
			return nil
		}
		if _, ok := referenced[key]; ok {
			return nil
		}
		if now.Sub(modTime) >= minAge {
			orphans = append(orphans, key)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleteBlobsBestEffort(store, orphans, logger), nil
}

func collectBlobKeysForThreadsDB(ctx context.Context, database dbx.DB, threadIDs []uuid.UUID) []string {
	keys := make([]string, 0)
	if len(threadIDs) == 0 {
		return keys
	}
	inExpr, inArgs := uuidInClause(database.Dialect(), "thread_id", 1, threadIDs)
	if rows, err := database.Query(ctx, `
		SELECT raw_blob_key FROM messages
		WHERE `+inExpr+` AND raw_blob_key IS NOT NULL AND raw_blob_key <> ''
	`, inArgs...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
	}
	inExprM, inArgsM := uuidInClause(database.Dialect(), "m.thread_id", 1, threadIDs)
	if rows, err := database.Query(ctx, `
		SELECT a.blob_key
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE `+inExprM+` AND a.blob_key <> ''
	`, inArgsM...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

func loadReferencedBlobKeysDB(ctx context.Context, database dbx.DB) (map[string]struct{}, error) {
	ref := make(map[string]struct{})
	queries := []string{
		`SELECT raw_blob_key FROM messages WHERE raw_blob_key IS NOT NULL AND raw_blob_key <> ''`,
		`SELECT blob_key FROM attachments WHERE blob_key <> ''`,
		`SELECT blob_key FROM upload_blobs WHERE blob_key <> ''`,
		`SELECT blob_key FROM bimi_cache WHERE blob_key IS NOT NULL AND blob_key <> ''`,
		`SELECT storage_key FROM blob_objects WHERE storage_key <> ''`,
	}
	for _, q := range queries {
		rows, err := database.Query(ctx, q)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				ref[k] = struct{}{}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return ref, nil
}

func deleteBlobsBestEffort(blobs storage.Store, keys []string, logger *slog.Logger) int {
	if blobs == nil || len(keys) == 0 {
		return 0
	}
	deleted := 0
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		// 内容寻址去重 key（sha256/...）每次删除仅扣减 1 次 ref_count，不可在内存里去重跳过；
		// 仅对传统非去重 key 做单批次去重以防重复 Delete 报错。
		if !strings.HasPrefix(k, "sha256/") {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
		}
		if err := blobs.Delete(k); err != nil {
			if logger != nil {
				logger.Warn("gc delete blob failed", "blob_key", k, "err", err)
			}
			continue
		}
		deleted++
	}
	return deleted
}

func uuidInClause(dialect dbx.Dialect, col string, startIdx int, ids []uuid.UUID) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	expr, _ := dialect.InClause(col, startIdx, len(ids))
	return expr, args
}

func stringInClause(dialect dbx.Dialect, col string, startIdx int, vals []string) (string, []any) {
	args := make([]any, len(vals))
	for i, v := range vals {
		args[i] = v
	}
	expr, _ := dialect.InClause(col, startIdx, len(vals))
	return expr, args
}
