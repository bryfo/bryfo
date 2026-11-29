package mail

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// MaxExtractableAttachmentBytes caps raw attachment size eligible for inline text indexing (2 MiB).
	MaxExtractableAttachmentBytes = 2 << 20
	// MaxDecompressedAttachmentBytes caps cumulative decompressed stream bytes per attachment (8 MiB anti-bomb guard).
	MaxDecompressedAttachmentBytes = 8 << 20
	// MaxAttachmentSearchTextRunes caps extracted attachment text per attachment and cumulatively per message.
	MaxAttachmentSearchTextRunes = 4000

	maxAttachmentZipEntries = 512
	maxPDFStreamsToInspect  = 256
)

var (
	pdfEncryptTokenRegex = regexp.MustCompile(`(?i)/Encrypt(?:\s|<<|/|\[)`)
	pdfFlateFilterRegex  = regexp.MustCompile(`(?i)/FlateDecode\b`)
	pdfOtherFilterRegex  = regexp.MustCompile(`(?i)/(?:DCTDecode|JPXDecode|JBIG2Decode|CCITTFaxDecode|Crypt|LZWDecode|RunLengthDecode)\b`)
	pdfSkipStreamRegex   = regexp.MustCompile(`(?i)/Subtype\s*/Image\b|/Type\s*/XRef\b|/Type\s*/ObjStm\b|/FontFile[23]?\b|/Length1\b`)
)

// ShouldExtractAttachmentText returns true when an attachment is non-inline, stored locally,
// non-empty, and at most 2 MiB.
func ShouldExtractAttachmentText(isInline, storedRemotely bool, sizeBytes int64) bool {
	if isInline || storedRemotely {
		return false
	}
	return sizeBytes > 0 && sizeBytes <= MaxExtractableAttachmentBytes
}

// ExtractAttachmentSearchText extracts bounded plain text from supported small attachments
// using only the Go standard library. Any unsupported, oversized, encrypted, or malformed
// payload safely returns "".
func ExtractAttachmentSearchText(filename, contentType string, raw []byte) (out string) {
	defer func() {
		if recover() != nil {
			out = ""
		}
	}()

	if len(raw) == 0 || len(raw) > MaxExtractableAttachmentBytes {
		return ""
	}

	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(strings.TrimSpace(filename))))
	ctype := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))

	switch {
	case ext == ".html" || ext == ".htm" || ctype == "text/html" || ctype == "application/xhtml+xml":
		s, ok := decodePlainTextBytes(raw)
		if !ok {
			return ""
		}
		return truncateSearchRunes(extractPlainTextFromHTML(s), MaxAttachmentSearchTextRunes)

	case isPlainTextAttachmentType(ext, ctype):
		s, ok := decodePlainTextBytes(raw)
		if !ok {
			return ""
		}
		return normalizeAndTruncateExtractedText(s, MaxAttachmentSearchTextRunes)

	case isOOXMLAttachmentType(ext, ctype):
		return extractOOXMLAttachmentText(ext, ctype, raw)

	case ext == ".pdf" || ctype == "application/pdf":
		return extractPDFAttachmentText(raw)

	default:
		return ""
	}
}

// CapAttachmentTextsForMessage truncates per-attachment extracted text slices so the
// cumulative rune count across a single message never exceeds maxTotalRunes (default 4000).
func CapAttachmentTextsForMessage(texts []string, maxTotalRunes int) []string {
	if maxTotalRunes <= 0 {
		maxTotalRunes = MaxAttachmentSearchTextRunes
	}
	out := make([]string, len(texts))
	remaining := maxTotalRunes
	for i, txt := range texts {
		if remaining <= 0 || txt == "" {
			continue
		}
		capped := truncateSearchRunes(txt, remaining)
		out[i] = capped
		remaining -= utf8.RuneCountInString(capped)
	}
	return out
}

