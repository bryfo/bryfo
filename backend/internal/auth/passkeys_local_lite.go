//go:build local_lite

package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

var (
	ErrPasskeyNotFound          = errors.New("passkey credential not found")
	ErrPasskeyAlreadyExists     = errors.New("passkey credential already registered")
	ErrPasskeyLastFactor        = errors.New("cannot delete the last sign-in method")
	ErrNoPasskeysRegistered     = errors.New("no passkeys registered for this account")
	ErrWebAuthnUnavailable      = errors.New("webauthn is not available in local_lite builds")
	ErrPasskeyChallengeInvalid  = fmt.Errorf("%w: invalid or expired passkey challenge", ErrInvalidCredentials)
	ErrPasskeyOwnershipMismatch = fmt.Errorf("%w: passkey does not belong to current user", ErrInvalidCredentials)
	ErrInvalidPasskeyName       = errors.New("passkey name must be 1-64 characters without control characters")
)

type PasskeyRecord struct {
	ID             uuid.UUID  `json:"id"`
	CredentialID   string     `json:"credential_id"`
	Name           string     `json:"name"`
	AAGUID         string     `json:"aaguid"`
	ProviderName   string     `json:"provider_name"`
	Transports     []string   `json:"transports"`
	BackupEligible bool       `json:"backup_eligible"`
	BackupState    bool       `json:"backup_state"`
	CloneWarning   bool       `json:"clone_warning"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

type PasskeyListResponse struct {
	RPID          string          `json:"rp_id"`
	PasskeyUserID string          `json:"passkey_user_id"`
	Passkeys      []PasskeyRecord `json:"passkeys"`
}

func EncodePasskeyUserID(userID uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString(userID[:])
}

func (*Service) ResolveWebAuthnRP() (string, string, []string) {
	return "", "", nil
}

func (*Service) IsWebAuthnAvailable() bool {
	return false
}

func (*Service) CheckPasskeyRateLimit(context.Context, string) error {
	return nil
}

func (*Service) CheckPasskeyActionRateLimit(context.Context, string, uuid.UUID, string, int, time.Duration) error {
	return nil
}

func (*Service) CountPasskeys(context.Context, uuid.UUID) (int, error) {
	return 0, nil
}

func (*Service) ListPasskeys(_ context.Context, userID uuid.UUID) (*PasskeyListResponse, error) {
	return &PasskeyListResponse{
		RPID:          "",
		PasskeyUserID: EncodePasskeyUserID(userID),
		Passkeys:      []PasskeyRecord{},
	}, nil
}

func (*Service) RenamePasskey(context.Context, uuid.UUID, uuid.UUID, string) (*PasskeyRecord, error) {
	return nil, ErrWebAuthnUnavailable
}

func (*Service) DeletePasskey(context.Context, uuid.UUID, uuid.UUID) error {
	return ErrWebAuthnUnavailable
}

func (*Service) BeginPasskeyRegistration(context.Context, uuid.UUID, bool) (string, any, error) {
	return "", nil, ErrWebAuthnUnavailable
}

func (*Service) FinishPasskeyRegistration(context.Context, uuid.UUID, string, string, []byte) (*PasskeyRecord, error) {
	return nil, ErrWebAuthnUnavailable
}

func (*Service) BeginPasskeyLogin(context.Context, string) (string, any, error) {
	return "", nil, ErrWebAuthnUnavailable
}

func (*Service) FinishPasskeyLogin(context.Context, string, []byte, string, string) (*SessionData, *User, error) {
	return nil, nil, ErrWebAuthnUnavailable
}

func (*Service) BeginPasskeyStepUp(context.Context, uuid.UUID, string) (string, any, error) {
	return "", nil, ErrWebAuthnUnavailable
}

func (*Service) FinishPasskeyStepUp(context.Context, uuid.UUID, string, string, []byte, string) (string, int, error) {
	return "", 0, ErrWebAuthnUnavailable
}
