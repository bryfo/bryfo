package mailserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"bryfo/internal/billing"
	"bryfo/internal/mail"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// --- Mailbox Admin Listing, Claim, Assign, Patch, Delete & Client Password Reset ---

func (s *Service) ListAdminMailboxes(ctx context.Context, limit, offset int, domainID, userID *uuid.UUID, statusFilter, q string) (*Page[AdminMailbox], error) {
	limit, offset = clampPagination(limit, offset)
	if s.db == nil {
		return &Page[AdminMailbox]{Items: []AdminMailbox{}, NextOffset: nil}, nil
	}
	doc, _, _, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, err
	}
	var mc *Config
	if doc != nil {
		c := doc.Config
		mc = &c
	}
	siteExtAllowed := s.computeCapabilities(mc).ExternalClientAllowed

	searchPattern := ""
	if trimmed := strings.TrimSpace(strings.ToLower(q)); trimmed != "" {
		searchPattern = "%" + trimmed + "%"
	}

	rows, err := s.db.Query(ctx, `
		SELECT m.id, m.domain_id, m.user_id, COALESCE(u.email, ''), m.mail_account_id,
		       m.localpart, m.email, m.quota_bytes, m.status, m.send_disabled_reasons,
		       m.external_client_enabled, m.created_by, m.created_at, m.updated_at
		FROM managed_mailboxes m
		LEFT JOIN users u ON u.id = m.user_id
		WHERE ($1::uuid IS NULL OR m.domain_id = $1)
		  AND ($2::uuid IS NULL OR m.user_id = $2)
		  AND ($3 = '' OR m.status = $3)
		  AND ($4 = '' OR lower(m.email) LIKE $4)
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT $5 OFFSET $6
	`, domainID, userID, strings.TrimSpace(statusFilter), searchPattern, limit+1, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]AdminMailbox, 0)
	for rows.Next() {
		var m AdminMailbox
		var reasonsRaw []byte
		if err := rows.Scan(
			&m.ID, &m.DomainID, &m.UserID, &m.UserEmail, &m.MailAccountID,
			&m.Localpart, &m.Email, &m.QuotaBytes, &m.Status, &reasonsRaw,
			&m.ExternalClientEnabled, &m.CreatedBy, &m.CreatedAt, &m.UpdatedAt,
		); err != nil {
			return nil, err
		}
		m.SendDisabledReasons = decodeStringsJSON(reasonsRaw)
		m.ExternalClientAllowed = siteExtAllowed
		items = append(items, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var nextOffset *int
	if len(items) > limit {
		items = items[:limit]
		n := offset + limit
		nextOffset = &n
	}
	return &Page[AdminMailbox]{Items: items, NextOffset: nextOffset}, nil
}

func (s *Service) ClaimMailbox(ctx context.Context, userID uuid.UUID, idempotencyKey string, in MailboxClaim) (*OperationAccepted, error) {
	return s.reserveMailbox(ctx, reserveMailboxParams{
		ActorUserID:           userID,
		TargetUserID:          userID,
		DomainID:              in.DomainID,
		Localpart:             in.Localpart,
		DisplayName:           in.DisplayName,
		ColorHex:              in.ColorHex,
		CreatedBy:             "self_claim",
		RouteScope:            "user:mailbox:claim",
		IdempotencyKey:        idempotencyKey,
		IsAdmin:               false,
		ExternalClientEnabled: false,
	})
}

func (s *Service) AssignMailbox(ctx context.Context, adminUserID uuid.UUID, idempotencyKey string, in MailboxAssign) (*OperationAccepted, error) {
	if in.UserID == uuid.Nil {
		return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "user_id is required", map[string]any{"field": "user_id"})
	}
	extEnabled := false
	if in.ExternalClientEnabled != nil {
		extEnabled = *in.ExternalClientEnabled
	}
	return s.reserveMailbox(ctx, reserveMailboxParams{
		ActorUserID:           adminUserID,
		TargetUserID:          in.UserID,
		DomainID:              in.DomainID,
		Localpart:             in.Localpart,
		DisplayName:           in.DisplayName,
		ColorHex:              in.ColorHex,
		QuotaBytes:            in.QuotaBytes,
		ExternalClientEnabled: extEnabled,
		CreatedBy:             "admin",
		RouteScope:            "admin:mailbox:assign",
		IdempotencyKey:        idempotencyKey,
		IsAdmin:               true,
	})
}

type reserveMailboxParams struct {
	ActorUserID           uuid.UUID
	TargetUserID          uuid.UUID
	DomainID              uuid.UUID
	Localpart             string
	DisplayName           *string
	ColorHex              *string
	QuotaBytes            *int64
	ExternalClientEnabled bool
	CreatedBy             string
	RouteScope            string
	IdempotencyKey        string
	IsAdmin               bool
}