// BuildSearchTextWithAttachments builds messages.search_text combining headers, body text (<= 8000 runes),
// non-inline attachment filenames, and cumulative attachment extracted text (<= 4000 runes).
func BuildSearchTextWithAttachments(
	subject string,
	from Address,
	to []Address,
	bodyText string,
	attNames []string,
	attTexts []string,
) string {
	base := buildSearchText(subject, from, to, bodyText)
	if len(attNames) == 0 && len(attTexts) == 0 {
		return base
	}

	var b strings.Builder
	if base != "" {
		b.WriteString(base)
	}
	for _, name := range attNames {
		cleanName := sanitizeUTF8(strings.TrimSpace(name))
		if cleanName == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(cleanName)
	}

	var attBuf strings.Builder
	for _, txt := range attTexts {
		cleanTxt := sanitizeUTF8(strings.TrimSpace(txt))
		if cleanTxt == "" {
			continue
		}
		if attBuf.Len() > 0 {
			attBuf.WriteByte(' ')
		}
		attBuf.WriteString(cleanTxt)
		if utf8.RuneCountInString(attBuf.String()) >= MaxAttachmentSearchTextRunes {
			break
		}
	}
	cappedAtt := truncateSearchRunes(
		strings.TrimSpace(whitespaceRegex.ReplaceAllString(attBuf.String(), " ")),
		MaxAttachmentSearchTextRunes,
	)
	if cappedAtt != "" {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(cappedAtt)
	}
	return strings.TrimSpace(whitespaceRegex.ReplaceAllString(b.String(), " "))
}

func isPlainTextAttachmentType(ext, ctype string) bool {
	switch ext {
	case ".txt", ".md", ".csv", ".tsv", ".json", ".xml", ".yaml", ".yml", ".log":
		return true
	}
	// If filename has an explicit binary/other extension, do not misclassify generic text/* headers.
	if ext != "" {
		return false
	}
	switch ctype {
	case "text/plain", "text/markdown", "text/csv", "text/tab-separated-values",
		"application/json", "application/xml", "text/xml", "application/yaml",
		"application/x-yaml", "text/yaml":
		return true
	default:
		return false
	}
}

func isOOXMLAttachmentType(ext, ctype string) bool {
	switch ext {
	case ".docx", ".xlsx", ".pptx":
		return true
	}
	switch ctype {
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return true
	default:
		return false
	}
}

func decodePlainTextBytes(raw []byte) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		s := decodeUTF16Bytes(raw[2:], binary.BigEndian)
		return s, isLikelyPrintableString(s)
	}
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		s := decodeUTF16Bytes(raw[2:], binary.LittleEndian)
		return s, isLikelyPrintableString(s)
	}
	// Reject binary payloads containing NUL bytes.
	if bytes.IndexByte(raw, 0) >= 0 {
		return "", false
	}
	if !utf8.Valid(raw) {
		return "", false
	}
	s := string(raw)
	if !isLikelyPrintableString(s) {
		return "", false
	}
	return s, true
}

func decodeUTF16Bytes(b []byte, order binary.ByteOrder) string {
	if len(b) < 2 {
		return ""
	}
	n := len(b) / 2
	u16 := make([]uint16, n)
	for i := 0; i < n; i++ {
		u16[i] = order.Uint16(b[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16))
}

func isLikelyPrintableString(s string) bool {
	total := 0
	printable := 0
	for _, r := range s {
		if r == utf8.RuneError {
			total++
			continue
		}
		total++
		if unicode.IsPrint(r) || r == '\n' || r == '\r' || r == '\t' {
			printable++
		}
	}
	if total == 0 {
		return false
	}
	return printable*100 >= total*85
}

func normalizeAndTruncateExtractedText(s string, maxRunes int) string {
	cleaned := sanitizeUTF8(strings.TrimSpace(whitespaceRegex.ReplaceAllString(s, " ")))
	return truncateSearchRunes(cleaned, maxRunes)
}

func truncateSearchRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes]))
}

// ============================================================
// Bounded Office OpenXML (.docx / .xlsx / .pptx) Extractor
// ============================================================

type sharedDecompressBudget struct {
	remaining int64
}

func (b *sharedDecompressBudget) openLimited(zf *zip.File) (io.ReadCloser, bool) {
	if b.remaining <= 0 {
		return nil, false
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, false
	}
	limit := b.remaining
	if limit > MaxDecompressedAttachmentBytes {
		limit = MaxDecompressedAttachmentBytes
	}
	return &budgetTrackingReadCloser{
		rc:     rc,
		lr:     io.LimitReader(rc, limit),
		budget: b,
	}, true
}

