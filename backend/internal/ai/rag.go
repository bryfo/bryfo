package ai

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"bryfo/internal/billing"

	"github.com/google/uuid"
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

func escapeLikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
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

// HybridSearch 结合语义向量检索（PG pgvector/halfvec HNSW 或 SQLite float16 余弦扫描）+ 本地关键词检索（PG pg_trgm 或 SQLite FTS5 trigram），使用 RRF 融合排序。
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

	// 1. 关键词检索（委托 SearchStore：PG pg_trgm / SQLite FTS5 trigram）
	if s.search != nil {
		if kwHits, err := s.search.KeywordSearch(ctx, userID, query, allowedAccounts, 25); err != nil {
			if s.logger != nil {
				s.logger.Warn("ai.HybridSearch: keyword query failed", "user_id", userID, "err", err)
			}
		} else {
			for idx, h := range kwHits {
				entry, ok := merged[h.ThreadID]
				if !ok {
					entry = &accScore{hit: h}
					merged[h.ThreadID] = entry
				}
				entry.rrfScore += 1.0 / (rrfK + float64(idx+1))
				entry.hasKW = true
			}
		}
	}

	// 1b. 若严格 AND 检索零命中，且查询包含多词或中文分隔符（如 "账单、发票或订阅"），降级执行 OR 回退
	if len(merged) == 0 && s.search != nil {
		if fbHits, ran, err := s.search.KeywordFallbackSearch(ctx, userID, query, allowedAccounts, 25); err != nil {
			if s.logger != nil {
				s.logger.Warn("ai.HybridSearch: fallback keyword query failed", "user_id", userID, "err", err)
			}
		} else if ran {
			for idx, h := range fbHits {
				entry, ok := merged[h.ThreadID]
				if !ok {
					entry = &accScore{hit: h}
					merged[h.ThreadID] = entry
				}
				entry.rrfScore += 0.7 / (rrfK + float64(idx+1))
				entry.hasKW = true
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
		} else if len(vecs) > 0 && len(vecs[0]) == active.Dimensions && s.search != nil {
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
			if vecHits, qerr := s.search.VectorSearch(ctx, userID, active.ID, active.Dimensions, vecs[0], allowedAccounts, 25); qerr != nil {
				if s.logger != nil {
					s.logger.Warn("ai.HybridSearch: vector query failed", "user_id", userID, "err", qerr)
				}
			} else {
				for idx, h := range vecHits {
					entry, ok := merged[h.ThreadID]
					if !ok {
						entry = &accScore{hit: h}
						merged[h.ThreadID] = entry
					}
					entry.rrfScore += 1.2 / (rrfK + float64(idx+1))
					entry.hasVec = true
				}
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