func (s *Service) reserveMailbox(ctx context.Context, p reserveMailboxParams) (*OperationAccepted, error) {
	if err := ValidateIdempotencyKey(p.IdempotencyKey); err != nil {
		return nil, err
	}
	doc, _, err := s.requireEnabledConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := ValidateLocalpart(p.Localpart); err != nil {
		return nil, err
	}
	caps := s.computeCapabilities(&doc.Config)
	if p.ExternalClientEnabled && !caps.ExternalClientAllowed {
		return nil, newDomainErr(http.StatusForbidden, "EXTERNAL_CLIENT_NOT_ALLOWED", "external IMAP/SMTP client access is not allowed by site configuration", map[string]any{"field": "external_client_enabled"})
	}

	displayName := ""
	if p.DisplayName != nil {
		displayName = strings.TrimSpace(*p.DisplayName)
		if len(displayName) > 120 {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "display_name must be 120 characters or fewer", map[string]any{"field": "display_name"})
		}
	}
	colorHex := "#6366f1"
	if p.ColorHex != nil && strings.TrimSpace(*p.ColorHex) != "" {
		c := strings.TrimSpace(*p.ColorHex)
		if !colorHexRE.MatchString(c) {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "color_hex must be a 6-digit hex color like #6366f1", map[string]any{"field": "color_hex"})
		}
		colorHex = c
	}
	if p.QuotaBytes != nil && *p.QuotaBytes <= 0 {
		return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "quota_bytes must be positive", map[string]any{"field": "quota_bytes"})
	}

	reqHash := hashCanonicalJSON(map[string]any{
		"target_user_id":          p.TargetUserID,
		"domain_id":               p.DomainID,
		"localpart":               p.Localpart,
		"display_name":            displayName,
		"color_hex":               colorHex,
		"quota_bytes":             p.QuotaBytes,
		"external_client_enabled": p.ExternalClientEnabled,
	})

	// Pre-fetch billing entitlement BEFORE opening tx so we never nest pool queries while holding a tx connection.
	var preEnt *billing.UserEntitlements
	if s.billingSvc != nil && s.billingSvc.IsEnabled() {
		e, eErr := s.billingSvc.GetEntitlements(ctx, p.TargetUserID)
		if eErr != nil {
			return nil, eErr
		}
		preEnt = e
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Shared per-user lock coordinating manual account add, OAuth add, admin assign, idempotency, and self-claim.
	var targetActive bool
	if err := tx.QueryRow(ctx, `SELECT is_active FROM users WHERE id = $1 FOR UPDATE`, p.TargetUserID).Scan(&targetActive); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "target user not found", nil)
		}
		return nil, err
	}
	if existingOp, hit, err := checkIdempotencyTx(ctx, tx, p.ActorUserID, p.RouteScope, p.IdempotencyKey, reqHash, p.IsAdmin); err != nil {
		return nil, err
	} else if hit {
		return existingOp, nil
	}
	if !targetActive {
		return nil, newDomainErr(http.StatusForbidden, "FORBIDDEN", "target user account is disabled", nil)
	}

	var domName, allocMode, minPlanID, domStatus, stalwartDomID string
	var domProviderID uuid.UUID
	var maxPerUser int
	var defaultQuota int64
	var isActive, dnsVerified bool
	var customRaw []byte
	err = tx.QueryRow(ctx, `
		SELECT provider_id, domain, allocation_mode, min_plan_id, max_mailboxes_per_user,
		       default_quota_bytes, custom_reserved_localparts, is_active, status, dns_verified, stalwart_domain_id
		FROM mailserver_domains
		WHERE id = $1
		FOR SHARE
	`, p.DomainID).Scan(
		&domProviderID, &domName, &allocMode, &minPlanID, &maxPerUser,
		&defaultQuota, &customRaw, &isActive, &domStatus, &dnsVerified, &stalwartDomID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "domain not found", nil)
	}
	if err != nil {
		return nil, err
	}
	if !isActive || domStatus != "active" || stalwartDomID == "" {
		return nil, newDomainErr(http.StatusConflict, "DOMAIN_UNAVAILABLE", "domain is inactive or not ready", nil)
	}
	if !p.IsAdmin {
		if allocMode != "self_claim" {
			return nil, newDomainErr(http.StatusConflict, "DOMAIN_UNAVAILABLE", "domain does not allow self-claim", nil)
		}
		if !dnsVerified {
			return nil, newDomainErr(http.StatusConflict, "DOMAIN_NOT_VERIFIED", "domain DNS verification is required before claiming", nil)
		}
		if IsReservedLocalpart(p.Localpart, decodeStringsJSON(customRaw)) {
			return nil, newDomainErr(http.StatusBadRequest, "MANAGED_MAILBOX_RESERVED", "requested localpart matches a reserved prefix", map[string]any{"field": "localpart"})
		}
	}

	// Billing plan rank, grace period & total site account quota checks (serialized under users FOR UPDATE).
	var existingMailAccs, pendingUnlinked int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, p.TargetUserID).Scan(&existingMailAccs); err != nil {
		return nil, err
	}
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM managed_mailboxes
		WHERE user_id = $1 AND mail_account_id IS NULL AND status IN ('provisioning', 'failed')
	`, p.TargetUserID).Scan(&pendingUnlinked); err != nil {
		return nil, err
	}
	totalUsedSlots := existingMailAccs + pendingUnlinked

	if preEnt != nil {
		if !p.IsAdmin && preEnt.InGracePeriod {
			return nil, newDomainErr(http.StatusForbidden, "GRACE_PERIOD_READ_ONLY", "subscription is in read-only grace period", nil)
		}
		if !p.IsAdmin {
			var userSort, minSort int
			uErr := tx.QueryRow(ctx, `SELECT sort_order FROM plans WHERE id = $1`, preEnt.Plan.ID).Scan(&userSort)
			mErr := tx.QueryRow(ctx, `SELECT sort_order FROM plans WHERE id = $1`, minPlanID).Scan(&minSort)
			if uErr != nil || mErr != nil || userSort < minSort {
				return nil, newDomainErr(http.StatusForbidden, "PLAN_REQUIRED", "higher plan tier is required to claim on this domain", map[string]any{"min_plan_id": minPlanID})
			}
		}
		if preEnt.Plan.MaxMailAccounts > 0 && totalUsedSlots >= preEnt.Plan.MaxMailAccounts {
			return nil, newDomainErr(http.StatusForbidden, "ACCOUNT_QUOTA_EXCEEDED", "connected mail account limit reached", map[string]any{"limit": preEnt.Plan.MaxMailAccounts})
		}
	}

	// Per-domain mailbox count check (both admin assign and self-claim enforce per-domain limit).
	var domainClaimed int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM managed_mailboxes
		WHERE user_id = $1 AND domain_id = $2 AND status IN ('provisioning', 'active', 'suspended', 'failed')
	`, p.TargetUserID, p.DomainID).Scan(&domainClaimed); err != nil {
		return nil, err
	}
	if domainClaimed >= maxPerUser {
		return nil, newDomainErr(http.StatusConflict, "MANAGED_MAILBOX_LIMIT_REACHED", "per-domain mailbox limit reached for this user", map[string]any{
			"limit":         maxPerUser,
			"claimed_count": domainClaimed,
		})
	}

	email := p.Localpart + "@" + domName
	if displayName == "" {
		displayName = email
	}
	quotaBytes := defaultQuota
	if p.QuotaBytes != nil {
		quotaBytes = *p.QuotaBytes
	}

	// Address uniqueness check across managed_mailboxes and user's mail_accounts.
	var addrTaken int
	if err := tx.QueryRow(ctx, `
		SELECT (
			(SELECT COUNT(*) FROM managed_mailboxes WHERE lower(email) = lower($1)) +
			(SELECT COUNT(*) FROM mail_accounts WHERE user_id = $2 AND lower(email) = lower($1))
		)
	`, email, p.TargetUserID).Scan(&addrTaken); err != nil {
		return nil, err
	}
	if addrTaken > 0 {
		return nil, newDomainErr(http.StatusConflict, "ADDRESS_UNAVAILABLE", "mailbox address is already in use or reserved", map[string]any{"field": "localpart"})
	}

	mbID := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO managed_mailboxes (
			id, provider_id, domain_id, user_id, localpart, email, display_name, color_hex,
			quota_bytes, status, external_client_enabled, created_by
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'provisioning',$10,$11)
	`, mbID, domProviderID, p.DomainID, p.TargetUserID, p.Localpart, email, displayName, colorHex,
		quotaBytes, p.ExternalClientEnabled, p.CreatedBy); err != nil {
		return nil, newDomainErr(http.StatusConflict, "ADDRESS_UNAVAILABLE", "mailbox address is already reserved", map[string]any{"field": "localpart"})
	}

	opID := uuid.New()
	payloadJSON, _ := json.Marshal(map[string]any{
		"stalwart_domain_id": stalwartDomID,
		"localpart":          p.Localpart,
		"email":              email,
		"display_name":       displayName,
		"color_hex":          colorHex,
		"quota_bytes":        quotaBytes,
	})
	if _, err := tx.Exec(ctx, `
		INSERT INTO mailserver_cleanup_tasks (
			id, provider_id, kind, status, actor_user_id, target_user_id, domain_id, mailbox_id,
			email, state_version, route_scope, idempotency_key, request_hash, payload
		)
		VALUES ($1,$2,'account_provision','pending',$3,$4,$5,$6,$7,1,$8,$9,$10,$11)
	`, opID, domProviderID, p.ActorUserID, p.TargetUserID, p.DomainID, mbID, email, p.RouteScope, p.IdempotencyKey, reqHash, payloadJSON); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.triggerWake()

	prefix := "/api/v1/mailserver/cleanup-tasks/"
	if p.IsAdmin {
		prefix = "/api/v1/admin/mailserver/cleanup-tasks/"
	}
	return &OperationAccepted{
		OperationID: opID,
		StatusURL:   prefix + opID.String(),
		DomainID:    &p.DomainID,
		MailboxID:   &mbID,
	}, nil
}

func (s *Service) UpdateMailbox(ctx context.Context, adminUserID, mailboxID uuid.UUID, patch MailboxPatch) (*OperationAccepted, error) {
	doc, _, err := s.requireEnabledConfig(ctx)
	if err != nil {
		return nil, err
	}
	if patch.QuotaBytes != nil && *patch.QuotaBytes <= 0 {
		return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "quota_bytes must be positive", map[string]any{"field": "quota_bytes"})
	}
	caps := s.computeCapabilities(&doc.Config)
	if patch.ExternalClientEnabled != nil && *patch.ExternalClientEnabled && !caps.ExternalClientAllowed {
		return nil, newDomainErr(http.StatusForbidden, "EXTERNAL_CLIENT_NOT_ALLOWED", "external client access is not enabled for this site", map[string]any{"field": "external_client_enabled"})
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var providerID, domID, targetUID uuid.UUID
	var mailAccID *uuid.UUID
	var stalwartAccID, extCredID, status, email string
	var quota int64
	var stateVer int64
	var extEnabled bool
	var reasonsRaw []byte
	err = tx.QueryRow(ctx, `
		SELECT provider_id, domain_id, user_id, mail_account_id, stalwart_account_id,
		       external_credential_id, status, email, quota_bytes, state_version,
		       external_client_enabled, send_disabled_reasons
		FROM managed_mailboxes
		WHERE id = $1
		FOR UPDATE
	`, mailboxID).Scan(
		&providerID, &domID, &targetUID, &mailAccID, &stalwartAccID,
		&extCredID, &status, &email, &quota, &stateVer, &extEnabled, &reasonsRaw,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "managed mailbox not found", nil)
	}
	if err != nil {
		return nil, err
	}
	if status != "active" && status != "suspended" {
		return nil, newDomainErr(http.StatusConflict, "MANAGED_MAILBOX_STATE_CONFLICT", "mailbox cannot be updated in its current state", map[string]any{"status": status})
	}

	reasons := decodeStringsJSON(reasonsRaw)
	kind := "account_update"
	nextStatus := status
	revokeExtCred := ""

	if patch.QuotaBytes != nil {
		quota = *patch.QuotaBytes
	}
	if patch.Suspended != nil {
		if *patch.Suspended {
			reasons = addReason(reasons, "admin_suspended")
			nextStatus = "suspended"
			kind = "account_suspend"
		} else {
			reasons = removeReason(reasons, "admin_suspended")
			if !boolHas(reasons, "user_disabled") {
				nextStatus = "active"
				kind = "account_restore"
			}
		}
	}
	if patch.ExternalClientEnabled != nil {
		if !*patch.ExternalClientEnabled && extEnabled && extCredID != "" {
			revokeExtCred = extCredID
			extCredID = ""
		}
		extEnabled = *patch.ExternalClientEnabled
	}

	nextVer := stateVer + 1
	reasonsJSON, _ := json.Marshal(reasons)
	if _, err := tx.Exec(ctx, `
		UPDATE managed_mailboxes
		SET quota_bytes = $1, status = $2, send_disabled_reasons = $3,
		    external_client_enabled = $4, external_credential_id = $5,
		    state_version = $6, updated_at = now()
		WHERE id = $7
	`, quota, nextStatus, reasonsJSON, extEnabled, extCredID, nextVer, mailboxID); err != nil {
		return nil, err
	}

	// Mark older unfinished update/suspend/restore ops for this mailbox superseded.
	_, _ = tx.Exec(ctx, `
		UPDATE mailserver_cleanup_tasks
		SET status = 'superseded', updated_at = now()
		WHERE mailbox_id = $1 AND kind IN ('account_update', 'account_suspend', 'account_restore')
		  AND status IN ('pending', 'retrying') AND state_version < $2
	`, mailboxID, nextVer)

	opID := uuid.New()
	payloadJSON, _ := json.Marshal(map[string]any{
		"quota_bytes":  quota,
		"disable_auth": nextStatus == "suspended",
		"disable_send": nextStatus == "suspended" || len(reasons) > 0,
	})
	if _, err := tx.Exec(ctx, `
		INSERT INTO mailserver_cleanup_tasks (
			id, provider_id, kind, status, actor_user_id, target_user_id, domain_id, mailbox_id,
			mail_account_id, stalwart_object_id, email, state_version, payload
		)
		VALUES ($1,$2,$3,'pending',$4,$5,$6,$7,$8,$9,$10,$11,$12)
	`, opID, providerID, kind, adminUserID, targetUID, domID, mailboxID, mailAccID, stalwartAccID, email, nextVer, payloadJSON); err != nil {
		return nil, err
	}

	// Persist external AppPassword revocation as its own independent durable task so later
	// quota/suspension updates can NEVER supersede credential revocation.
	if revokeExtCred != "" {
		revPayload, _ := json.Marshal(map[string]any{"credential_id": revokeExtCred})
		if _, err := tx.Exec(ctx, `
			INSERT INTO mailserver_cleanup_tasks (
				provider_id, kind, status, actor_user_id, target_user_id, domain_id, mailbox_id,
				mail_account_id, stalwart_object_id, email, payload
			)
			VALUES ($1,'credential_revoke','pending',$2,$3,$4,$5,$6,$7,$8,$9)
		`, providerID, adminUserID, targetUID, domID, mailboxID, mailAccID, stalwartAccID, email, revPayload); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	if mailAccID != nil && s.mailBridge != nil {
		if nextStatus == "suspended" {
			_ = s.mailBridge.SetManagedAccountSyncStatus(ctx, targetUID, *mailAccID, "paused", true)
		} else if status == "suspended" && nextStatus == "active" {
			_ = s.mailBridge.SetManagedAccountSyncStatus(ctx, targetUID, *mailAccID, "idle", false)
		}
	}
	s.triggerWake()

	return &OperationAccepted{
		OperationID: opID,
		StatusURL:   "/api/v1/admin/mailserver/cleanup-tasks/" + opID.String(),
		DomainID:    &domID,
		MailboxID:   &mailboxID,
	}, nil
}

func (s *Service) DeleteMailbox(ctx context.Context, actorUserID, mailboxID uuid.UUID, isAdmin bool) (*OperationAccepted, error) {
	if _, _, err := s.requireEnabledConfig(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var providerID, domID, ownerID uuid.UUID
	var mailAccID *uuid.UUID
	var stalwartAccID, status, email string
	var stateVer int64
	err = tx.QueryRow(ctx, `
		SELECT provider_id, domain_id, user_id, mail_account_id, stalwart_account_id,
		       status, email, state_version
		FROM managed_mailboxes
		WHERE id = $1
		FOR UPDATE
	`, mailboxID).Scan(&providerID, &domID, &ownerID, &mailAccID, &stalwartAccID, &status, &email, &stateVer)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "managed mailbox not found", nil)
	}
	if err != nil {
		return nil, err
	}
	if !isAdmin && ownerID != actorUserID {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "managed mailbox not found", nil)
	}

	prefix := "/api/v1/mailserver/cleanup-tasks/"
	if isAdmin {
		prefix = "/api/v1/admin/mailserver/cleanup-tasks/"
	}
	// If destruction is already in progress, return the active operation idempotently.
	if status == "deleting" {
		var existingOpID uuid.UUID
		if err := tx.QueryRow(ctx, `
			SELECT id FROM mailserver_cleanup_tasks
			WHERE mailbox_id = $1 AND kind = 'account_destroy' AND status IN ('pending', 'running', 'retrying')
			ORDER BY created_at DESC LIMIT 1
		`, mailboxID).Scan(&existingOpID); err == nil {
			return &OperationAccepted{
				OperationID: existingOpID,
				StatusURL:   prefix + existingOpID.String(),
				DomainID:    &domID,
				MailboxID:   &mailboxID,
			}, nil
		}
	}

	nextVer := stateVer + 1
	if _, err := tx.Exec(ctx, `
		UPDATE managed_mailboxes
		SET status = 'deleting', state_version = $1, updated_at = now()
		WHERE id = $2
	`, nextVer, mailboxID); err != nil {
		return nil, err
	}
	_, _ = tx.Exec(ctx, `
		UPDATE mailserver_cleanup_tasks
		SET status = 'superseded', updated_at = now()
		WHERE mailbox_id = $1 AND kind <> 'account_destroy' AND status IN ('pending', 'retrying')
	`, mailboxID)

	opID := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO mailserver_cleanup_tasks (
			id, provider_id, kind, status, actor_user_id, target_user_id, domain_id, mailbox_id,
			mail_account_id, stalwart_object_id, email, state_version
		)
		VALUES ($1,$2,'account_destroy','pending',$3,$4,$5,$6,$7,$8,$9,$10)
	`, opID, providerID, actorUserID, ownerID, domID, mailboxID, mailAccID, stalwartAccID, email, nextVer); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	// Immediately cut local mail_account read/write & IDLE stream while upstream destroys principal.
	if mailAccID != nil && s.mailBridge != nil {
		_ = s.mailBridge.DeleteManagedAccountLocal(ctx, ownerID, *mailAccID)
	}
	s.triggerWake()

	return &OperationAccepted{
		OperationID: opID,
		StatusURL:   prefix + opID.String(),
		DomainID:    &domID,
		MailboxID:   &mailboxID,
	}, nil
}