type budgetTrackingReadCloser struct {
	rc     io.ReadCloser
	lr     io.Reader
	budget *sharedDecompressBudget
}

func (r *budgetTrackingReadCloser) Read(p []byte) (int, error) {
	n, err := r.lr.Read(p)
	if n > 0 {
		r.budget.remaining -= int64(n)
	}
	return n, err
}

func (r *budgetTrackingReadCloser) Close() error {
	return r.rc.Close()
}

func extractOOXMLAttachmentText(ext, ctype string, raw []byte) string {
	if !hasZipMagic(raw) {
		return ""
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(zr.File) == 0 || len(zr.File) > maxAttachmentZipEntries {
		return ""
	}

	kind := ext
	if kind == "" {
		switch ctype {
		case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
			kind = ".docx"
		case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
			kind = ".xlsx"
		case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
			kind = ".pptx"
		}
	}

	budget := &sharedDecompressBudget{remaining: MaxDecompressedAttachmentBytes}
	switch kind {
	case ".xlsx":
		return extractXLSXText(zr, budget)
	case ".docx":
		return extractDOCXOrPPTXText(zr, budget, isDOCXTextEntry)
	case ".pptx":
		return extractDOCXOrPPTXText(zr, budget, isPPTXTextEntry)
	default:
		return ""
	}
}

func isDOCXTextEntry(name string) bool {
	lower := strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	if !strings.HasPrefix(lower, "word/") || !strings.HasSuffix(lower, ".xml") {
		return false
	}
	base := path.Base(lower)
	return base == "document.xml" ||
		strings.HasPrefix(base, "header") ||
		strings.HasPrefix(base, "footer") ||
		base == "footnotes.xml" ||
		base == "endnotes.xml"
}

func isPPTXTextEntry(name string) bool {
	lower := strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	if !strings.HasSuffix(lower, ".xml") {
		return false
	}
	return strings.HasPrefix(lower, "ppt/slides/slide") ||
		strings.HasPrefix(lower, "ppt/notesslides/notesslide")
}

func extractDOCXOrPPTXText(zr *zip.Reader, budget *sharedDecompressBudget, matchFn func(string) bool) string {
	entries := make([]*zip.File, 0, 8)
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		if matchFn(zf.Name) {
			entries = append(entries, zf)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		// Prioritize word/document.xml first for .docx
		a := strings.ToLower(entries[i].Name)
		b := strings.ToLower(entries[j].Name)
		if a == "word/document.xml" && b != "word/document.xml" {
			return true
		}
		if b == "word/document.xml" && a != "word/document.xml" {
			return false
		}
		return a < b
	})

	var out strings.Builder
	runeCount := 0
	appendText := func(s string) bool {
		s = strings.TrimSpace(s)
		if s == "" {
			return true
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
			runeCount++
		}
		out.WriteString(s)
		runeCount += utf8.RuneCountInString(s)
		return runeCount < MaxAttachmentSearchTextRunes
	}

	for _, zf := range entries {
		if budget.remaining <= 0 || runeCount >= MaxAttachmentSearchTextRunes {
			break
		}
		rc, ok := budget.openLimited(zf)
		if !ok {
			continue
		}
		dec := xml.NewDecoder(rc)
		dec.Strict = false
		skipDepth := 0
		var seg strings.Builder
		for {
			tok, tErr := dec.Token()
			if tErr != nil {
				break
			}
			switch el := tok.(type) {
			case xml.StartElement:
				local := strings.ToLower(el.Name.Local)
				if local == "instrtext" || local == "deltext" {
					skipDepth++
					continue
				}
				if skipDepth > 0 {
					skipDepth++
					continue
				}
				switch local {
				case "p", "br", "tab", "tc", "tr":
					if seg.Len() > 0 {
						if !appendText(seg.String()) {
							seg.Reset()
							goto closeEntry
						}
						seg.Reset()
					}
				}
			case xml.EndElement:
				if skipDepth > 0 {
					skipDepth--
					continue
				}
				local := strings.ToLower(el.Name.Local)
				if local == "p" || local == "tc" || local == "tr" {
					if seg.Len() > 0 {
						if !appendText(seg.String()) {
							seg.Reset()
							goto closeEntry
						}
						seg.Reset()
					}
				}
			case xml.CharData:
				if skipDepth == 0 && len(el) > 0 {
					seg.Write(el)
					if seg.Len() >= 512 {
						if !appendText(seg.String()) {
							seg.Reset()
							goto closeEntry
						}
						seg.Reset()
					}
				}
			}
		}
		if seg.Len() > 0 {
			_ = appendText(seg.String())
		}
	closeEntry:
		_ = rc.Close()
	}

	return normalizeAndTruncateExtractedText(out.String(), MaxAttachmentSearchTextRunes)
}

