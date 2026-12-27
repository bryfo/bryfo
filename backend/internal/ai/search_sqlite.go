package ai

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

type sqliteSearchStore struct {
	db dbx.DB
}

func formatFTS5TrigramQuery(terms []string) (string, bool) {
	if len(terms) == 0 {
		return "", false
	}
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		t = strings.TrimSpace(t)
		if utf8.RuneCountInString(t) < 3 {
			// SQLite FTS5 trigram tokenizer only indexes >= 3-char tokens;
			// caller falls back to portable LIKE for short CJK/Latin terms.
			return "", false
		}
		escaped := strings.ReplaceAll(t, `"`, `""`)
		quoted = append(quoted, `"`+escaped+`"`)
	}
	return strings.Join(quoted, " "), true
}

func appendAccountInClause(conds []string, args []any, col string, accounts []uuid.UUID, d dbx.Dialect) ([]string, []any) {
	if len(accounts) == 0 {
		return conds, args
	}
	clause, nextIdx := d.InClause(col, len(args)+1, len(accounts))
	_ = nextIdx
	conds = append(conds, clause)
	for _, acc := range accounts {
		args = append(args, acc)
	}
	return conds, args
}

func (s *sqliteSearchStore) KeywordSearch(ctx context.Context, userID uuid.UUID, query string, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, error) {
	if limit <= 0 {
		limit = 25
	}
	terms := strings.Fields(query)
	if len(terms) > 8 {
		terms = terms[:8]
	}
	if len(terms) == 0 {
		terms = []string{query}
	}

	d := s.db.Dialect()

	// Fast path: FTS5 trigram index when every search term has >= 3 runes.
	if ftsQuery, ok := formatFTS5TrigramQuery(terms); ok {
		conds := []string{"messages_fts MATCH $1", "m.user_id = $2", "m.is_draft = FALSE"}
		args := []any{ftsQuery, userID}
		conds, args = appendAccountInClause(conds, args, "m.account_id", allowedAccounts, d)
		args = append(args, limit)
		ftsSQL := fmt.Sprintf(`
			SELECT m.thread_id, m.id, m.account_id, a.email, m.subject, m.from_name, m.from_email, m.snippet, m.sent_at
			FROM messages_fts
			JOIN messages m ON m.id = messages_fts.message_id
			JOIN mail_accounts a ON a.id = m.account_id
			WHERE %s
			ORDER BY bm25(messages_fts) ASC, m.sent_at DESC
			LIMIT $%d
		`, strings.Join(conds, " AND "), len(args))
		if rows, err := s.db.Query(ctx, ftsSQL, args...); err == nil {
			hits, scanErr := scanSearchHits(rows)
			if scanErr == nil && len(hits) > 0 {
				return hits, nil
			}
		}
	}

	// Fallback path: case-insensitive LIKE for 1-2 char terms (e.g. "发票", "AI") or special punctuation.
	conds := []string{"m.user_id = $1", "m.is_draft = FALSE"}
	args := []any{userID}
	conds, args = appendAccountInClause(conds, args, "m.account_id", allowedAccounts, d)
	for _, term := range terms {
		conds = append(conds, d.ILike("m.search_text", len(args)+1))
		args = append(args, "%"+escapeLikePattern(term)+"%")
	}
	args = append(args, limit)
	likeSQL := fmt.Sprintf(`
		SELECT m.thread_id, m.id, m.account_id, a.email, m.subject, m.from_name, m.from_email, m.snippet, m.sent_at
		FROM messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE %s
		ORDER BY m.sent_at DESC
		LIMIT $%d
	`, strings.Join(conds, " AND "), len(args))
	rows, err := s.db.Query(ctx, likeSQL, args...)
	if err != nil {
		return nil, err
	}
	return scanSearchHits(rows)
}