func (s *Service) ResetExternalClientPassword(ctx context.Context, userID, mailboxID uuid.UUID) (*ClientPasswordResponse, error) {
	doc, secret, err := s.requireEnabledConfig(ctx)
	if err != nil {
		return nil, err
	}
	caps := s.computeCapabilities(&doc.Config)
	if !caps.ExternalClientAllowed || doc.Config.ExternalClient == nil {
		return nil, newDomainErr(http.StatusForbidden, "EXTERNAL_CLIENT_NOT_ALLOWED", "external IMAP/SMTP clients are disabled on this instance", nil)
	}

	var providerID uuid.UUID
	var email, stalwartAccID, prevExtCredID, status string
	var extEnabled bool
	err = s.db.QueryRow(ctx, `
		SELECT provider_id, email, stalwart_account_id, external_credential_id, status, external_client_enabled
		FROM managed_mailboxes
		WHERE id = $1 AND user_id = $2
	`, mailboxID, userID).Scan(&providerID, &email, &stalwartAccID, &prevExtCredID, &status, &extEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "managed mailbox not found", nil)
	}
	if err != nil {
		return nil, err
	}
	if status != "active" || stalwartAccID == "" {
		return nil, newDomainErr(http.StatusConflict, "MANAGED_MAILBOX_STATE_CONFLICT", "mailbox must be active to issue external client password", map[string]any{"status": status})
	}
	if !extEnabled {
		return nil, newDomainErr(http.StatusForbidden, "EXTERNAL_CLIENT_NOT_ALLOWED", "external client access is not enabled for this mailbox", nil)
	}
	if providerID != doc.ProviderID {
		return nil, newDomainErr(http.StatusConflict, "MAILSERVER_PROVIDER_IN_USE", "mailbox belongs to a different mailserver provider", nil)
	}

	cli, err := s.upstreamClientForDoc(doc, secret)
	if err != nil {
		return nil, err
	}
	newCredID, newPwd, err := cli.ReplaceExternalAppPassword(ctx, stalwartAccID, prevExtCredID)
	if err != nil {
		return nil, err
	}

	if _, err := s.db.Exec(ctx, `
		UPDATE managed_mailboxes
		SET external_credential_id = $1, updated_at = now()
		WHERE id = $2 AND user_id = $3
	`, newCredID, mailboxID, userID); err != nil {
		return nil, err
	}

	return &ClientPasswordResponse{
		MailboxID: mailboxID,
		Username:  email,
		Password:  newPwd,
		IMAP:      doc.Config.ExternalClient.IMAP,
		SMTP:      doc.Config.ExternalClient.SMTP,
	}, nil
}