func extractXLSXText(zr *zip.Reader, budget *sharedDecompressBudget) string {
	var sharedFile *zip.File
	var sheetFiles []*zip.File
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		lower := strings.ToLower(strings.ReplaceAll(zf.Name, "\\", "/"))
		switch {
		case lower == "xl/sharedstrings.xml":
			sharedFile = zf
		case strings.HasPrefix(lower, "xl/worksheets/sheet") && strings.HasSuffix(lower, ".xml"):
			sheetFiles = append(sheetFiles, zf)
		}
	}
	sort.Slice(sheetFiles, func(i, j int) bool {
		return strings.ToLower(sheetFiles[i].Name) < strings.ToLower(sheetFiles[j].Name)
	})

	const maxSharedStrings = 10000
	var sharedStrings []string
	if sharedFile != nil {
		if rc, ok := budget.openLimited(sharedFile); ok {
			dec := xml.NewDecoder(rc)
			dec.Strict = false
			inSI := false
			inT := false
			skipRPh := 0
			var curSI strings.Builder
			for len(sharedStrings) < maxSharedStrings {
				tok, err := dec.Token()
				if err != nil {
					break
				}
				switch el := tok.(type) {
				case xml.StartElement:
					local := strings.ToLower(el.Name.Local)
					if local == "rph" {
						skipRPh++
						continue
					}
					if skipRPh > 0 {
						skipRPh++
						continue
					}
					if local == "si" {
						inSI = true
						curSI.Reset()
					} else if inSI && local == "t" {
						inT = true
					}
				case xml.EndElement:
					if skipRPh > 0 {
						skipRPh--
						continue
					}
					local := strings.ToLower(el.Name.Local)
					if local == "t" {
						inT = false
					} else if local == "si" && inSI {
						inSI = false
						sharedStrings = append(sharedStrings, curSI.String())
					}
				case xml.CharData:
					if inSI && inT && skipRPh == 0 {
						curSI.Write(el)
					}
				}
			}
			_ = rc.Close()
		}
	}

	var out strings.Builder
	runeCount := 0
	usedShared := make([]bool, len(sharedStrings))
	appendCell := func(val string) bool {
		val = strings.TrimSpace(val)
		if val == "" {
			return true
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
			runeCount++
		}
		out.WriteString(val)
		runeCount += utf8.RuneCountInString(val)
		return runeCount < MaxAttachmentSearchTextRunes
	}

	for _, sf := range sheetFiles {
		if budget.remaining <= 0 || runeCount >= MaxAttachmentSearchTextRunes {
			break
		}
		rc, ok := budget.openLimited(sf)
		if !ok {
			continue
		}
		dec := xml.NewDecoder(rc)
		dec.Strict = false
		cellType := ""
		inCell := false
		inVal := false
		inInlineT := false
		var buf strings.Builder
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			switch el := tok.(type) {
			case xml.StartElement:
				local := strings.ToLower(el.Name.Local)
				switch local {
				case "c":
					inCell = true
					cellType = ""
					for _, attr := range el.Attr {
						if strings.EqualFold(attr.Name.Local, "t") {
							cellType = strings.ToLower(strings.TrimSpace(attr.Value))
							break
						}
					}
					buf.Reset()
				case "v":
					if inCell {
						inVal = true
						buf.Reset()
					}
				case "t":
					if inCell {
						inInlineT = true
					}
				}
			case xml.EndElement:
				local := strings.ToLower(el.Name.Local)
				switch local {
				case "v":
					if inCell && inVal {
						inVal = false
						rawVal := strings.TrimSpace(buf.String())
						if cellType == "s" {
							if idx, convErr := strconv.Atoi(rawVal); convErr == nil && idx >= 0 && idx < len(sharedStrings) {
								usedShared[idx] = true
								if !appendCell(sharedStrings[idx]) {
									goto closeSheet
								}
							}
						} else if cellType != "b" && cellType != "e" {
							if !appendCell(rawVal) {
								goto closeSheet
							}
						}
					}
				case "t":
					inInlineT = false
				case "c":
					if inCell && cellType == "inlinestr" && buf.Len() > 0 {
						if !appendCell(buf.String()) {
							goto closeSheet
						}
					}
					inCell = false
				}
			case xml.CharData:
				if inCell && (inVal || inInlineT) {
					buf.Write(el)
				}
			}
		}
	closeSheet:
		_ = rc.Close()
	}

	for i, s := range sharedStrings {
		if runeCount >= MaxAttachmentSearchTextRunes {
			break
		}
		if !usedShared[i] {
			if !appendCell(s) {
				break
			}
		}
	}

	return normalizeAndTruncateExtractedText(out.String(), MaxAttachmentSearchTextRunes)
}

