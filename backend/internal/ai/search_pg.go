package ai

import (
	"context"
	"fmt"
	"strings"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
)

type pgSearchStore struct {
	db dbx.DB
}

// vectorSearchExprForDim 生成与部分表达式 HNSW 索引严格匹配的 ORDER BY 距离表达式（2001..4000 维走 halfvec）。
func vectorSearchExprForDim(dim int) string {
	if dim > maxVectorHNSWDim && dim <= maxHalfvecHNSWDim {
		return fmt.Sprintf(`(e.embedding::halfvec(%d)) <=> ($3::halfvec(%d))`, dim, dim)
	}
	return fmt.Sprintf(`(e.embedding::vector(%d)) <=> ($3::vector(%d))`, dim, dim)
}

func vectorParamForDim(vec []float32, dim int) any {
	if dim > maxVectorHNSWDim && dim <= maxHalfvecHNSWDim {
		return pgvector.NewHalfVector(vec)
	}
	return pgvector.NewVector(vec)
}

// buildHNSWIndexSQL 按维度生成部分表达式 HNSW 索引 DDL：
// - 1..2000 维：vector(dim) + vector_cosine_ops
// - 2001..4000 维：halfvec(dim) + halfvec_cosine_ops（pgvector >= 0.7）
// - >4000 维：不支持 HNSW，返回 false 回退精确扫描
func buildHNSWIndexSQL(indexName string, dim, modelID int) (string, bool) {
	if dim <= 0 || indexName == "" {
		return "", false
	}
	if dim <= maxVectorHNSWDim {
		return fmt.Sprintf(
			`CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON message_embeddings USING hnsw ((embedding::vector(%d)) vector_cosine_ops) WHERE (model_id = %d)`,
			indexName, dim, modelID,
		), true
	}
	if dim <= maxHalfvecHNSWDim {
		return fmt.Sprintf(
			`CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON message_embeddings USING hnsw ((embedding::halfvec(%d)) halfvec_cosine_ops) WHERE (model_id = %d)`,
			indexName, dim, modelID,
		), true
	}
	return "", false
}

func buildKeywordSearchQuery(userID uuid.UUID, query string, allowedAccounts []uuid.UUID) (string, []any) {
	kwConds := []string{"m.user_id = $1", "m.is_draft = FALSE"}
	kwArgs := []any{userID, query}
	argIdx := 3

	if len(allowedAccounts) > 0 {
		kwConds = append(kwConds, fmt.Sprintf("m.account_id = ANY($%d)", argIdx))
		kwArgs = append(kwArgs, allowedAccounts)
		argIdx++
	}

	terms := strings.Fields(query)
	if len(terms) > 8 {
		terms = terms[:8]
	}
	if len(terms) == 0 {
		terms = []string{query}
	}
	for _, term := range terms {
		kwConds = append(kwConds, fmt.Sprintf(`m.search_text ILIKE $%d ESCAPE '\'`, argIdx))
		kwArgs = append(kwArgs, "%"+escapeLikePattern(term)+"%")
		argIdx++
	}

	kwSQL := fmt.Sprintf(`
		SELECT m.thread_id, m.id, m.account_id, a.email, m.subject, m.from_name, m.from_email, m.snippet, m.sent_at
		FROM messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE %s
		ORDER BY similarity(m.search_text, $2) DESC, m.sent_at DESC
		LIMIT 25
	`, strings.Join(kwConds, " AND "))
	return kwSQL, kwArgs
}

// buildKeywordAnyTermSearchQuery 在严格 AND 检索零命中时，对多词或带中文标点的查询构建 OR ILIKE 回退 SQL，并按命中词数降序排列。
func buildKeywordAnyTermSearchQuery(userID uuid.UUID, query string, allowedAccounts []uuid.UUID) (string, []any, bool) {
	terms := splitSearchTermsLoose(query)
	trimmed := strings.TrimSpace(query)
	if len(terms) == 0 || (len(terms) == 1 && terms[0] == trimmed) {
		return "", nil, false
	}

	conds := []string{"m.user_id = $1", "m.is_draft = FALSE"}
	args := []any{userID, trimmed}
	argIdx := 3

	if len(allowedAccounts) > 0 {
		conds = append(conds, fmt.Sprintf("m.account_id = ANY($%d)", argIdx))
		args = append(args, allowedAccounts)
		argIdx++
	}

	orConds := make([]string, 0, len(terms))
	scoreExprs := make([]string, 0, len(terms))
	for _, term := range terms {
		orConds = append(orConds, fmt.Sprintf(`m.search_text ILIKE $%d ESCAPE '\'`, argIdx))
		scoreExprs = append(scoreExprs, fmt.Sprintf(`CASE WHEN m.search_text ILIKE $%d ESCAPE '\' THEN 1 ELSE 0 END`, argIdx))
		args = append(args, "%"+escapeLikePattern(term)+"%")
		argIdx++
	}
	conds = append(conds, "("+strings.Join(orConds, " OR ")+")")

	looseSQL := fmt.Sprintf(`
		SELECT m.thread_id, m.id, m.account_id, a.email, m.subject, m.from_name, m.from_email, m.snippet, m.sent_at
		FROM messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE %s
		ORDER BY (%s) DESC, similarity(m.search_text, $2) DESC, m.sent_at DESC
		LIMIT 25
	`, strings.Join(conds, " AND "), strings.Join(scoreExprs, " + "))
	return looseSQL, args, true
}

