package ai

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"bryfo/internal/billing"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
)

type SearchHit struct {
	ThreadID     uuid.UUID `json:"thread_id"`
	MessageID    uuid.UUID `json:"message_id"`
	AccountID    uuid.UUID `json:"account_id"`
	AccountEmail string    `json:"account_email"`
	Subject      string    `json:"subject"`
	FromName     string    `json:"from_name"`
	FromEmail    string    `json:"from_email"`
	Snippet      string    `json:"snippet"`
	SentAt       time.Time `json:"sent_at"`
	Score        float64   `json:"score"`
	MatchSource  string    `json:"match_source"` // hybrid | semantic | keyword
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

func escapeLikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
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

func splitSearchTermsLoose(query string) []string {
	raw := strings.FieldsFunc(query, func(r rune) bool {
		if unicode.IsSpace(r) {
			return true
		}
		switch r {
		case '、', '，', ',', ';', '；', '/', '|':
			return true
		default:
			return false
		}
	})
	out := make([]string, 0, min(len(raw), 8))
	seen := make(map[string]struct{}, len(raw))
	for _, tok := range raw {
		t := strings.TrimSpace(tok)
		if t == "" {
			continue
		}
		if len(t) == 1 && t[0] < 128 {
			continue
		}
		key := strings.ToLower(t)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
		if len(out) >= 8 {
			break
		}
	}
	return out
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

// HybridSearch 结合 pgvector 动态表达式 HNSW 语义检索（含 >2000 维 halfvec）+ PostgreSQL 关键词检索，使用 RRF 融合排序。
// 安全与降级铁律：
// 1) 调用站点 Embedding 前强校验 billing.SameEndpointOrigin(active.BaseURL, cfg.EmbeddingBaseURL)，不同源时仅走关键词检索防跨源泄密；
// 2) 当 ai_disabled == true、用户处于 BYOK 模式、只读宽限期或站点点数不足 1 点时，自动降级为免费本地 PG 关键词搜索，绝不报 402 锁死搜信或暗扣 BYOK 用户站点点数；
// 3) 仅当返回有效且维度严格匹配（len(vecs) > 0 && len(vecs[0]) == active.Dimensions）的向量后才调用 SettleAIUsage 结算 1 点。
func (s *Service) HybridSearch(ctx context.Context, userID uuid.UUID, query string, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []SearchHit{}, nil
	}
	if limit <= 0 || limit > 30 {
		limit = 10
	}
	if userID != uuid.Nil && !s.IsUserActive(ctx, userID) {
		return nil, ErrUserDisabled
	}

	var cfgEmbeddingBaseURL, cfgEmbeddingKey, cfgEmbeddingUA string
	if s.settings != nil {
		if cfg, err := s.settings.GetAIConfig(ctx); err == nil && cfg != nil {
			cfgEmbeddingBaseURL = strings.TrimSpace(cfg.EmbeddingBaseURL)
			cfgEmbeddingKey = strings.TrimSpace(cfg.EmbeddingAPIKey)
			cfgEmbeddingUA = cfg.EmbeddingUserAgent
		}
	}
	var active *EmbeddingModelRecord
	if s.db != nil {
		active, _ = s.GetActiveEmbeddingModel(ctx)
	}
	useSiteEmbedding := cfgEmbeddingKey != "" && active != nil && active.Dimensions > 0 && strings.TrimSpace(active.BaseURL) != ""

	// 1) 强校验当前激活向量模型与系统配置的 Embedding Base URL 同源，防止换源重建窗口内把新密钥发往旧端点
	if useSiteEmbedding && (cfgEmbeddingBaseURL == "" || !billing.SameEndpointOrigin(active.BaseURL, cfgEmbeddingBaseURL)) {
		if s.logger != nil {
			s.logger.Warn("ai.HybridSearch: active embedding model origin differs from configured embedding_base_url, degrading to keyword search",
				"active_base_url", active.BaseURL, "configured_base_url", cfgEmbeddingBaseURL)
		}
		useSiteEmbedding = false
	}

	// 2) 全局 AI 熔断或用户处于个人 BYOK 模式时，跳过站点向量外呼（既遵守熔断，又绝不暗扣 BYOK 用户站点点数）
	if useSiteEmbedding && s.IsAIDisabled(ctx) {
		useSiteEmbedding = false
	}
	if useSiteEmbedding && s.billing != nil && userID != uuid.Nil {
		if ucfg, uerr := s.billing.GetUserAIConfig(ctx, userID, false); uerr == nil && ucfg != nil && ucfg.Mode == "byok" && ucfg.AllowBYOK {
			useSiteEmbedding = false
		}
	}

	// 3) 商业计费门禁：点数不足 1 点或处于宽限期时优雅降级走免费本地 PG 关键词检索，绝不返回 402 阻断搜信
	var releaseEmbHold func()
	if useSiteEmbedding && s.billing != nil && s.billing.IsEnabled() && userID != uuid.Nil {
		rel, err := s.billing.CheckAndReserveEmbeddingSearch(ctx, userID)
		if err != nil {
			useSiteEmbedding = false
		} else {
			releaseEmbHold = rel
			defer func() {
				if releaseEmbHold != nil {
					releaseEmbHold()
				}
			}()
		}
	}

	type accScore struct {
		hit      SearchHit
		rrfScore float64
		hasVec   bool
		hasKW    bool
	}
	merged := make(map[uuid.UUID]*accScore)
	const rrfK = 60.0

	// 1. 关键词检索（纯本地 PostgreSQL，按空白分词 AND ILIKE，保留完整原文命中）
	if s.db != nil {
		kwSQL, kwArgs := buildKeywordSearchQuery(userID, query, allowedAccounts)
		if rows, err := s.db.Query(ctx, kwSQL, kwArgs...); err != nil {
			if s.logger != nil {
				s.logger.Warn("ai.HybridSearch: keyword query failed", "user_id", userID, "err", err)
			}
		} else {
			rank := 0
			for rows.Next() {
				var h SearchHit
				if err := rows.Scan(&h.ThreadID, &h.MessageID, &h.AccountID, &h.AccountEmail, &h.Subject, &h.FromName, &h.FromEmail, &h.Snippet, &h.SentAt); err == nil {
					rank++
					entry, ok := merged[h.ThreadID]
					if !ok {
						entry = &accScore{hit: h}
						merged[h.ThreadID] = entry
					}
					entry.rrfScore += 1.0 / (rrfK + float64(rank))
					entry.hasKW = true
				}
			}
			if rerr := rows.Err(); rerr != nil && s.logger != nil {
				s.logger.Warn("ai.HybridSearch: keyword rows error", "user_id", userID, "err", rerr)
			}
			rows.Close()
		}
	}

	// 1b. 若严格 AND ILIKE 零命中，且查询包含多词或中文分隔符（如 "账单、发票或订阅"），降级执行 OR ILIKE 回退
	if len(merged) == 0 && s.db != nil {
		if looseSQL, looseArgs, ok := buildKeywordAnyTermSearchQuery(userID, query, allowedAccounts); ok {
			if rows, err := s.db.Query(ctx, looseSQL, looseArgs...); err != nil {
				if s.logger != nil {
					s.logger.Warn("ai.HybridSearch: fallback keyword query failed", "user_id", userID, "err", err)
				}
			} else {
				rank := 0
				for rows.Next() {
					var h SearchHit
					if err := rows.Scan(&h.ThreadID, &h.MessageID, &h.AccountID, &h.AccountEmail, &h.Subject, &h.FromName, &h.FromEmail, &h.Snippet, &h.SentAt); err == nil {
						rank++
						entry, ok := merged[h.ThreadID]
						if !ok {
							entry = &accScore{hit: h}
							merged[h.ThreadID] = entry
						}
						entry.rrfScore += 0.7 / (rrfK + float64(rank))
						entry.hasKW = true
					}
				}
				if rerr := rows.Err(); rerr != nil && s.logger != nil {
					s.logger.Warn("ai.HybridSearch: fallback keyword rows error", "user_id", userID, "err", rerr)
				}
				rows.Close()
			}
		}
	}

	// 2. 向量语义检索（注入 userID 叠加个人隐私规则脱敏出站 query，并在校验返回向量维度有效后结算固定 1 点）
	if useSiteEmbedding {
		userCtx := WithUsageUserID(ctx, userID)
		vecs, _, _, err := s.embedTextsWithPrivacy(userCtx, &userID, active.BaseURL, cfgEmbeddingKey, cfgEmbeddingUA, active.ModelName, []string{query})
		if err != nil {
			if s.logger != nil {
				s.logger.Warn("ai.HybridSearch: embed query failed", "user_id", userID, "err", err)
			}
		} else if len(vecs) > 0 && len(vecs[0]) == active.Dimensions && s.db != nil {
			if s.billing != nil && s.billing.IsEnabled() && userID != uuid.Nil {
				settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				_, sErr := s.billing.SettleAIUsage(settleCtx, userID, "embsearch:"+uuid.NewString(), "embedding", active.ModelName, 1, 0)
				cancel()
				if releaseEmbHold != nil {
					releaseEmbHold()
					releaseEmbHold = nil
				}
				if sErr != nil && s.logger != nil {
					s.logger.Warn("ai.HybridSearch: settle embedding credits failed", "user_id", userID, "err", sErr)
				}
			}
			qVec := vectorParamForDim(vecs[0], active.Dimensions)
			vecCond := "e.user_id = $1 AND e.model_id = $2"
			vecArgs := []any{userID, active.ID, qVec}
			if len(allowedAccounts) > 0 {
				vecCond += " AND e.account_id = ANY($4)"
				vecArgs = append(vecArgs, allowedAccounts)
			}
			vecSQL := fmt.Sprintf(`
				SELECT m.thread_id, m.id, m.account_id, a.email, m.subject, m.from_name, m.from_email, e.chunk_text, m.sent_at
				FROM message_embeddings e
				JOIN messages m ON m.id = e.message_id
				JOIN mail_accounts a ON a.id = m.account_id
				WHERE %s
				ORDER BY %s
				LIMIT 25
			`, vecCond, vectorSearchExprForDim(active.Dimensions))
			if rows, qerr := s.db.Query(ctx, vecSQL, vecArgs...); qerr != nil {
				if s.logger != nil {
					s.logger.Warn("ai.HybridSearch: vector query failed", "user_id", userID, "err", qerr)
				}
			} else {
				rank := 0
				for rows.Next() {
					var h SearchHit
					if err := rows.Scan(&h.ThreadID, &h.MessageID, &h.AccountID, &h.AccountEmail, &h.Subject, &h.FromName, &h.FromEmail, &h.Snippet, &h.SentAt); err == nil {
						rank++
						entry, ok := merged[h.ThreadID]
						if !ok {
							entry = &accScore{hit: h}
							merged[h.ThreadID] = entry
						}
						entry.rrfScore += 1.2 / (rrfK + float64(rank))
						entry.hasVec = true
					}
				}
				if rerr := rows.Err(); rerr != nil && s.logger != nil {
					s.logger.Warn("ai.HybridSearch: vector rows error", "user_id", userID, "err", rerr)
				}
				rows.Close()
			}
		}
	}

	out := make([]SearchHit, 0, len(merged))
	for _, entry := range merged {
		entry.hit.Score = entry.rrfScore
		switch {
		case entry.hasVec && entry.hasKW:
			entry.hit.MatchSource = "hybrid"
		case entry.hasVec:
			entry.hit.MatchSource = "semantic"
		default:
			entry.hit.MatchSource = "keyword"
		}
		out = append(out, entry.hit)
	}
	slices.SortFunc(out, func(a, b SearchHit) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		if a.SentAt.After(b.SentAt) {
			return -1
		}
		return 1
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