// ============================================================
// Bounded Pure-Go PDF Text Extractor (FlateDecode + BT..ET)
// ============================================================

func extractPDFAttachmentText(raw []byte) string {
	headLen := len(raw)
	if headLen > 1024 {
		headLen = 1024
	}
	if !bytes.Contains(raw[:headLen], []byte("%PDF-")) {
		return ""
	}
	if isPDFEncrypted(raw) {
		return ""
	}

	var out strings.Builder
	runeCount := 0
	decompRemaining := int64(MaxDecompressedAttachmentBytes)
	streamsSeen := 0

	pos := 0
	for pos < len(raw) && streamsSeen < maxPDFStreamsToInspect && decompRemaining > 0 && runeCount < MaxAttachmentSearchTextRunes {
		relIdx := bytes.Index(raw[pos:], []byte("stream"))
		if relIdx < 0 {
			break
		}
		streamKwPos := pos + relIdx
		// Ensure "stream" is a standalone keyword (not "endstream" or identifier suffix).
		if streamKwPos > 0 && isPDFKeywordByte(raw[streamKwPos-1]) {
			pos = streamKwPos + 6
			continue
		}
		afterKw := streamKwPos + 6
		if afterKw >= len(raw) {
			break
		}
		dataStart := afterKw
		if raw[afterKw] == '\r' && afterKw+1 < len(raw) && raw[afterKw+1] == '\n' {
			dataStart = afterKw + 2
		} else if raw[afterKw] == '\n' {
			dataStart = afterKw + 1
		} else {
			pos = afterKw
			continue
		}

		endRel := bytes.Index(raw[dataStart:], []byte("endstream"))
		if endRel < 0 {
			break
		}
		dataEnd := dataStart + endRel
		pos = dataEnd + len("endstream")
		streamsSeen++

		dictBytes := findPrecedingPDFDict(raw, streamKwPos)
		if len(dictBytes) > 0 && pdfSkipStreamRegex.Match(dictBytes) {
			continue
		}
		if len(dictBytes) > 0 && pdfOtherFilterRegex.Match(dictBytes) {
			continue
		}

		streamSlice := trimTrailingStreamEOL(raw[dataStart:dataEnd])
		if len(streamSlice) == 0 {
			continue
		}

		var decoded []byte
		if len(dictBytes) > 0 && pdfFlateFilterRegex.Match(dictBytes) {
			var ok bool
			decoded, ok = decompressPDFFlateBounded(streamSlice, &decompRemaining)
			if !ok || len(decoded) == 0 {
				continue
			}
		} else {
			readCap := int64(len(streamSlice))
			if readCap > decompRemaining {
				readCap = decompRemaining
			}
			buf, err := io.ReadAll(io.LimitReader(bytes.NewReader(streamSlice), readCap))
			if err != nil || len(buf) == 0 {
				continue
			}
			decompRemaining -= int64(len(buf))
			decoded = buf
		}

		chunk := extractTextFromPDFContentStream(decoded, MaxAttachmentSearchTextRunes-runeCount)
		if chunk != "" {
			if out.Len() > 0 {
				out.WriteByte(' ')
				runeCount++
			}
			out.WriteString(chunk)
			runeCount += utf8.RuneCountInString(chunk)
		}
	}

	res := normalizeAndTruncateExtractedText(out.String(), MaxAttachmentSearchTextRunes)
	if res == "" || !isLikelyPrintableString(res) {
		return ""
	}
	return res
}

func isPDFKeywordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func isPDFEncrypted(raw []byte) bool {
	// Check trailer / tail region and header dictionaries outside binary stream bodies.
	if len(raw) <= 64<<10 {
		return pdfEncryptTokenRegex.Match(raw)
	}
	if pdfEncryptTokenRegex.Match(raw[:16<<10]) {
		return true
	}
	return pdfEncryptTokenRegex.Match(raw[len(raw)-(32<<10):])
}

func findPrecedingPDFDict(raw []byte, streamKwPos int) []byte {
	lookback := 1024
	start := streamKwPos - lookback
	if start < 0 {
		start = 0
	}
	window := raw[start:streamKwPos]
	endDict := bytes.LastIndex(window, []byte(">>"))
	if endDict < 0 {
		return nil
	}
	startDict := bytes.LastIndex(window[:endDict], []byte("<<"))
	if startDict < 0 {
		return window[:endDict+2]
	}
	return window[startDict : endDict+2]
}

func trimTrailingStreamEOL(b []byte) []byte {
	if len(b) >= 2 && b[len(b)-2] == '\r' && b[len(b)-1] == '\n' {
		return b[:len(b)-2]
	}
	if len(b) >= 1 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		return b[:len(b)-1]
	}
	return b
}

func decompressPDFFlateBounded(compressed []byte, remaining *int64) ([]byte, bool) {
	if *remaining <= 0 {
		return nil, false
	}
	limit := *remaining
	if zr, err := zlib.NewReader(bytes.NewReader(compressed)); err == nil {
		data, rErr := io.ReadAll(io.LimitReader(zr, limit))
		_ = zr.Close()
		if len(data) > 0 {
			*remaining -= int64(len(data))
			return data, true
		}
		if rErr == nil {
			return nil, true
		}
	}
	// Fallback to raw deflate for PDFs omitting the 2-byte zlib wrapper.
	fr := flate.NewReader(bytes.NewReader(compressed))
	data, _ := io.ReadAll(io.LimitReader(fr, limit))
	_ = fr.Close()
	if len(data) > 0 {
		*remaining -= int64(len(data))
		return data, true
	}
	return nil, false
}

type pdfTokenKind int

const (
	pdfTokWord pdfTokenKind = iota
	pdfTokString
	pdfTokNumber
	pdfTokArrayStart
	pdfTokArrayEnd
)

type pdfToken struct {
	kind pdfTokenKind
	str  string
	raw  []byte
	num  float64
}