func (s *sqliteSearchStore) KeywordFallbackSearch(ctx context.Context, userID uuid.UUID, query string, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, bool, error) {
	terms := splitSearchTermsLoose(query)
	trimmed := strings.TrimSpace(query)
	if len(terms) == 0 || (len(terms) == 1 && terms[0] == trimmed) {
		return nil, false, nil
	}
	if limit <= 0 {
		limit = 25
	}

	d := s.db.Dialect()
	conds := []string{"m.user_id = $1", "m.is_draft = FALSE"}
	args := []any{userID}
	conds, args = appendAccountInClause(conds, args, "m.account_id", allowedAccounts, d)

	orConds := make([]string, 0, len(terms))
	scoreExprs := make([]string, 0, len(terms))
	for _, term := range terms {
		idx := len(args) + 1
		pred := d.ILike("m.search_text", idx)
		orConds = append(orConds, pred)
		scoreExprs = append(scoreExprs, fmt.Sprintf("CASE WHEN %s THEN 1 ELSE 0 END", pred))
		args = append(args, "%"+escapeLikePattern(term)+"%")
	}
	conds = append(conds, "("+strings.Join(orConds, " OR ")+")")
	args = append(args, limit)

	looseSQL := fmt.Sprintf(`
		SELECT m.thread_id, m.id, m.account_id, a.email, m.subject, m.from_name, m.from_email, m.snippet, m.sent_at
		FROM messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE %s
		ORDER BY (%s) DESC, m.sent_at DESC
		LIMIT $%d
	`, strings.Join(conds, " AND "), strings.Join(scoreExprs, " + "), len(args))

	rows, err := s.db.Query(ctx, looseSQL, args...)
	if err != nil {
		return nil, true, err
	}
	hits, err := scanSearchHits(rows)
	return hits, true, err
}

func (s *sqliteSearchStore) VectorSearch(ctx context.Context, userID uuid.UUID, modelID, dim int, queryVec []float32, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, error) {
	if len(queryVec) == 0 || (dim > 0 && len(queryVec) != dim) {
		return nil, nil
	}
	qNorm := vectorL2Norm(queryVec)
	if qNorm == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 25
	}

	d := s.db.Dialect()
	conds := []string{"e.user_id = $1", "e.model_id = $2"}
	args := []any{userID, modelID}
	conds, args = appendAccountInClause(conds, args, "e.account_id", allowedAccounts, d)

	vecSQL := fmt.Sprintf(`
		SELECT m.thread_id, m.id, m.account_id, a.email, m.subject, m.from_name, m.from_email, e.chunk_text, m.sent_at, e.embedding
		FROM message_embeddings e
		JOIN messages m ON m.id = e.message_id
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE %s
	`, strings.Join(conds, " AND "))

	rows, err := s.db.Query(ctx, vecSQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type scoredHit struct {
		hit SearchHit
		sim float64
	}
	scored := make([]scoredHit, 0, limit*2)
	for rows.Next() {
		var h SearchHit
		var blob []byte
		if err := rows.Scan(&h.ThreadID, &h.MessageID, &h.AccountID, &h.AccountEmail, &h.Subject, &h.FromName, &h.FromEmail, &h.Snippet, &h.SentAt, &blob); err != nil {
			continue
		}
		sim, ok := CosineSimilarityFloat16Blob(queryVec, qNorm, blob)
		if !ok {
			continue
		}
		scored = append(scored, scoredHit{hit: h, sim: sim})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	slices.SortFunc(scored, func(a, b scoredHit) int {
		if a.sim > b.sim {
			return -1
		}
		if a.sim < b.sim {
			return 1
		}
		if a.hit.SentAt.After(b.hit.SentAt) {
			return -1
		}
		if a.hit.SentAt.Before(b.hit.SentAt) {
			return 1
		}
		return 0
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}
	out := make([]SearchHit, len(scored))
	for i, item := range scored {
		out[i] = item.hit
	}
	return out, nil
}

func (s *sqliteSearchStore) UpsertEmbedding(ctx context.Context, userID, accountID, messageID uuid.UUID, modelID, chunkIndex int, chunkText string, vec []float32) error {
	blob := EncodeFloat16Vector(vec)
	_, err := s.db.Exec(ctx, `
		INSERT INTO message_embeddings (id, user_id, account_id, message_id, model_id, chunk_index, chunk_text, embedding, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (message_id, chunk_index, model_id) DO UPDATE
			SET chunk_text = EXCLUDED.chunk_text, embedding = EXCLUDED.embedding
	`, uuid.New(), userID, accountID, messageID, modelID, chunkIndex, chunkText, blob, dbx.NowUTC())
	return err
}

func (s *sqliteSearchStore) EnsureModelIndex(ctx context.Context, indexName string, dim, modelID int) error {
	return nil
}

func (s *sqliteSearchStore) DropModelIndex(ctx context.Context, indexName string) error {
	return nil
}
