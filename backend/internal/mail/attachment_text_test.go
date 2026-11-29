package mail

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func buildTestZipArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func buildTestFlatePDF(t *testing.T, contentStream string, encrypted bool) []byte {
	t.Helper()
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write([]byte(contentStream)); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	compressed := zbuf.Bytes()

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	fmt.Fprintf(&pdf, "1 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\r\n", len(compressed))
	pdf.Write(compressed)
	pdf.WriteString("\r\nendstream\nendobj\n")
	if encrypted {
		pdf.WriteString("trailer\n<< /Root 1 0 R /Encrypt 2 0 R >>\n%%EOF\n")
	} else {
		pdf.WriteString("trailer\n<< /Root 1 0 R >>\n%%EOF\n")
	}
	return pdf.Bytes()
}

func TestExtractAttachmentSearchTextSupportedFormats(t *testing.T) {
	t.Run("plain text, markdown, csv, json, yaml, log", func(t *testing.T) {
		cases := []struct {
			filename string
			ctype    string
			body     string
			want     string
		}{
			{"notes.txt", "text/plain", "Project Phoenix Q4 roadmap\n\tMilestone Alpha", "Project Phoenix Q4 roadmap Milestone Alpha"},
			{"readme.md", "text/markdown", "# Deployment\nRun `bryfo migrate`", "# Deployment Run `bryfo migrate`"},
			{"invoices.csv", "text/csv", "id,vendor,amount\nINV-9081,Acme Cloud,4200", "id,vendor,amount INV-9081,Acme Cloud,4200"},
			{"manifest.json", "application/json", `{"sku":"SKU-7788","status":"paid"}`, `{"sku":"SKU-7788","status":"paid"}`},
			{"config.yaml", "application/x-yaml", "region: ap-northeast-1\nreplicas: 3\n", "region: ap-northeast-1 replicas: 3"},
			{"audit.log", "text/plain", "2026-11-29 INFO invoice_reconciled order=ORD-551", "2026-11-29 INFO invoice_reconciled order=ORD-551"},
		}
		for _, tc := range cases {
			got := ExtractAttachmentSearchText(tc.filename, tc.ctype, []byte(tc.body))
			if got != tc.want {
				t.Errorf("%s: got %q, want %q", tc.filename, got, tc.want)
			}
		}
	})

	t.Run("html strips style/tags and extracts text", func(t *testing.T) {
		rawHTML := `<html><head><style>body{color:red}</style></head><body><h1>Quarterly Receipt</h1><p>Reference: <b>RCPT-2026-991</b></p></body></html>`
		got := ExtractAttachmentSearchText("receipt.html", "text/html", []byte(rawHTML))
		if !strings.Contains(got, "Quarterly Receipt") || !strings.Contains(got, "RCPT-2026-991") || strings.Contains(got, "color:red") {
			t.Fatalf("unexpected HTML extraction: %q", got)
		}
	})

	t.Run("docx extracts document and header XML while ignoring styles and field instructions", func(t *testing.T) {
		docxBytes := buildTestZipArchive(t, map[string][]byte{
			"[Content_Types].xml": []byte(`<?xml version="1.0"?><Types/>`),
			"word/styles.xml":     []byte(`<w:styles><w:style><w:name w:val="HiddenStyleToken"/></w:style></w:styles>`),
			"word/header1.xml":    []byte(`<w:hdr><w:p><w:r><w:t>Confidential Header</w:t></w:r></w:p></w:hdr>`),
			"word/document.xml": []byte(`<w:document><w:body>` +
				`<w:p><w:r><w:t>Contract Code: CNTR-8842</w:t></w:r></w:p>` +
				`<w:p><w:r><w:instrText>HYPERLINK "https://secret.example"</w:instrText><w:t>Signed by Legal</w:t></w:r></w:p>` +
				`</w:body></w:document>`),
		})
		got := ExtractAttachmentSearchText("agreement.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", docxBytes)
		for _, want := range []string{"CNTR-8842", "Signed by Legal", "Confidential Header"} {
			if !strings.Contains(got, want) {
				t.Errorf("expected %q in docx text %q", want, got)
			}
		}
		if strings.Contains(got, "HiddenStyleToken") || strings.Contains(got, "HYPERLINK") {
			t.Errorf("unexpected style or instrText leaked into docx text: %q", got)
		}
	})

	t.Run("xlsx resolves sharedStrings, inlineStr, and numeric cells", func(t *testing.T) {
		xlsxBytes := buildTestZipArchive(t, map[string][]byte{
			"xl/sharedStrings.xml": []byte(`<sst><si><t>Vendor Cobalt</t></si><si><t>PO-314159</t><rPh><t>FURIGANA</t></rPh></si></sst>`),
			"xl/worksheets/sheet1.xml": []byte(`<worksheet><sheetData>` +
				`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1"><v>9850.50</v></c></row>` +
				`<row r="2"><c r="A2" t="inlineStr"><is><t>Net 30 Terms</t></is></c></row>` +
				`</sheetData></worksheet>`),
		})
		got := ExtractAttachmentSearchText("budget.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", xlsxBytes)
		for _, want := range []string{"Vendor Cobalt", "PO-314159", "9850.50", "Net 30 Terms"} {
			if !strings.Contains(got, want) {
				t.Errorf("expected %q in xlsx text %q", want, got)
			}
		}
		if strings.Contains(got, "FURIGANA") {
			t.Errorf("phonetic rPh should be skipped, got %q", got)
		}
	})

	t.Run("pptx extracts slides and speaker notes", func(t *testing.T) {
		pptxBytes := buildTestZipArchive(t, map[string][]byte{
			"ppt/slides/slide1.xml":             []byte(`<p:sld><a:p><a:r><a:t>Architecture Deck</a:t></a:r></a:p></p:sld>`),
			"ppt/notesSlides/notesSlide1.xml":   []byte(`<p:notes><a:p><a:r><a:t>Speaker Keyword: KRYPTON-7</a:t></a:r></a:p></p:notes>`),
			"ppt/slideLayouts/slideLayout1.xml": []byte(`<p:sldLayout><a:t>LayoutBoilerplate</a:t></p:sldLayout>`),
		})
		got := ExtractAttachmentSearchText("deck.pptx", "application/octet-stream", pptxBytes)
		if !strings.Contains(got, "Architecture Deck") || !strings.Contains(got, "KRYPTON-7") {
			t.Fatalf("missing slide/notes text in %q", got)
		}
		if strings.Contains(got, "LayoutBoilerplate") {
			t.Fatalf("unexpected layout boilerplate in %q", got)
		}
	})

	t.Run("pdf extracts FlateDecode Tj, TJ kerning arrays, and UTF-16BE hex strings", func(t *testing.T) {
		// FEFF004F004B = UTF-16BE "OK"
		stream := "BT /F1 12 Tf 72 720 Td (Invoice Number: INV-2026-7744) Tj T* [(Total) -220 (Amount:) -200 ($1,250)] TJ T* <FEFF004F004B> Tj ET"
		pdfBytes := buildTestFlatePDF(t, stream, false)
		got := ExtractAttachmentSearchText("invoice.pdf", "application/pdf", pdfBytes)
		for _, want := range []string{"Invoice Number: INV-2026-7744", "Total Amount: $1,250", "OK"} {
			if !strings.Contains(got, want) {
				t.Errorf("expected %q in extracted PDF text %q", want, got)
			}
		}
	})
}