func extractTextFromPDFContentStream(data []byte, maxRunes int) string {
	if len(data) == 0 || maxRunes <= 0 || !bytes.Contains(data, []byte("BT")) {
		return ""
	}
	var out strings.Builder
	runeCount := 0
	inTextObj := false

	writeSpaceIfNeeded := func() {
		s := out.String()
		if len(s) > 0 && s[len(s)-1] != ' ' {
			out.WriteByte(' ')
			runeCount++
		}
	}
	writeDecodedPDFString := func(rawStr []byte) {
		if runeCount >= maxRunes || len(rawStr) == 0 {
			return
		}
		decoded := decodePDFTextBytes(rawStr)
		if decoded == "" {
			return
		}
		out.WriteString(decoded)
		runeCount += utf8.RuneCountInString(decoded)
	}

	var lastStr []byte
	var hasLastStr bool
	var inArray bool
	var arrayItems []pdfToken

	i := 0
	n := len(data)
	for i < n && runeCount < maxRunes {
		tok, nextIdx, ok := nextPDFContentToken(data, i)
		if !ok {
			break
		}
		i = nextIdx

		if tok.kind == pdfTokWord {
			switch tok.str {
			case "BT":
				inTextObj = true
				hasLastStr = false
				inArray = false
				arrayItems = arrayItems[:0]
				writeSpaceIfNeeded()
				continue
			case "ET":
				inTextObj = false
				hasLastStr = false
				inArray = false
				arrayItems = arrayItems[:0]
				writeSpaceIfNeeded()
				continue
			}
		}

		if !inTextObj {
			continue
		}

		switch tok.kind {
		case pdfTokArrayStart:
			inArray = true
			arrayItems = arrayItems[:0]
		case pdfTokArrayEnd:
			inArray = false
		case pdfTokString:
			if inArray {
				if len(arrayItems) < 512 {
					arrayItems = append(arrayItems, tok)
				}
			} else {
				lastStr = tok.raw
				hasLastStr = true
			}
		case pdfTokNumber:
			if inArray && len(arrayItems) < 512 {
				arrayItems = append(arrayItems, tok)
			}
		case pdfTokWord:
			switch tok.str {
			case "Tj":
				if hasLastStr {
					writeDecodedPDFString(lastStr)
					hasLastStr = false
				}
			case "'", `"`:
				writeSpaceIfNeeded()
				if hasLastStr {
					writeDecodedPDFString(lastStr)
					hasLastStr = false
				}
			case "TJ":
				for _, item := range arrayItems {
					if runeCount >= maxRunes {
						break
					}
					if item.kind == pdfTokString {
						writeDecodedPDFString(item.raw)
					} else if item.kind == pdfTokNumber && item.num <= -120 {
						writeSpaceIfNeeded()
					}
				}
				arrayItems = arrayItems[:0]
			case "Td", "TD", "T*", "Tm":
				writeSpaceIfNeeded()
				hasLastStr = false
			default:
				hasLastStr = false
				if !inArray {
					arrayItems = arrayItems[:0]
				}
			}
		}
	}

	return strings.TrimSpace(whitespaceRegex.ReplaceAllString(out.String(), " "))
}

func isPDFSpace(b byte) bool {
	return b == 0x00 || b == 0x09 || b == 0x0A || b == 0x0C || b == 0x0D || b == 0x20
}

func isPDFDelim(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	default:
		return false
	}
}

func nextPDFContentToken(data []byte, pos int) (pdfToken, int, bool) {
	n := len(data)
	i := pos
	for i < n {
		if isPDFSpace(data[i]) {
			i++
			continue
		}
		// Skip % comments
		if data[i] == '%' {
			for i < n && data[i] != '\n' && data[i] != '\r' {
				i++
			}
			continue
		}
		break
	}
	if i >= n {
		return pdfToken{}, n, false
	}

	switch data[i] {
	case '[':
		return pdfToken{kind: pdfTokArrayStart}, i + 1, true
	case ']':
		return pdfToken{kind: pdfTokArrayEnd}, i + 1, true
	case '(':
		raw, next := parsePDFLiteralString(data, i+1)
		return pdfToken{kind: pdfTokString, raw: raw}, next, true
	case '<':
		if i+1 < n && data[i+1] == '<' {
			// Skip dictionary delimiter <<
			return pdfToken{kind: pdfTokWord, str: "<<"}, i + 2, true
		}
		raw, next := parsePDFHexString(data, i+1)
		return pdfToken{kind: pdfTokString, raw: raw}, next, true
	case '>':
		if i+1 < n && data[i+1] == '>' {
			return pdfToken{kind: pdfTokWord, str: ">>"}, i + 2, true
		}
		return pdfToken{kind: pdfTokWord, str: ">"}, i + 1, true
	case '/':
		// PDF Name object: consume until space or delimiter
		j := i + 1
		for j < n && !isPDFSpace(data[j]) && !isPDFDelim(data[j]) {
			j++
		}
		return pdfToken{kind: pdfTokWord, str: string(data[i:j])}, j, true
	case ')', '{', '}':
		return pdfToken{kind: pdfTokWord, str: string(data[i : i+1])}, i + 1, true
	default:
		j := i
		for j < n && !isPDFSpace(data[j]) && !isPDFDelim(data[j]) {
			j++
		}
		word := string(data[i:j])
		if num, err := strconv.ParseFloat(word, 64); err == nil {
			return pdfToken{kind: pdfTokNumber, num: num}, j, true
		}
		return pdfToken{kind: pdfTokWord, str: word}, j, true
	}
}