// --- 6th-Way User Containment, User Deletion & Plan Downgrade Hooks ---

// HandleUserStatusChanged freezes or restores all managed mailboxes owned by targetUserID.
func (s *Service) HandleUserStatusChanged(ctx context.Context, actorUserID, targetUserID uuid.UUID, isActive bool) (int, error) {
	if s.db == nil || targetUserID == uuid.Nil {
		return 0, nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	type mbRow struct {
		id, providerID, domainID uuid.UUID
		mailAccID                *uuid.UUID
		stalwartAccID, email     string
		status                   string
		stateVer                 int64
		reasons                  []string
	}
	rows, err := tx.Query(ctx, `
		SELECT id, provider_id, domain_id, mail_account_id, stalwart_account_id, email,
		       status, state_version, send_disabled_reasons
		FROM managed_mailboxes
		WHERE user_id = $1 AND status IN ('provisioning', 'active', 'suspended')
		FOR UPDATE
	`, targetUserID)
	if err != nil {
		return 0, err
	}
	var list []mbRow
	for rows.Next() {
		var r mbRow
		var raw []byte
		if err := rows.Scan(&r.id, &r.providerID, &r.domainID, &r.mailAccID, &r.stalwartAccID, &r.email, &r.status, &r.stateVer, &raw); err != nil {
			rows.Close()
			return 0, err
		}
		r.reasons = decodeStringsJSON(raw)
		list = append(list, r)
	}
	rows.Close()

	queued := 0
	for _, m := range list {
		nextReasons := m.reasons
		nextStatus := m.status
		kind := "account_update"
		provisioned := strings.TrimSpace(m.stalwartAccID) != "" && m.mailAccID != nil
		if !isActive {
			nextReasons = addReason(nextReasons, "user_disabled")
			nextStatus = "suspended"
			kind = "account_suspend"
		} else {
			nextReasons = removeReason(nextReasons, "user_disabled")
			if !boolHas(nextReasons, "admin_suspended") {
				if m.status == "suspended" && provisioned {
					nextStatus = "active"
					kind = "account_restore"
				} else if !provisioned {
					nextStatus = "provisioning"
				}
			}
		}
		if nextStatus == m.status && len(nextReasons) == len(m.reasons) {
			same := true
			for i := range nextReasons {
				if nextReasons[i] != m.reasons[i] {
					same = false
					break
				}
			}
			if same {
				continue
			}
		}
		nextVer := m.stateVer + 1
		rawReasons, _ := json.Marshal(nextReasons)
		if _, err := tx.Exec(ctx, `
			UPDATE managed_mailboxes
			SET status = $1, send_disabled_reasons = $2, state_version = $3, updated_at = now()
			WHERE id = $4
		`, nextStatus, rawReasons, nextVer, m.id); err != nil {
			return 0, err
		}
		_, _ = tx.Exec(ctx, `
			UPDATE mailserver_cleanup_tasks
			SET status = 'superseded', updated_at = now()
			WHERE mailbox_id = $1 AND kind IN ('account_update','account_suspend','account_restore')
			  AND status IN ('pending','retrying') AND state_version < $2
		`, m.id, nextVer)

		if !provisioned {
			// Still awaiting execAccountProvision, which re-reads managed_mailboxes status & send_disabled_reasons under FOR UPDATE.
			continue
		}

		payloadJSON, _ := json.Marshal(map[string]any{
			"disable_auth": nextStatus == "suspended",
			"disable_send": nextStatus == "suspended" || len(nextReasons) > 0,
		})
		if _, err := tx.Exec(ctx, `
			INSERT INTO mailserver_cleanup_tasks (
				provider_id, kind, status, actor_user_id, target_user_id, domain_id, mailbox_id,
				mail_account_id, stalwart_object_id, email, state_version, payload
			)
			VALUES ($1,$2,'pending',$3,$4,$5,$6,$7,$8,$9,$10,$11)
		`, m.providerID, kind, actorUserID, targetUserID, m.domainID, m.id, m.mailAccID, m.stalwartAccID, m.email, nextVer, payloadJSON); err != nil {
			return 0, err
		}
		queued++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	if queued > 0 {
		s.triggerWake()
	}
	return queued, nil
}

// HandleUserDeleting snapshots all managed mailboxes into durable mailserver_cleanup_tasks
// BEFORE auth.DeleteUserCascade removes the user row, guaranteeing upstream destruction across outages.
func (s *Service) HandleUserDeleting(ctx context.Context, actorUserID, targetUserID uuid.UUID) (int, error) {
	if s.db == nil || targetUserID == uuid.Nil {
		return 0, nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	type delRow struct {
		id, providerID, domainID uuid.UUID
		mailAccID                *uuid.UUID
		stalwartAccID, email     string
		stateVer                 int64
	}
	rows, err := tx.Query(ctx, `
		SELECT id, provider_id, domain_id, mail_account_id, stalwart_account_id, email, state_version
		FROM managed_mailboxes
		WHERE user_id = $1
		FOR UPDATE
	`, targetUserID)
	if err != nil {
		return 0, err
	}
	var list []delRow
	for rows.Next() {
		var r delRow
		if err := rows.Scan(&r.id, &r.providerID, &r.domainID, &r.mailAccID, &r.stalwartAccID, &r.email, &r.stateVer); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	rows.Close()

	queued := 0
	for _, m := range list {
		_, _ = tx.Exec(ctx, `
			UPDATE mailserver_cleanup_tasks
			SET status = 'superseded', updated_at = now()
			WHERE mailbox_id = $1 AND kind <> 'account_destroy' AND status IN ('pending', 'retrying')
		`, m.id)
		var alreadyQueued int
		_ = tx.QueryRow(ctx, `
			SELECT COUNT(*) FROM mailserver_cleanup_tasks
			WHERE mailbox_id = $1 AND kind = 'account_destroy' AND status IN ('pending', 'running', 'retrying')
		`, m.id).Scan(&alreadyQueued)
		if alreadyQueued > 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO mailserver_cleanup_tasks (
				provider_id, kind, status, actor_user_id, target_user_id, domain_id, mailbox_id,
				mail_account_id, stalwart_object_id, email, state_version
			)
			VALUES ($1,'account_destroy','pending',$2,$3,$4,$5,$6,$7,$8,$9)
		`, m.providerID, actorUserID, targetUserID, m.domainID, m.id, m.mailAccID, m.stalwartAccID, m.email, m.stateVer+1); err != nil {
			return 0, err
		}
		queued++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	if queued > 0 {
		s.triggerWake()
	}
	return queued, nil
}

// SyncUserPlanEntitlements applies or lifts plan_downgrade send restrictions when a user's plan changes.
// Mailboxes always remain active for inbound mail, reading, and export.
func (s *Service) SyncUserPlanEntitlements(ctx context.Context, userID uuid.UUID, newPlan billing.Plan) error {
	if s.db == nil || userID == uuid.Nil || s.billingSvc == nil || !s.billingSvc.IsEnabled() {
		return nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	planOrders := map[string]int{}
	if pRows, pErr := tx.Query(ctx, `SELECT id, sort_order FROM plans`); pErr == nil {
		for pRows.Next() {
			var pid string
			var ord int
			if pRows.Scan(&pid, &ord) == nil {
				planOrders[pid] = ord
			}
		}
		pRows.Close()
	}
	if len(planOrders) == 0 {
		planOrders = map[string]int{"free": 1, "pro": 2, "ultra": 3}
	}
	userOrder, hasUserPlan := planOrders[newPlan.ID]

	var regularAccounts int
	_ = tx.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1 AND is_managed = FALSE`, userID).Scan(&regularAccounts)
	allowedManaged := 0
	if newPlan.MaxMailAccounts > 0 {
		allowedManaged = newPlan.MaxMailAccounts - regularAccounts
		if allowedManaged < 0 {
			allowedManaged = 0
		}
	}

	type mbPlanRow struct {
		id, providerID, domainID uuid.UUID
		mailAccID                *uuid.UUID
		stalwartAccID, email     string
		minPlanID, status        string
		stateVer                 int64
		reasons                  []string
	}
	rows, err := tx.Query(ctx, `
		SELECT m.id, m.provider_id, m.domain_id, m.mail_account_id, m.stalwart_account_id,
		       m.email, d.min_plan_id, m.status, m.state_version, m.send_disabled_reasons
		FROM managed_mailboxes m
		JOIN mailserver_domains d ON d.id = m.domain_id
		WHERE m.user_id = $1 AND m.status IN ('active', 'suspended')
		ORDER BY m.created_at ASC
		FOR UPDATE OF m
	`, userID)
	if err != nil {
		return err
	}
	var list []mbPlanRow
	for rows.Next() {
		var r mbPlanRow
		var raw []byte
		if err := rows.Scan(&r.id, &r.providerID, &r.domainID, &r.mailAccID, &r.stalwartAccID, &r.email, &r.minPlanID, &r.status, &r.stateVer, &raw); err != nil {
			rows.Close()
			return err
		}
		r.reasons = decodeStringsJSON(raw)
		list = append(list, r)
	}
	rows.Close()

	changed := false
	for idx, m := range list {
		minOrder, hasMinPlan := planOrders[m.minPlanID]
		belowDomainPlan := !hasUserPlan || !hasMinPlan || userOrder < minOrder
		overSlot := newPlan.MaxMailAccounts > 0 && idx >= allowedManaged
		shouldDisable := belowDomainPlan || overSlot

		hasDowngrade := boolHas(m.reasons, "plan_downgrade")
		if shouldDisable == hasDowngrade {
			continue
		}
		nextReasons := m.reasons
		if shouldDisable {
			nextReasons = addReason(nextReasons, "plan_downgrade")
		} else {
			nextReasons = removeReason(nextReasons, "plan_downgrade")
		}
		nextVer := m.stateVer + 1
		rawReasons, _ := json.Marshal(nextReasons)
		if _, err := tx.Exec(ctx, `
			UPDATE managed_mailboxes
			SET send_disabled_reasons = $1, state_version = $2, updated_at = now()
			WHERE id = $3
		`, rawReasons, nextVer, m.id); err != nil {
			return err
		}
		payloadJSON, _ := json.Marshal(map[string]any{
			"disable_auth": m.status == "suspended",
			"disable_send": m.status == "suspended" || len(nextReasons) > 0,
		})
		if _, err := tx.Exec(ctx, `
			INSERT INTO mailserver_cleanup_tasks (
				provider_id, kind, status, target_user_id, domain_id, mailbox_id,
				mail_account_id, stalwart_object_id, email, state_version, payload
			)
			VALUES ($1,'account_update','pending',$2,$3,$4,$5,$6,$7,$8,$9)
		`, m.providerID, userID, m.domainID, m.id, m.mailAccID, m.stalwartAccID, m.email, nextVer, payloadJSON); err != nil {
			return err
		}
		changed = true
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if changed {
		s.triggerWake()
	}
	return nil
}

// --- Durable Background Operation Worker ---

func (s *Service) StartWorker(ctx context.Context) {
	if s == nil || s.db == nil {
		return
	}
	s.mu.Lock()
	if s.workerStop != nil {
		s.mu.Unlock()
		return
	}
	loopCtx, loopCancel := context.WithCancel(ctx)
	s.workerStop = loopCancel
	s.workerWG.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.workerWG.Done()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			_, _ = s.processPendingWorkerBatch(loopCtx)
			select {
			case <-loopCtx.Done():
				return
			case <-s.wakeCh:
			case <-ticker.C:
			}
		}
	}()
}

// Shutdown stops the background mailserver cleanup worker and waits for any in-flight JMAP/DB
// task iteration to finish persisting its terminal status before database pools close.
func (s *Service) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	stop := s.workerStop
	s.workerStop = nil
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	done := make(chan struct{})
	go func() {
		s.workerWG.Wait()
		close(done)
	}()
	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// CleanupQueueStats returns the current counts of pending, retrying, and failed tasks in mailserver_cleanup_tasks.
func (s *Service) CleanupQueueStats(ctx context.Context) (pending, retrying, failed int64, err error) {
	if s == nil || s.db == nil {
		return 0, 0, 0, nil
	}
	err = s.db.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE status = 'pending'),
			COUNT(*) FILTER (WHERE status = 'retrying'),
			COUNT(*) FILTER (WHERE status = 'failed')
		FROM mailserver_cleanup_tasks
	`).Scan(&pending, &retrying, &failed)
	return pending, retrying, failed, err
}

func (s *Service) processPendingWorkerBatch(loopCtx context.Context) (int, error) {
	if s.db == nil {
		return 0, nil
	}
	processed := 0
	for i := 0; i < 20; i++ {
		if loopCtx.Err() != nil {
			break
		}
		stepCtx, cancel := context.WithTimeout(context.WithoutCancel(loopCtx), 30*time.Second)
		handled, err := s.claimAndExecuteOne(stepCtx)
		cancel()
		if err != nil {
			s.logger.Warn("mailserver worker iteration error", "err", err)
			return processed, err
		}
		if !handled {
			break
		}
		processed++
	}
	return processed, nil
}

// ProcessPendingOnce claims and processes due pending/retrying tasks sequentially.
// Exported so unit and integration tests can drive state transitions deterministically.
func (s *Service) ProcessPendingOnce(ctx context.Context) (int, error) {
	if s.db == nil {
		return 0, nil
	}
	processed := 0
	for i := 0; i < 20; i++ {
		handled, err := s.claimAndExecuteOne(ctx)
		if err != nil {
			s.logger.Warn("mailserver worker iteration error", "err", err)
			return processed, err
		}
		if !handled {
			break
		}
		processed++
	}
	return processed, nil
}

type taskRecord struct {
	id               uuid.UUID
	providerID       uuid.UUID
	kind             string
	actorUserID      *uuid.UUID
	targetUserID     *uuid.UUID
	domainID         *uuid.UUID
	mailboxID        *uuid.UUID
	mailAccountID    *uuid.UUID
	stalwartObjectID string
	email            string
	stateVersion     int64
	payload          []byte
	attempts         int
}

func (s *Service) claimAndExecuteOne(ctx context.Context) (bool, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var t taskRecord
	// Recover expired running leases and serialize per-mailbox execution (skip mailboxes with an active running task).
	err = tx.QueryRow(ctx, `
		SELECT id, provider_id, kind, actor_user_id, target_user_id, domain_id, mailbox_id,
		       mail_account_id, stalwart_object_id, email, state_version, payload, attempts
		FROM mailserver_cleanup_tasks t
		WHERE (
			(t.status IN ('pending', 'retrying') AND (t.next_retry_at IS NULL OR t.next_retry_at <= now()))
			OR (t.status = 'running' AND t.lease_expires_at IS NOT NULL AND t.lease_expires_at <= now())
		)
		  AND (
			t.mailbox_id IS NULL OR NOT EXISTS (
				SELECT 1 FROM mailserver_cleanup_tasks other
				WHERE other.mailbox_id = t.mailbox_id
				  AND other.id <> t.id
				  AND other.status = 'running'
				  AND (other.lease_expires_at IS NULL OR other.lease_expires_at > now())
			)
		  )
		ORDER BY t.created_at ASC
		LIMIT 1
		FOR UPDATE SKIP LOCKED
	`).Scan(
		&t.id, &t.providerID, &t.kind, &t.actorUserID, &t.targetUserID, &t.domainID, &t.mailboxID,
		&t.mailAccountID, &t.stalwartObjectID, &t.email, &t.stateVersion, &t.payload, &t.attempts,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE mailserver_cleanup_tasks
		SET status = 'running', attempts = attempts + 1,
		    lease_expires_at = now() + interval '2 minutes', updated_at = now()
		WHERE id = $1
	`, t.id); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	t.attempts++

	execErr := s.executeTask(ctx, &t)
	if execErr == nil {
		// Guard with status = 'running' so a task marked 'superseded' is never overwritten to 'succeeded'.
		if _, uErr := s.db.Exec(ctx, `
			UPDATE mailserver_cleanup_tasks
			SET status = 'succeeded', error_code = NULL, last_error = NULL, lease_expires_at = NULL,
			    mail_account_id = COALESCE($2, mail_account_id),
			    stalwart_object_id = CASE WHEN $3 <> '' THEN $3 ELSE stalwart_object_id END,
			    updated_at = now()
			WHERE id = $1 AND status = 'running'
		`, t.id, t.mailAccountID, t.stalwartObjectID); uErr != nil {
			s.logger.Warn("mailserver task succeeded status persist failed", "task_id", t.id, "err", uErr)
		}
		return true, nil
	}

	errCode := "MAILSERVER_UPSTREAM_ERROR"
	retryable := true
	if de, ok := AsDomainError(execErr); ok {
		errCode = de.Code
		if de.Status == http.StatusConflict || de.Status == http.StatusBadRequest || de.Status == http.StatusForbidden {
			retryable = false
		}
	}

	alwaysRetry := t.kind == "account_destroy" || t.kind == "account_suspend" || t.kind == "account_restore" || t.kind == "credential_revoke" || t.kind == "orphan_reconcile"
	if retryable && (alwaysRetry || t.attempts < 5) {
		backoff := retryBackoff(t.attempts)
		if _, uErr := s.db.Exec(ctx, `
			UPDATE mailserver_cleanup_tasks
			SET status = 'retrying', error_code = $2, last_error = $3, lease_expires_at = NULL,
			    next_retry_at = now() + $4::interval, updated_at = now()
			WHERE id = $1 AND status = 'running'
		`, t.id, errCode, sanitizeTaskErr(execErr), fmt.Sprintf("%d seconds", int(backoff.Seconds()))); uErr != nil {
			s.logger.Warn("mailserver task retry status persist failed", "task_id", t.id, "err", uErr)
		}
		return true, nil
	}

	if _, uErr := s.db.Exec(ctx, `
		UPDATE mailserver_cleanup_tasks
		SET status = 'failed', error_code = $2, last_error = $3, lease_expires_at = NULL, updated_at = now()
		WHERE id = $1 AND status = 'running'
	`, t.id, errCode, sanitizeTaskErr(execErr)); uErr != nil {
		s.logger.Warn("mailserver task failed status persist failed", "task_id", t.id, "err", uErr)
	}
	s.handleTerminalTaskFailure(ctx, &t, errCode)
	return true, nil
}

func (s *Service) executeTask(ctx context.Context, t *taskRecord) error {
	doc, secret, hasSecret, err := s.loadStoredConfig(ctx)
	if err != nil {
		return err
	}
	if doc == nil || !hasSecret {
		return newDomainErr(http.StatusServiceUnavailable, "MAILSERVER_UNAVAILABLE", "mailserver config or secret unavailable", nil)
	}
	if doc.ProviderID != t.providerID {
		return newDomainErr(http.StatusConflict, "MAILSERVER_PROVIDER_IN_USE", "task provider_id does not match active mailserver provider", nil)
	}
	cli, err := s.upstreamClientForDoc(doc, secret)
	if err != nil {
		return err
	}

	switch t.kind {
	case "domain_create":
		return s.execDomainCreate(ctx, cli, doc, t)
	case "domain_delete":
		return s.execDomainDelete(ctx, cli, t)
	case "account_provision":
		return s.execAccountProvision(ctx, cli, doc, t)
	case "account_update", "account_suspend", "account_restore":
		return s.execAccountUpdate(ctx, cli, t)
	case "credential_revoke":
		var p struct {
			CredentialID string `json:"credential_id"`
		}
		_ = json.Unmarshal(t.payload, &p)
		return cli.RevokeAppPassword(ctx, t.stalwartObjectID, p.CredentialID)
	case "account_destroy":
		return s.execAccountDestroy(ctx, cli, t)
	case "orphan_reconcile":
		return cli.DeleteUserAccount(ctx, t.stalwartObjectID)
	default:
		return newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "unknown operation kind", nil)
	}
}