func scanSearchHits(rows dbx.Rows) ([]SearchHit, error) {
	defer rows.Close()
	hits := make([]SearchHit, 0, 25)
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.ThreadID, &h.MessageID, &h.AccountID, &h.AccountEmail, &h.Subject, &h.FromName, &h.FromEmail, &h.Snippet, &h.SentAt); err == nil {
			hits = append(hits, h)
		}
	}
	return hits, rows.Err()
}

func (p *pgSearchStore) KeywordSearch(ctx context.Context, userID uuid.UUID, query string, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, error) {
	kwSQL, kwArgs := buildKeywordSearchQuery(userID, query, allowedAccounts)
	rows, err := p.db.Query(ctx, kwSQL, kwArgs...)
	if err != nil {
		return nil, err
	}
	return scanSearchHits(rows)
}

func (p *pgSearchStore) KeywordFallbackSearch(ctx context.Context, userID uuid.UUID, query string, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, bool, error) {
	looseSQL, looseArgs, ok := buildKeywordAnyTermSearchQuery(userID, query, allowedAccounts)
	if !ok {
		return nil, false, nil
	}
	rows, err := p.db.Query(ctx, looseSQL, looseArgs...)
	if err != nil {
		return nil, true, err
	}
	hits, err := scanSearchHits(rows)
	return hits, true, err
}

func (p *pgSearchStore) VectorSearch(ctx context.Context, userID uuid.UUID, modelID, dim int, queryVec []float32, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, error) {
	qVec := vectorParamForDim(queryVec, dim)
	vecCond := "e.user_id = $1 AND e.model_id = $2"
	vecArgs := []any{userID, modelID, qVec}
	if len(allowedAccounts) > 0 {
		vecCond += " AND e.account_id = ANY($4)"
		vecArgs = append(vecArgs, allowedAccounts)
	}
	if limit <= 0 {
		limit = 25
	}
	vecSQL := fmt.Sprintf(`
		SELECT m.thread_id, m.id, m.account_id, a.email, m.subject, m.from_name, m.from_email, e.chunk_text, m.sent_at
		FROM message_embeddings e
		JOIN messages m ON m.id = e.message_id
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE %s
		ORDER BY %s
		LIMIT %d
	`, vecCond, vectorSearchExprForDim(dim), limit)
	rows, err := p.db.Query(ctx, vecSQL, vecArgs...)
	if err != nil {
		return nil, err
	}
	return scanSearchHits(rows)
}

func (p *pgSearchStore) UpsertEmbedding(ctx context.Context, userID, accountID, messageID uuid.UUID, modelID, chunkIndex int, chunkText string, vec []float32) error {
	_, err := p.db.Exec(ctx, `
		INSERT INTO message_embeddings (id, user_id, account_id, message_id, model_id, chunk_index, chunk_text, embedding, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (message_id, chunk_index, model_id) DO UPDATE
			SET chunk_text = EXCLUDED.chunk_text, embedding = EXCLUDED.embedding
	`, uuid.New(), userID, accountID, messageID, modelID, chunkIndex, chunkText, pgvector.NewVector(vec), dbx.NowUTC())
	return err
}

func (p *pgSearchStore) EnsureModelIndex(ctx context.Context, indexName string, dim, modelID int) error {
	createIdxSQL, ok := buildHNSWIndexSQL(indexName, dim, modelID)
	if !ok {
		return nil
	}
	_, err := p.db.Exec(ctx, createIdxSQL)
	return err
}

func (p *pgSearchStore) DropModelIndex(ctx context.Context, indexName string) error {
	if !strings.HasPrefix(indexName, "idx_msg_emb_hnsw_m") {
		return nil
	}
	_, err := p.db.Exec(ctx, fmt.Sprintf(`DROP INDEX CONCURRENTLY IF EXISTS %s`, indexName))
	return err
}
