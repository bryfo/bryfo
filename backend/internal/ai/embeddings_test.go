package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bryfo/internal/config"
	"bryfo/internal/privacy"
	"bryfo/internal/settings"

	"github.com/google/uuid"
)

func TestChunkText(t *testing.T) {
	if got := ChunkText("   \n\t ", 100, 10); len(got) != 0 {
		t.Fatalf("expected empty chunks for whitespace, got %v", got)
	}

	short := "你好，这是一封简短的中文测试邮件。"
	got := ChunkText(short, 100, 20)
	if len(got) != 1 || got[0] != short {
		t.Fatalf("expected 1 chunk equal to input, got %v", got)
	}

	// 验证中英文长文本按 rune 切分且带重叠窗口，不截断 UTF-8 字符
	longText := strings.Repeat("邮件正文测试内容ABC123", 120) // 1680 runes
	chunks := ChunkText(longText, 500, 100)
	if len(chunks) < 3 {
		t.Fatalf("expected at least 3 chunks, got %d", len(chunks))
	}
	for i, ch := range chunks {
		if len([]rune(ch)) > 500 {
			t.Errorf("chunk %d exceeds maxRunes: %d", i, len([]rune(ch)))
		}
	}
	// 验证首块末尾与次块开头存在重叠
	tail := string([]rune(chunks[0])[400:])
	if !strings.HasPrefix(chunks[1], tail) {
		t.Errorf("expected chunk[1] to overlap with tail of chunk[0]")
	}

	// 验证最大 chunk 数量上限（16 块）
	huge := strings.Repeat("a", 50000)
	capped := ChunkText(huge, 200, 20)
	if len(capped) != 16 {
		t.Fatalf("expected capped chunk count 16, got %d", len(capped))
	}
}

func TestComposeMessageEmbeddingTextWithAttachments(t *testing.T) {
	// 1. No attachments or empty extracted_text preserves exact legacy formatting.
	legacy := composeMessageEmbeddingText("Q4 Invoice", "billing@vendor.example", "Please find attached.", nil)
	if legacy != "Q4 Invoice\nFrom: billing@vendor.example\nPlease find attached." {
		t.Fatalf("unexpected text without attachments: %q", legacy)
	}
	emptyAtt := composeMessageEmbeddingText("Q4 Invoice", "billing@vendor.example", "Please find attached.", []attachmentEmbedSnippet{
		{Filename: "logo.png", ExtractedText: "   "},
	})
	if emptyAtt != legacy {
		t.Fatalf("expected empty attachment text to be skipped, got %q", emptyAtt)
	}

	// 2. Non-empty extracted_text includes filename header and extracted prose for chunking.
	withAtt := composeMessageEmbeddingText("Q4 Invoice", "billing@vendor.example", "Please find attached.", []attachmentEmbedSnippet{
		{Filename: "invoice-2026-11.pdf", ExtractedText: "Total Due: $4,200.00 Net 30"},
		{Filename: "line-items.csv", ExtractedText: "SKU-901, Cloud Hosting, 4200"},
	})
	if !strings.Contains(withAtt, "[Attachment: invoice-2026-11.pdf]\nTotal Due: $4,200.00 Net 30") {
		t.Fatalf("missing PDF attachment block in %q", withAtt)
	}
	if !strings.Contains(withAtt, "[Attachment: line-items.csv]\nSKU-901, Cloud Hosting, 4200") {
		t.Fatalf("missing CSV attachment block in %q", withAtt)
	}

	// 3. Cumulative attachment text is strictly bounded to maxAttachmentEmbedRunes (4000 runes).
	oversized := composeMessageEmbeddingText("Report", "ops@vendor.example", "Body", []attachmentEmbedSnippet{
		{Filename: "part1.txt", ExtractedText: strings.Repeat("甲", 3000)},
		{Filename: "part2.txt", ExtractedText: strings.Repeat("乙", 3000)},
	})
	if gotJia := strings.Count(oversized, "甲"); gotJia != 3000 {
		t.Fatalf("expected 3000 '甲' runes, got %d", gotJia)
	}
	if gotYi := strings.Count(oversized, "乙"); gotYi != 1000 {
		t.Fatalf("expected second attachment capped to remaining 1000 '乙' runes, got %d", gotYi)
	}
}

func TestAttachmentEmbeddingChunksMaskPII(t *testing.T) {
	const (
		attEmail = "finance-secret@acme-corp.example"
		attToken = "ghp_9xK2mP7qR4vW8zL1nB5cT3yJ6hD0fG2s"
	)

	var seenBody string
	mockEmb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenBody = string(raw)
		if strings.Contains(seenBody, attEmail) || strings.Contains(seenBody, attToken) {
			t.Errorf("attachment PII leaked to upstream embedding endpoint!\nbody=%s", seenBody)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{{
				"object":    "embedding",
				"index":     0,
				"embedding": []float64{0.1, 0.2, 0.3, 0.4},
			}},
			"model": "text-embedding-3-small",
			"usage": map[string]any{"prompt_tokens": 25, "total_tokens": 25},
		})
	}))
	defer mockEmb.Close()

	st := settings.NewMemoryStore(&config.Config{}, nil)
	pcfg := privacy.DefaultConfig()
	pcfg.Enabled = true
	pcfg.Scopes.EmbeddingMode = privacy.EmbeddingModeFull
	if _, err := st.SavePrivacyConfig(context.Background(), pcfg); err != nil {
		t.Fatal(err)
	}
	svc := NewService(nil, st, nil, nil)

	composed := composeMessageEmbeddingText("Statement", "billing@vendor.example", "See attached PDF.", []attachmentEmbedSnippet{
		{Filename: "statement.pdf", ExtractedText: "Contact " + attEmail + " with token " + attToken},
	})
	chunks := ChunkText(composed, 800, 100)
	uid := uuid.New()
	vecs, maskedChunks, _, err := svc.embedTextsWithPrivacy(context.Background(), &uid, mockEmb.URL, "sk-emb", "", "text-embedding-3-small", chunks)
	if err != nil {
		t.Fatalf("embedTextsWithPrivacy failed: %v", err)
	}
	if len(vecs) != 1 || len(vecs[0]) != 4 {
		t.Fatalf("unexpected embedding vectors: %v", vecs)
	}
	if !strings.Contains(maskedChunks[0], "[Attachment: statement.pdf]") {
		t.Fatalf("expected attachment header preserved in chunk, got %q", maskedChunks[0])
	}
	if strings.Contains(maskedChunks[0], attEmail) || strings.Contains(maskedChunks[0], attToken) {
		t.Fatalf("expected PII masked in chunk, got %q", maskedChunks[0])
	}
}