func (s *Service) execDomainCreate(ctx context.Context, cli UpstreamClient, doc *storedConfigDoc, t *taskRecord) error {
	var p struct {
		Domain        string `json:"domain"`
		DKIMSelector  string `json:"dkim_selector"`
		DKIMAlgorithm string `json:"dkim_algorithm"`
	}
	if err := json.Unmarshal(t.payload, &p); err != nil {
		return err
	}
	privPEM, pubBase64, err := GenerateDKIMKeyPair(p.DKIMAlgorithm)
	if err != nil {
		return err
	}
	domID, err := cli.CreateDomain(ctx, p.Domain)
	if err != nil {
		return err
	}
	dkimID, err := cli.CreateDkimSignature(ctx, domID, p.DKIMSelector, p.DKIMAlgorithm, privPEM)
	if err != nil {
		_ = cli.DeleteDomain(ctx, domID)
		return err
	}
	t.stalwartObjectID = domID

	var verifyToken string
	_ = s.db.QueryRow(ctx, `SELECT verify_token FROM mailserver_domains WHERE id = $1`, t.domainID).Scan(&verifyToken)
	records := BuildExpectedDNSRecords(DomainDNSInput{
		Domain:         p.Domain,
		PublicHostname: doc.Config.PublicHostname,
		PublicIPv4:     doc.Config.PublicIPv4,
		PublicIPv6:     doc.Config.PublicIPv6,
		DKIMSelector:   p.DKIMSelector,
		DKIMAlgorithm:  p.DKIMAlgorithm,
		DKIMPublicKey:  pubBase64,
		VerifyToken:    verifyToken,
	})
	recordsJSON, _ := json.Marshal(records)
	if _, err := s.db.Exec(ctx, `
		UPDATE mailserver_domains
		SET stalwart_domain_id = $1, dkim_stalwart_id = $2, dkim_public_key = $3,
		    last_dns_check = $4, status = 'active', updated_at = now()
		WHERE id = $5
	`, domID, dkimID, pubBase64, recordsJSON, t.domainID); err != nil {
		_ = cli.DeleteDkimSignature(ctx, dkimID)
		_ = cli.DeleteDomain(ctx, domID)
		return err
	}
	return nil
}