func parsePDFLiteralString(data []byte, start int) ([]byte, int) {
	var out bytes.Buffer
	depth := 1
	i := start
	n := len(data)
	for i < n && depth > 0 {
		ch := data[i]
		if ch == '\\' {
			i++
			if i >= n {
				break
			}
			esc := data[i]
			switch esc {
			case 'n':
				out.WriteByte('\n')
				i++
			case 'r':
				out.WriteByte('\r')
				i++
			case 't':
				out.WriteByte('\t')
				i++
			case 'b':
				out.WriteByte('\b')
				i++
			case 'f':
				out.WriteByte('\f')
				i++
			case '(', ')', '\\':
				out.WriteByte(esc)
				i++
			case '\r':
				i++
				if i < n && data[i] == '\n' {
					i++
				}
			case '\n':
				i++
			default:
				if esc >= '0' && esc <= '7' {
					val := int(esc - '0')
					i++
					for digits := 1; digits < 3 && i < n && data[i] >= '0' && data[i] <= '7'; digits++ {
						val = val*8 + int(data[i]-'0')
						i++
					}
					out.WriteByte(byte(val))
				} else {
					out.WriteByte(esc)
					i++
				}
			}
			continue
		}
		if ch == '(' {
			depth++
			out.WriteByte(ch)
			i++
			continue
		}
		if ch == ')' {
			depth--
			if depth > 0 {
				out.WriteByte(ch)
			}
			i++
			continue
		}
		out.WriteByte(ch)
		i++
	}
	return out.Bytes(), i
}

func parsePDFHexString(data []byte, start int) ([]byte, int) {
	var hexChars []byte
	i := start
	n := len(data)
	for i < n {
		ch := data[i]
		if ch == '>' {
			i++
			break
		}
		if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') {
			hexChars = append(hexChars, ch)
		}
		i++
	}
	if len(hexChars) == 0 {
		return nil, i
	}
	if len(hexChars)%2 == 1 {
		hexChars = append(hexChars, '0')
	}
	dst := make([]byte, len(hexChars)/2)
	if _, err := hex.Decode(dst, hexChars); err != nil {
		return nil, i
	}
	return dst, i
}

func decodePDFTextBytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		return cleanPDFRunes(decodeUTF16Bytes(b[2:], binary.BigEndian))
	}
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		return cleanPDFRunes(decodeUTF16Bytes(b[2:], binary.LittleEndian))
	}
	if utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 {
		return cleanPDFRunes(string(b))
	}
	// If even-length with alternating NUL high bytes, treat as UTF-16BE without BOM.
	if len(b) >= 4 && len(b)%2 == 0 && b[0] == 0x00 && b[1] >= 0x20 {
		return cleanPDFRunes(decodeUTF16Bytes(b, binary.BigEndian))
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		r := winAnsiOrPDFDocRune(c)
		if unicode.IsPrint(r) || r == ' ' || r == '\n' || r == '\t' {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func cleanPDFRunes(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' {
			sb.WriteByte(' ')
			continue
		}
		if unicode.IsPrint(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func winAnsiOrPDFDocRune(b byte) rune {
	switch b {
	case 0x80:
		return '€'
	case 0x85:
		return '…'
	case 0x91:
		return '‘'
	case 0x92:
		return '’'
	case 0x93:
		return '“'
	case 0x94:
		return '”'
	case 0x95:
		return '•'
	case 0x96:
		return '–'
	case 0x97:
		return '—'
	case 0x99:
		return '™'
	default:
		return rune(b)
	}
}
