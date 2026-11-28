package ai

import (
	"strings"
	"testing"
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