func (s *Service) execDomainDelete(ctx context.Context, cli UpstreamClient, t *taskRecord) error {
	var p struct {
		DKIMStalwartID string `json:"dkim_stalwart_id"`
	}
	_ = json.Unmarshal(t.payload, &p)
	// Verify no upstream principals (including non-Bryfo ones) still reference this domain before deleting DKIM.
	if t.stalwartObjectID != "" {
		hasPrincipals, err := cli.DomainHasPrincipals(ctx, t.stalwartObjectID)
		if err != nil {
			return err
		}
		if hasPrincipals {
			return newDomainErr(http.StatusConflict, "DOMAIN_IN_USE", "upstream domain still has referenced accounts", nil)
		}
	}
	if p.DKIMStalwartID != "" {
		if err := cli.DeleteDkimSignature(ctx, p.DKIMStalwartID); err != nil {
			return err
		}
	}
	if t.stalwartObjectID != "" {
		if err := cli.DeleteDomain(ctx, t.stalwartObjectID); err != nil {
			return err
		}
	}
	if t.domainID != nil {
		_, _ = s.db.Exec(ctx, `DELETE FROM mailserver_domains WHERE id = $1`, *t.domainID)
	}
	return nil
}

func (s *Service) execAccountProvision(ctx context.Context, cli UpstreamClient, doc *storedConfigDoc, t *taskRecord) error {
	if t.mailboxID == nil || t.targetUserID == nil {
		return newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "missing mailbox_id or target_user_id", nil)
	}
	var p struct {
		StalwartDomainID string `json:"stalwart_domain_id"`
		Localpart        string `json:"localpart"`
		Email            string `json:"email"`
		DisplayName      string `json:"display_name"`
		ColorHex         string `json:"color_hex"`
		QuotaBytes       int64  `json:"quota_bytes"`
	}
	if err := json.Unmarshal(t.payload, &p); err != nil {
		return err
	}

	// Check whether a previous attempt already persisted our stalwart_object_id before creating again.
	accID := strings.TrimSpace(t.stalwartObjectID)
	primaryCredID := "0"
	pwd, err := randomStrongPassword(24)
	if err != nil {
		return err
	}
	if accID == "" {
		// Refuse to claim/adopt an existing upstream principal not created by Bryfo.
		if _, exists, err := cli.FindUserAccount(ctx, p.StalwartDomainID, p.Localpart); err != nil {
			return err
		} else if exists {
			return newDomainErr(http.StatusConflict, "ADDRESS_UNAVAILABLE", "address already exists on upstream mail server", nil)
		}
		accID, primaryCredID, err = cli.CreateUserAccount(ctx, p.StalwartDomainID, p.Localpart, pwd, p.QuotaBytes)
		if err != nil {
			return err
		}
		t.stalwartObjectID = accID
		// Persist upstream ownership ID immediately so crash/retry never misclassifies our own principal.
		_, _ = s.db.Exec(ctx, `UPDATE mailserver_cleanup_tasks SET stalwart_object_id = $2, updated_at = now() WHERE id = $1`, t.id, accID)
	} else {
		// Retry after upstream creation succeeded in an earlier attempt: synchronize Stalwart's primary
		// password with the newly generated password before writing mail_accounts credentials.
		if err := cli.UpdateUserPassword(ctx, accID, pwd); err != nil {
			return err
		}
	}

	// Persist backing mail_accounts row and activate managed_mailboxes atomically,
	// re-checking users.is_active & mailbox status to close the ban-during-provisioning race.
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userActive bool
	if err := tx.QueryRow(ctx, `SELECT is_active FROM users WHERE id = $1 FOR SHARE`, *t.targetUserID).Scan(&userActive); err != nil {
		s.compensateOrphanAccount(ctx, cli, t, accID)
		return err
	}
	var curStatus string
	var reasonsRaw []byte
	if err := tx.QueryRow(ctx, `SELECT status, send_disabled_reasons FROM managed_mailboxes WHERE id = $1 FOR UPDATE`, *t.mailboxID).Scan(&curStatus, &reasonsRaw); err != nil {
		s.compensateOrphanAccount(ctx, cli, t, accID)
		return err
	}
	if curStatus == "deleting" {
		s.compensateOrphanAccount(ctx, cli, t, accID)
		return nil
	}
	if curStatus != "provisioning" && curStatus != "suspended" {
		return nil
	}
	reasons := decodeStringsJSON(reasonsRaw)
	finalStatus := "active"
	if !userActive || curStatus == "suspended" || boolHas(reasons, "user_disabled") || boolHas(reasons, "admin_suspended") {
		finalStatus = "suspended"
		if !userActive {
			reasons = addReason(reasons, "user_disabled")
		}
		_ = cli.UpdateUserPermissions(ctx, accID, true, true)
	}

	var createdAcc *mail.Account
	if s.mailBridge != nil {
		createdAcc, err = s.mailBridge.CreateManagedAccountTx(ctx, tx, mail.ManagedAccountCreateInput{
			UserID:       *t.targetUserID,
			Email:        p.Email,
			DisplayName:  p.DisplayName,
			ColorHex:     p.ColorHex,
			IMAPHost:     doc.Config.InternalIMAP.Host,
			IMAPPort:     doc.Config.InternalIMAP.Port,
			IMAPSecurity: doc.Config.InternalIMAP.Security,
			SMTPHost:     doc.Config.InternalSMTP.Host,
			SMTPPort:     doc.Config.InternalSMTP.Port,
			SMTPSecurity: doc.Config.InternalSMTP.Security,
			Username:     p.Email,
			Password:     pwd,
		})
		if err != nil {
			s.compensateOrphanAccount(ctx, cli, t, accID)
			return err
		}
		t.mailAccountID = &createdAcc.ID
	}

	reasonsJSON, _ := json.Marshal(reasons)
	if _, err := tx.Exec(ctx, `
		UPDATE managed_mailboxes
		SET stalwart_account_id = $1, primary_credential_id = $2,
		    mail_account_id = $3, status = $4, send_disabled_reasons = $5, updated_at = now()
		WHERE id = $6
	`, accID, primaryCredID, t.mailAccountID, finalStatus, reasonsJSON, *t.mailboxID); err != nil {
		s.compensateOrphanAccount(ctx, cli, t, accID)
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		// On ambiguous commit error, verify DB state before ever deleting upstream account.
		var committedAccID string
		if s.db.QueryRow(ctx, `SELECT stalwart_account_id FROM managed_mailboxes WHERE id = $1`, *t.mailboxID).Scan(&committedAccID) == nil && committedAccID == accID {
			return nil
		}
		return err
	}

	if createdAcc != nil && finalStatus == "active" && s.mailBridge != nil {
		s.mailBridge.NotifyManagedAccountReady(ctx, *createdAcc)
	}
	return nil
}

