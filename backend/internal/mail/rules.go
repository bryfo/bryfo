package mail

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

type RuleCondition struct {
	Field    string `json:"field"`    // from | to | subject | body | has_attachment | folder_role
	Operator string `json:"operator"` // contains | not_contains | equals | starts_with | ends_with | regex | is_true | is_false
	Value    string `json:"value"`
}

type RuleAction struct {
	Type  string `json:"type"`            // archive | mark_read | add_label | move_trash | skip_ai
	Value string `json:"value,omitempty"` // label name or UUID for add_label
}

type MailRule struct {
	ID         uuid.UUID       `json:"id"`
	UserID     uuid.UUID       `json:"user_id"`
	Name       string          `json:"name"`
	Priority   int             `json:"priority"`
	Enabled    bool            `json:"enabled"`
	MatchMode  string          `json:"match_mode"` // all | any
	Conditions []RuleCondition `json:"conditions"`
	Actions    []RuleAction    `json:"actions"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

type MailRuleInput struct {
	Name       string          `json:"name"`
	Priority   *int            `json:"priority,omitempty"`
	Enabled    *bool           `json:"enabled,omitempty"`
	MatchMode  string          `json:"match_mode"`
	Conditions []RuleCondition `json:"conditions"`
	Actions    []RuleAction    `json:"actions"`
}

type RuleEvalInput struct {
	FromEmail     string
	FromName      string
	ToEmails      []string
	Subject       string
	BodyText      string
	FolderRole    string
	HasAttachment bool
}

type RuleEvalResult struct {
	MatchedRuleIDs []uuid.UUID
	Archive        bool
	MarkRead       bool
	MoveTrash      bool
	SkipAI         bool
	AddLabels      []string
}

var (
	validRuleFields = map[string]bool{
		"from": true, "to": true, "subject": true, "body": true,
		"has_attachment": true, "folder_role": true,
	}
	validRuleOperators = map[string]bool{
		"contains": true, "not_contains": true, "equals": true,
		"starts_with": true, "ends_with": true, "regex": true,
		"is_true": true, "is_false": true,
	}
	validRuleActions = map[string]bool{
		"archive": true, "mark_read": true, "add_label": true,
		"move_trash": true, "skip_ai": true,
	}
)

func ValidateMailRuleInput(in *MailRuleInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return fmt.Errorf("rule name is required")
	}
	if in.MatchMode == "" {
		in.MatchMode = "all"
	}
	in.MatchMode = strings.ToLower(strings.TrimSpace(in.MatchMode))
	if in.MatchMode != "all" && in.MatchMode != "any" {
		return fmt.Errorf("match_mode must be 'all' or 'any'")
	}
	if len(in.Conditions) == 0 {
		return fmt.Errorf("at least one condition is required")
	}
	for i := range in.Conditions {
		c := &in.Conditions[i]
		c.Field = strings.ToLower(strings.TrimSpace(c.Field))
		c.Operator = strings.ToLower(strings.TrimSpace(c.Operator))
		c.Value = strings.TrimSpace(c.Value)
		if !validRuleFields[c.Field] {
			return fmt.Errorf("unsupported condition field %q", c.Field)
		}
		if c.Field == "has_attachment" && c.Operator == "" {
			c.Operator = "is_true"
		}
		if !validRuleOperators[c.Operator] {
			return fmt.Errorf("unsupported condition operator %q", c.Operator)
		}
		if c.Operator == "regex" {
			if c.Value == "" {
				return fmt.Errorf("regex condition value is required")
			}
			if _, err := regexp.Compile(c.Value); err != nil {
				return fmt.Errorf("invalid regex %q: %w", c.Value, err)
			}
		} else if c.Field != "has_attachment" && c.Operator != "is_true" && c.Operator != "is_false" && c.Value == "" {
			return fmt.Errorf("condition value is required for field %q", c.Field)
		}
	}
	if len(in.Actions) == 0 {
		return fmt.Errorf("at least one action is required")
	}
	for i := range in.Actions {
		a := &in.Actions[i]
		a.Type = strings.ToLower(strings.TrimSpace(a.Type))
		a.Value = strings.TrimSpace(a.Value)
		if !validRuleActions[a.Type] {
			return fmt.Errorf("unsupported action type %q", a.Type)
		}
		if a.Type == "add_label" && a.Value == "" {
			return fmt.Errorf("add_label action requires label value")
		}
	}
	return nil
}

// EvaluateRules evaluates enabled rules ordered by Priority ASC, CreatedAt ASC.
func EvaluateRules(rules []MailRule, input RuleEvalInput) RuleEvalResult {
	sorted := make([]MailRule, 0, len(rules))
	for _, r := range rules {
		if r.Enabled {
			sorted = append(sorted, r)
		}
	}
	slices.SortFunc(sorted, func(a, b MailRule) int {
		if a.Priority != b.Priority {
			if a.Priority < b.Priority {
				return -1
			}
			return 1
		}
		if a.CreatedAt.Before(b.CreatedAt) {
			return -1
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return 1
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})

	var res RuleEvalResult
	labelSeen := make(map[string]struct{})
	for _, rule := range sorted {
		if !matchesRule(rule, input) {
			continue
		}
		res.MatchedRuleIDs = append(res.MatchedRuleIDs, rule.ID)
		for _, act := range rule.Actions {
			switch act.Type {
			case "archive":
				res.Archive = true
			case "mark_read":
				res.MarkRead = true
			case "move_trash":
				res.MoveTrash = true
			case "skip_ai":
				res.SkipAI = true
			case "add_label":
				val := strings.TrimSpace(act.Value)
				if val != "" {
					key := strings.ToLower(val)
					if _, ok := labelSeen[key]; !ok {
						labelSeen[key] = struct{}{}
						res.AddLabels = append(res.AddLabels, val)
					}
				}
			}
		}
	}
	return res
}

func matchesRule(rule MailRule, input RuleEvalInput) bool {
	if len(rule.Conditions) == 0 {
		return false
	}
	matchAll := rule.MatchMode != "any"
	for _, cond := range rule.Conditions {
		ok := evalCondition(cond, input)
		if matchAll && !ok {
			return false
		}
		if !matchAll && ok {
			return true
		}
	}
	return matchAll
}

func evalCondition(cond RuleCondition, input RuleEvalInput) bool {
	if cond.Field == "has_attachment" {
		switch cond.Operator {
		case "is_false":
			return !input.HasAttachment
		case "equals":
			want := strings.EqualFold(cond.Value, "true") || cond.Value == "1"
			return input.HasAttachment == want
		default:
			return input.HasAttachment
		}
	}

	var candidates []string
	switch cond.Field {
	case "from":
		candidates = []string{strings.TrimSpace(input.FromEmail), strings.TrimSpace(input.FromName), strings.TrimSpace(input.FromName + " <" + input.FromEmail + ">")}
	case "to":
		candidates = input.ToEmails
	case "subject":
		candidates = []string{input.Subject}
	case "body":
		candidates = []string{input.BodyText}
	case "folder_role":
		candidates = []string{input.FolderRole}
	default:
		return false
	}

	switch cond.Operator {
	case "not_contains":
		needle := strings.ToLower(cond.Value)
		for _, c := range candidates {
			if strings.Contains(strings.ToLower(c), needle) {
				return false
			}
		}
		return true
	case "contains":
		needle := strings.ToLower(cond.Value)
		for _, c := range candidates {
			if strings.Contains(strings.ToLower(c), needle) {
				return true
			}
		}
		return false
	case "equals":
		for _, c := range candidates {
			if strings.EqualFold(strings.TrimSpace(c), cond.Value) {
				return true
			}
		}
		return false
	case "starts_with":
		prefix := strings.ToLower(cond.Value)
		for _, c := range candidates {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c)), prefix) {
				return true
			}
		}
		return false
	case "ends_with":
		suffix := strings.ToLower(cond.Value)
		for _, c := range candidates {
			if strings.HasSuffix(strings.ToLower(strings.TrimSpace(c)), suffix) {
				return true
			}
		}
		return false
	case "regex":
		re, err := regexp.Compile("(?i)" + cond.Value)
		if err != nil {
			return false
		}
		for _, c := range candidates {
			if re.MatchString(c) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func (s *Service) ListMailRules(ctx context.Context, userID uuid.UUID) ([]MailRule, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, user_id, name, priority, enabled, match_mode, conditions, actions, created_at, updated_at
		FROM mail_rules
		WHERE user_id = $1
		ORDER BY priority ASC, created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ListMailRules: %w", err)
	}
	defer rows.Close()

	out := make([]MailRule, 0)
	for rows.Next() {
		var r MailRule
		var condRaw, actRaw []byte
		if err := rows.Scan(
			&r.ID, &r.UserID, &r.Name, &r.Priority, &r.Enabled, &r.MatchMode,
			&condRaw, &actRaw, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(condRaw, &r.Conditions)
		_ = json.Unmarshal(actRaw, &r.Actions)
		if r.Conditions == nil {
			r.Conditions = []RuleCondition{}
		}
		if r.Actions == nil {
			r.Actions = []RuleAction{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) CreateMailRule(ctx context.Context, userID uuid.UUID, in MailRuleInput) (*MailRule, error) {
	if err := ValidateMailRuleInput(&in); err != nil {
		return nil, err
	}
	priority := 100
	if in.Priority != nil {
		priority = *in.Priority
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	condJSON, _ := json.Marshal(in.Conditions)
	actJSON, _ := json.Marshal(in.Actions)

	var r MailRule
	var condRaw, actRaw json.RawMessage
	now := dbx.NowUTC()
	err := s.db.QueryRow(ctx, `
		INSERT INTO mail_rules (id, user_id, name, priority, enabled, match_mode, conditions, actions, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
		RETURNING id, user_id, name, priority, enabled, match_mode, conditions, actions, created_at, updated_at
	`, uuid.New(), userID, in.Name, priority, enabled, in.MatchMode, json.RawMessage(condJSON), json.RawMessage(actJSON), now).Scan(
		&r.ID, &r.UserID, &r.Name, &r.Priority, &r.Enabled, &r.MatchMode,
		&condRaw, &actRaw, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("mail.CreateMailRule: %w", err)
	}
	_ = json.Unmarshal(condRaw, &r.Conditions)
	_ = json.Unmarshal(actRaw, &r.Actions)
	return &r, nil
}

func (s *Service) UpdateMailRule(ctx context.Context, userID, ruleID uuid.UUID, in MailRuleInput) (*MailRule, error) {
	var existing MailRule
	var condRaw, actRaw []byte
	err := s.db.QueryRow(ctx, `
		SELECT id, user_id, name, priority, enabled, match_mode, conditions, actions, created_at, updated_at
		FROM mail_rules
		WHERE id = $1 AND user_id = $2
	`, ruleID, userID).Scan(
		&existing.ID, &existing.UserID, &existing.Name, &existing.Priority, &existing.Enabled,
		&existing.MatchMode, &condRaw, &actRaw, &existing.CreatedAt, &existing.UpdatedAt,
	)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.UpdateMailRule: fetch: %w", err)
	}
	_ = json.Unmarshal(condRaw, &existing.Conditions)
	_ = json.Unmarshal(actRaw, &existing.Actions)

	merged := MailRuleInput{
		Name:       existing.Name,
		Priority:   &existing.Priority,
		Enabled:    &existing.Enabled,
		MatchMode:  existing.MatchMode,
		Conditions: existing.Conditions,
		Actions:    existing.Actions,
	}
	if strings.TrimSpace(in.Name) != "" {
		merged.Name = in.Name
	}
	if in.Priority != nil {
		merged.Priority = in.Priority
	}
	if in.Enabled != nil {
		merged.Enabled = in.Enabled
	}
	if strings.TrimSpace(in.MatchMode) != "" {
		merged.MatchMode = in.MatchMode
	}
	if in.Conditions != nil {
		merged.Conditions = in.Conditions
	}
	if in.Actions != nil {
		merged.Actions = in.Actions
	}
	if err := ValidateMailRuleInput(&merged); err != nil {
		return nil, err
	}

	newCondJSON, _ := json.Marshal(merged.Conditions)
	newActJSON, _ := json.Marshal(merged.Actions)

	var updated MailRule
	var uCondRaw, uActRaw json.RawMessage
	err = s.db.QueryRow(ctx, `
		UPDATE mail_rules
		SET name = $1, priority = $2, enabled = $3, match_mode = $4,
		    conditions = $5, actions = $6, updated_at = $7
		WHERE id = $8 AND user_id = $9
		RETURNING id, user_id, name, priority, enabled, match_mode, conditions, actions, created_at, updated_at
	`, merged.Name, *merged.Priority, *merged.Enabled, merged.MatchMode, json.RawMessage(newCondJSON), json.RawMessage(newActJSON), dbx.NowUTC(), ruleID, userID).Scan(
		&updated.ID, &updated.UserID, &updated.Name, &updated.Priority, &updated.Enabled,
		&updated.MatchMode, &uCondRaw, &uActRaw, &updated.CreatedAt, &updated.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("mail.UpdateMailRule: %w", err)
	}
	_ = json.Unmarshal(uCondRaw, &updated.Conditions)
	_ = json.Unmarshal(uActRaw, &updated.Actions)
	return &updated, nil
}

func (s *Service) DeleteMailRule(ctx context.Context, userID, ruleID uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM mail_rules WHERE id = $1 AND user_id = $2`, ruleID, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteMailRule: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// applyRulesToIngestedMessage evaluates user mail rules on a newly ingested incoming message
// and executes resulting actions (mark_read, add_label, move_trash, archive, skip_ai).
func (s *Service) applyRulesToIngestedMessage(
	ctx context.Context,
	userID, threadID uuid.UUID,
	folderRole string,
	parsed *ParsedEmail,
) RuleEvalResult {
	if folderRole == "drafts" || folderRole == "sent" || folderRole == "trash" {
		return RuleEvalResult{}
	}
	rules, err := s.ListMailRules(ctx, userID)
	if err != nil || len(rules) == 0 {
		return RuleEvalResult{}
	}

	toEmails := make([]string, 0, len(parsed.To)+len(parsed.Cc))
	for _, a := range parsed.To {
		if a.Email != "" {
			toEmails = append(toEmails, a.Email)
		}
	}
	for _, a := range parsed.Cc {
		if a.Email != "" {
			toEmails = append(toEmails, a.Email)
		}
	}
	hasAtt := false
	for _, att := range parsed.Attachments {
		if !att.IsInline {
			hasAtt = true
			break
		}
	}

	res := EvaluateRules(rules, RuleEvalInput{
		FromEmail:     parsed.From.Email,
		FromName:      parsed.From.Name,
		ToEmails:      toEmails,
		Subject:       parsed.Subject,
		BodyText:      parsed.BodyText,
		FolderRole:    folderRole,
		HasAttachment: hasAtt,
	})
	if len(res.MatchedRuleIDs) == 0 {
		return res
	}

	if res.MarkRead {
		_ = s.BatchUpdateThreads(ctx, userID, []uuid.UUID{threadID}, "mark_read")
	}
	for _, labelRef := range res.AddLabels {
		labelID := s.resolveOrCreateLabelForRule(ctx, userID, labelRef)
		if labelID != uuid.Nil {
			_ = s.SetThreadLabel(ctx, userID, threadID, labelID, true)
		}
	}
	if res.MoveTrash {
		_ = s.BatchUpdateThreads(ctx, userID, []uuid.UUID{threadID}, "trash")
	} else if res.Archive {
		_ = s.BatchUpdateThreads(ctx, userID, []uuid.UUID{threadID}, "archive")
	}
	return res
}

func (s *Service) resolveOrCreateLabelForRule(ctx context.Context, userID uuid.UUID, ref string) uuid.UUID {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return uuid.Nil
	}
	if parsedID, err := uuid.Parse(ref); err == nil {
		var exists bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM labels WHERE id = $1 AND user_id = $2)`, parsedID, userID).Scan(&exists); err == nil && exists {
			return parsedID
		}
	}
	var existingID uuid.UUID
	if err := s.db.QueryRow(ctx, `SELECT id FROM labels WHERE user_id = $1 AND LOWER(name) = LOWER($2) LIMIT 1`, userID, ref).Scan(&existingID); err == nil {
		return existingID
	}
	created, err := s.CreateLabel(ctx, userID, ref, "#6366f1")
	if err != nil {
		return uuid.Nil
	}
	return created.ID
}