func TestExtractAttachmentSearchTextSafetyBoundsAndBombs(t *testing.T) {
	t.Run("skips > 2 MiB raw attachment and inline/remote flags", func(t *testing.T) {
		if ShouldExtractAttachmentText(true, false, 100) {
			t.Fatal("inline attachment must be skipped")
		}
		if ShouldExtractAttachmentText(false, true, 100) {
			t.Fatal("remote attachment must be skipped")
		}
		if ShouldExtractAttachmentText(false, false, MaxExtractableAttachmentBytes+1) {
			t.Fatal("> 2 MiB attachment must be skipped")
		}
		oversized := bytes.Repeat([]byte("hello "), (MaxExtractableAttachmentBytes/6)+10)
		if got := ExtractAttachmentSearchText("huge.txt", "text/plain", oversized); got != "" {
			t.Fatalf("expected empty string for > 2 MiB payload, got len %d", len(got))
		}
	})

	t.Run("gracefully returns empty on encrypted or malformed PDF and binary masquerading as txt", func(t *testing.T) {
		encPDF := buildTestFlatePDF(t, "BT (Secret) Tj ET", true)
		if got := ExtractAttachmentSearchText("encrypted.pdf", "application/pdf", encPDF); got != "" {
			t.Fatalf("encrypted PDF must return empty string, got %q", got)
		}
		if got := ExtractAttachmentSearchText("corrupt.pdf", "application/pdf", []byte("%PDF-1.7\n1 0 obj << /Filter /FlateDecode >>\nstream\nnot-zlib-at-all\nendstream")); got != "" {
			t.Fatalf("corrupt PDF must return empty string, got %q", got)
		}
		binaryFakeTxt := []byte{0x89, 'P', 'N', 'G', 0x00, 0x01, 0x02, 0xff, 0xfe}
		if got := ExtractAttachmentSearchText("fake.txt", "text/plain", binaryFakeTxt); got != "" {
			t.Fatalf("binary payload with .txt extension must return empty, got %q", got)
		}
	})

	t.Run("caps high-ratio OOXML zip bomb decompression at 8 MiB and 4000 runes without OOM", func(t *testing.T) {
		// 12 MiB of highly compressible XML compresses well under 100 KiB (< 2 MiB raw check),
		// exercising both the 8 MiB io.LimitReader decompression cap and 4000-rune text cap.
		var bigXML bytes.Buffer
		bigXML.WriteString(`<w:document><w:body><w:p><w:r><w:t>BOMBTOKEN `)
		bigXML.Write(bytes.Repeat([]byte("A"), 12<<20))
		bigXML.WriteString(` ENDBOMB</w:t></w:r></w:p></w:body></w:document>`)

		bombDocx := buildTestZipArchive(t, map[string][]byte{
			"word/document.xml": bigXML.Bytes(),
		})
		if len(bombDocx) > MaxExtractableAttachmentBytes {
			t.Fatalf("compressed test docx unexpectedly > 2 MiB: %d", len(bombDocx))
		}

		got := ExtractAttachmentSearchText("bomb.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", bombDocx)
		if !strings.HasPrefix(got, "BOMBTOKEN ") {
			t.Fatalf("expected prefix extracted before hitting cap, got %q", got[:min(len(got), 40)])
		}
		if strings.Contains(got, "ENDBOMB") {
			t.Fatal("expected tail past 8 MiB / 4000 runes cap NOT to be reached")
		}
		if n := utf8.RuneCountInString(got); n > MaxAttachmentSearchTextRunes {
			t.Fatalf("rune count %d exceeded cap %d", n, MaxAttachmentSearchTextRunes)
		}
	})

	t.Run("BuildSearchTextWithAttachments and CapAttachmentTextsForMessage enforce 4000-rune cumulative cap", func(t *testing.T) {
		t1 := strings.Repeat("中", 2600)
		t2 := strings.Repeat("文", 2600)
		capped := CapAttachmentTextsForMessage([]string{t1, t2}, MaxAttachmentSearchTextRunes)
		total := utf8.RuneCountInString(capped[0]) + utf8.RuneCountInString(capped[1])
		if total != MaxAttachmentSearchTextRunes {
			t.Fatalf("expected cumulative runes = %d, got %d", MaxAttachmentSearchTextRunes, total)
		}

		merged := BuildSearchTextWithAttachments(
			"Quarterly Audit",
			Address{Name: "Alice", Email: "alice@example.com"},
			[]Address{{Name: "Bob", Email: "bob@example.com"}},
			"Please see attached files.",
			[]string{"audit_q4.pdf", "ledger.xlsx"},
			[]string{"ATTACHMENT_UNIQUE_KEYWORD_9921"},
		)
		for _, want := range []string{"Quarterly Audit", "alice@example.com", "audit_q4.pdf", "ledger.xlsx", "ATTACHMENT_UNIQUE_KEYWORD_9921"} {
			if !strings.Contains(merged, want) {
				t.Errorf("expected %q in merged search_text %q", want, merged)
			}
		}
	})
}