func (s *Service) compensateOrphanAccount(ctx context.Context, cli UpstreamClient, t *taskRecord, stalwartAccID string) {
	if stalwartAccID == "" {
		return
	}
	if err := cli.DeleteUserAccount(ctx, stalwartAccID); err != nil {
		// Enqueue durable orphan_reconcile so a transient outage never leaks an upstream mailbox.
		_, _ = s.db.Exec(ctx, `
			INSERT INTO mailserver_cleanup_tasks (
				provider_id, kind, status, actor_user_id, target_user_id, domain_id, mailbox_id,
				stalwart_object_id, email
			)
			VALUES ($1,'orphan_reconcile','retrying',$2,$3,$4,$5,$6,$7)
		`, t.providerID, t.actorUserID, t.targetUserID, t.domainID, t.mailboxID, stalwartAccID, t.email)
	}
}

func (s *Service) execAccountUpdate(ctx context.Context, cli UpstreamClient, t *taskRecord) error {
	if t.mailboxID != nil && t.stateVersion > 0 {
		var latestVer int64
		if err := s.db.QueryRow(ctx, `SELECT state_version FROM managed_mailboxes WHERE id = $1`, *t.mailboxID).Scan(&latestVer); err == nil && latestVer > t.stateVersion {
			_, _ = s.db.Exec(ctx, `UPDATE mailserver_cleanup_tasks SET status = 'superseded', updated_at = now() WHERE id = $1`, t.id)
			return nil
		}
	}
	if t.stalwartObjectID == "" && t.mailboxID != nil {
		_ = s.db.QueryRow(ctx, `SELECT stalwart_account_id FROM managed_mailboxes WHERE id = $1`, *t.mailboxID).Scan(&t.stalwartObjectID)
	}
	if t.stalwartObjectID == "" {
		return nil
	}
	var p struct {
		QuotaBytes  *int64 `json:"quota_bytes"`
		DisableAuth bool   `json:"disable_auth"`
		DisableSend bool   `json:"disable_send"`
	}
	_ = json.Unmarshal(t.payload, &p)
	if p.QuotaBytes != nil && *p.QuotaBytes > 0 {
		if err := cli.UpdateUserQuota(ctx, t.stalwartObjectID, *p.QuotaBytes); err != nil {
			return err
		}
	}
	if err := cli.UpdateUserPermissions(ctx, t.stalwartObjectID, p.DisableAuth, p.DisableSend); err != nil {
		return err
	}
	return nil
}

