package extras

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"bryfo/internal/dbx"
	"bryfo/internal/mail"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("not found")

type Note struct {
	ID        uuid.UUID `json:"id"`
	ThreadID  uuid.UUID `json:"thread_id"`
	Content   string    `json:"content"`
	Color     string    `json:"color"`
	IsPinned  bool      `json:"is_pinned"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Template struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Subject   string    `json:"subject"`
	BodyHTML  string    `json:"body_html"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Service struct {
	db dbx.DB
}

func NewService(db *pgxpool.Pool) *Service {
	return NewServiceWithDB(dbx.WrapPG(db))
}

func NewServiceWithDB(db dbx.DB) *Service {
	return &Service{db: db}
}

func (s *Service) ListThreadNotes(ctx context.Context, userID, threadID uuid.UUID) ([]Note, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, thread_id, content, color, is_pinned, created_at, updated_at
		FROM mail_notes
		WHERE user_id = $1 AND thread_id = $2
		ORDER BY is_pinned DESC, updated_at DESC
	`, userID, threadID)
	if err != nil {
		return nil, fmt.Errorf("extras.ListThreadNotes: %w", err)
	}
	defer rows.Close()
	out := make([]Note, 0)
	for rows.Next() {
		var n Note
		if err := rows.Scan(&n.ID, &n.ThreadID, &n.Content, &n.Color, &n.IsPinned, &n.CreatedAt, &n.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Service) CreateNote(ctx context.Context, userID, threadID uuid.UUID, content, color string, pinned bool) (*Note, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, fmt.Errorf("extras.CreateNote: content is required")
	}
	if color == "" {
		color = "default"
	}
	// 校验线程归属
	var ok bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM threads WHERE id = $1 AND user_id = $2)`, threadID, userID).Scan(&ok); err != nil || !ok {
		return nil, ErrNotFound
	}
	var n Note
	noteID := uuid.New()
	now := dbx.NowUTC()
	err := s.db.QueryRow(ctx, `
		INSERT INTO mail_notes (id, user_id, thread_id, content, color, is_pinned, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		RETURNING id, thread_id, content, color, is_pinned, created_at, updated_at
	`, noteID, userID, threadID, content, color, pinned, now).Scan(&n.ID, &n.ThreadID, &n.Content, &n.Color, &n.IsPinned, &n.CreatedAt, &n.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("extras.CreateNote: %w", err)
	}
	return &n, nil
}

func (s *Service) UpdateNote(ctx context.Context, userID, noteID uuid.UUID, content, color string, pinned bool) (*Note, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, fmt.Errorf("extras.UpdateNote: content is required")
	}
	if color == "" {
		color = "default"
	}
	var n Note
	err := s.db.QueryRow(ctx, `
		UPDATE mail_notes
		SET content = $1, color = $2, is_pinned = $3, updated_at = $6
		WHERE id = $4 AND user_id = $5
		RETURNING id, thread_id, content, color, is_pinned, created_at, updated_at
	`, content, color, pinned, noteID, userID, dbx.NowUTC()).Scan(&n.ID, &n.ThreadID, &n.Content, &n.Color, &n.IsPinned, &n.CreatedAt, &n.UpdatedAt)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("extras.UpdateNote: %w", err)
	}
	return &n, nil
}

func (s *Service) DeleteNote(ctx context.Context, userID, noteID uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM mail_notes WHERE id = $1 AND user_id = $2`, noteID, userID)
	if err != nil {
		return fmt.Errorf("extras.DeleteNote: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) ListTemplates(ctx context.Context, userID uuid.UUID) ([]Template, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, name, subject, body_html, created_at, updated_at
		FROM mail_templates
		WHERE user_id = $1
		ORDER BY updated_at DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("extras.ListTemplates: %w", err)
	}
	defer rows.Close()
	out := make([]Template, 0)
	for rows.Next() {
		var t Template
		if err := rows.Scan(&t.ID, &t.Name, &t.Subject, &t.BodyHTML, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func sanitizeTemplateSubject(raw string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(raw))
}

func (s *Service) CreateTemplate(ctx context.Context, userID uuid.UUID, name, subject, bodyHTML string) (*Template, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("extras.CreateTemplate: name is required")
	}
	cleanSubject := sanitizeTemplateSubject(subject)
	cleanHTML := mail.SanitizeEmailHTML(bodyHTML)
	var t Template
	tplID := uuid.New()
	now := dbx.NowUTC()
	err := s.db.QueryRow(ctx, `
		INSERT INTO mail_templates (id, user_id, name, subject, body_html, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		RETURNING id, name, subject, body_html, created_at, updated_at
	`, tplID, userID, name, cleanSubject, cleanHTML, now).Scan(&t.ID, &t.Name, &t.Subject, &t.BodyHTML, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("extras.CreateTemplate: %w", err)
	}
	return &t, nil
}

func (s *Service) UpdateTemplate(ctx context.Context, userID, tplID uuid.UUID, name, subject, bodyHTML string) (*Template, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("extras.UpdateTemplate: name is required")
	}
	cleanSubject := sanitizeTemplateSubject(subject)
	cleanHTML := mail.SanitizeEmailHTML(bodyHTML)
	var t Template
	err := s.db.QueryRow(ctx, `
		UPDATE mail_templates
		SET name = $1, subject = $2, body_html = $3, updated_at = $6
		WHERE id = $4 AND user_id = $5
		RETURNING id, name, subject, body_html, created_at, updated_at
	`, name, cleanSubject, cleanHTML, tplID, userID, dbx.NowUTC()).Scan(&t.ID, &t.Name, &t.Subject, &t.BodyHTML, &t.CreatedAt, &t.UpdatedAt)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("extras.UpdateTemplate: %w", err)
	}
	return &t, nil
}

func (s *Service) DeleteTemplate(ctx context.Context, userID, tplID uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM mail_templates WHERE id = $1 AND user_id = $2`, tplID, userID)
	if err != nil {
		return fmt.Errorf("extras.DeleteTemplate: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