func (s *Service) execAccountDestroy(ctx context.Context, cli UpstreamClient, t *taskRecord) error {
	if t.stalwartObjectID == "" && t.mailboxID != nil {
		_ = s.db.QueryRow(ctx, `SELECT stalwart_account_id FROM managed_mailboxes WHERE id = $1`, *t.mailboxID).Scan(&t.stalwartObjectID)
	}
	if t.stalwartObjectID != "" {
		if err := cli.DeleteUserAccount(ctx, t.stalwartObjectID); err != nil {
			return err
		}
	}
	if t.mailboxID != nil {
		_, _ = s.db.Exec(ctx, `DELETE FROM managed_mailboxes WHERE id = $1`, *t.mailboxID)
	}
	return nil
}

func (s *Service) handleTerminalTaskFailure(ctx context.Context, t *taskRecord, errCode string) {
	switch t.kind {
	case "domain_create":
		if t.domainID != nil {
			if errCode == "DOMAIN_UNAVAILABLE" {
				_, _ = s.db.Exec(ctx, `DELETE FROM mailserver_domains WHERE id = $1 AND status = 'provisioning'`, *t.domainID)
			} else {
				_, _ = s.db.Exec(ctx, `UPDATE mailserver_domains SET status = 'failed', is_active = FALSE, updated_at = now() WHERE id = $1`, *t.domainID)
			}
		}
	case "domain_delete":
		if t.domainID != nil {
			_, _ = s.db.Exec(ctx, `UPDATE mailserver_domains SET status = 'active', updated_at = now() WHERE id = $1 AND status = 'deleting'`, *t.domainID)
		}
	case "account_provision":
		if t.mailboxID != nil {
			if errCode == "ADDRESS_UNAVAILABLE" {
				// Proven upstream conflict before creation — safely release local reservation.
				_, _ = s.db.Exec(ctx, `DELETE FROM managed_mailboxes WHERE id = $1 AND status = 'provisioning'`, *t.mailboxID)
			} else {
				// Keep reservation in failed state when upstream ownership is uncertain.
				_, _ = s.db.Exec(ctx, `UPDATE managed_mailboxes SET status = 'failed', updated_at = now() WHERE id = $1 AND status = 'provisioning'`, *t.mailboxID)
			}
		}
	}
}

func retryBackoff(attempt int) time.Duration {
	switch {
	case attempt <= 1:
		return 5 * time.Second
	case attempt == 2:
		return 15 * time.Second
	case attempt == 3:
		return 60 * time.Second
	case attempt == 4:
		return 300 * time.Second
	default:
		return 900 * time.Second
	}
}

func sanitizeTaskErr(err error) string {
	if err == nil {
		return ""
	}
	if de, ok := AsDomainError(err); ok {
		return de.Code + ": " + de.Message
	}
	msg := err.Error()
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}
