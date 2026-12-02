package owner

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"fennec/internal/board"
)

// maxFilePromptBytes caps how much extracted text from one non-image file
// attachment is inlined into the owner agent's user message.
const maxFilePromptBytes = 32 << 10

const maxZipListingEntries = 200

// formatFileAttachment renders a non-image channel attachment for the owner
// agent prompt: metadata + exact path on disk + bounded readable content
// (plain text, extracted PDF text, or zip entry listing).
func formatFileAttachment(path string, a board.Attachment, data []byte) string {
	header := fmt.Sprintf("file %s (%s, %s, %d bytes, path: %s)", a.ID, a.Name, a.MediaType, a.Size, path)
	ext := strings.ToLower(filepath.Ext(a.Name))
	switch {
	case a.MediaType == "application/pdf" || ext == ".pdf":
		text := extractPDFText(path, data)
		if text == "" {
			return header + "\n(no extractable text in PDF; forward id " + a.ID + " to a thread agent to inspect the file)"
		}
		return header + ":\n" + boundPromptText(text, path)
	case a.MediaType == "application/zip" || ext == ".zip":
		if listing := formatZipListing(data); listing != "" {
			return header + ":\n" + listing
		}
		return header + "\n(zip archive; forward id " + a.ID + " to a thread agent to inspect the file)"
	case isTextFile(a.MediaType, data):
		return header + ":\n" + boundPromptText(string(data), path)
	default:
		return header + "\n(binary file; forward id " + a.ID + " to a thread agent to inspect the file)"
	}
}

func isTextFile(mediaType string, data []byte) bool {
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return false
	}
	if strings.HasPrefix(mediaType, "text/") {
		return true
	}
	switch mediaType {
	case "application/json", "application/x-ndjson", "application/yaml", "application/toml",
		"application/xml", "application/sql", "application/javascript", "application/typescript",
		"application/x-sh", "application/x-shellscript":
		return true
	}
	// Fallback: accept valid UTF-8 with no NUL bytes and mostly printable runes.
	sample := data
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	control := 0
	for _, b := range sample {
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
			control++
		}
	}
	return len(sample) > 0 && control*20 < len(sample)
}

func boundPromptText(text, path string) string {
	text = strings.TrimRight(text, "\r\n")
	if len(text) <= maxFilePromptBytes {
		return text
	}
	cut := maxFilePromptBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + fmt.Sprintf("\n… (truncated at %d bytes; full file at %s)", cut, path)
}

func formatZipListing(data []byte) string {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("zip entries:\n")
	limit := min(len(r.File), maxZipListingEntries)
	for i := 0; i < limit; i++ {
		f := r.File[i]
		fmt.Fprintf(&b, "- %s (%d bytes)\n", f.Name, f.UncompressedSize64)
	}
	if len(r.File) > limit {
		fmt.Fprintf(&b, "… (%d more entries)\n", len(r.File)-limit)
	}
	return strings.TrimRight(b.String(), "\n")
}

// extractPDFText extracts readable text from a PDF file. It uses pdftotext
// when installed, and falls back to a pure-Go stream/text parser.
func extractPDFText(path string, data []byte) string {
	if path != "" {
		if bin, err := exec.LookPath("pdftotext"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			out, err := exec.CommandContext(ctx, bin, "-layout", path, "-").Output()
			cancel()
			if err == nil {
				if text := cleanExtractedText(string(out)); text != "" {
					return text
				}
			}
		}
	}
	return cleanExtractedText(extractPDFTextPureGo(data))
}

func cleanExtractedText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.TrimSpace(s)
}

// extractPDFTextPureGo scans uncompressed and FlateDecode PDF content streams
// for text-showing operators (Tj, TJ, ', ").
func extractPDFTextPureGo(data []byte) string {
	var parts []string
	appendFrom := func(content []byte) {
		if t := parsePDFTextOperators(content); t != "" {
			parts = append(parts, t)
		}
	}
	// Scan every stream...endstream block; try zlib inflate first, else raw.
	pos := 0
	for {
		idx := bytes.Index(data[pos:], []byte("stream"))
		if idx < 0 {
			break
		}
		start := pos + idx + len("stream")
		// PDF requires EOL (\r\n or \n) right after "stream".
		if start < len(data) && data[start] == '\r' && start+1 < len(data) && data[start+1] == '\n' {
			start += 2
		} else if start < len(data) && data[start] == '\n' {
			start++
		} else {
			pos = start
			continue
		}
		endRel := bytes.Index(data[start:], []byte("endstream"))
		if endRel < 0 {
			break
		}
		raw := bytes.TrimRight(data[start:start+endRel], "\r\n")
		pos = start + endRel + len("endstream")
		if len(raw) == 0 {
			continue
		}
		if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
			inflated, err := io.ReadAll(io.LimitReader(zr, 2<<20))
			zr.Close()
			if err == nil && len(inflated) > 0 {
				appendFrom(inflated)
				continue
			}
		}
		appendFrom(raw)
	}
	return strings.Join(parts, "\n")
}

// parsePDFTextOperators extracts text strings passed to Tj, TJ, ', or " inside
// a PDF content stream.
func parsePDFTextOperators(stream []byte) string {
	if !bytes.Contains(stream, []byte("Tj")) && !bytes.Contains(stream, []byte("TJ")) && !bytes.Contains(stream, []byte("BT")) {
		return ""
	}
	var out strings.Builder
	var stack []string
	var arrayParts []string
	inArray := false

	i := 0
	n := len(stream)
	for i < n {
		c := stream[i]
		// Skip whitespace and comments.
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0 {
			i++
			continue
		}
		if c == '%' {
			for i < n && stream[i] != '\n' && stream[i] != '\r' {
				i++
			}
			continue
		}
		switch c {
		case '(':
			s, next := readPDFLiteralString(stream, i)
			i = next
			if inArray {
				arrayParts = append(arrayParts, s)
			} else {
				stack = append(stack, s)
			}
		case '<':
			if i+1 < n && stream[i+1] == '<' {
				// Dictionary start <<
				i += 2
				continue
			}
			s, next := readPDFHexString(stream, i)
			i = next
			if inArray {
				arrayParts = append(arrayParts, s)
			} else {
				stack = append(stack, s)
			}
		case '[':
			inArray = true
			arrayParts = arrayParts[:0]
			i++
		case ']':
			if inArray {
				stack = append(stack, strings.Join(arrayParts, ""))
				arrayParts = arrayParts[:0]
				inArray = false
			}
			i++
		default:
			start := i
			for i < n && !isPDFDelimiter(stream[i]) {
				i++
			}
			if i == start {
				i++
				continue
			}
			tok := string(stream[start:i])
			switch tok {
			case "Tj", "TJ":
				if len(stack) > 0 {
					text := stack[len(stack)-1]
					if text != "" {
						out.WriteString(text)
					}
					stack = stack[:0]
				}
			case "'", "\"":
				if len(stack) > 0 {
					text := stack[len(stack)-1]
					if out.Len() > 0 {
						out.WriteByte('\n')
					}
					out.WriteString(text)
					stack = stack[:0]
				}
			case "T*", "TD", "Td", "ET":
				if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
					out.WriteByte('\n')
				}
				stack = stack[:0]
			case "BT":
				stack = stack[:0]
			default:
				// Numeric spacing adjustment inside TJ array: large negative
				// values represent word spaces.
				if inArray {
					if v, err := strconv.ParseFloat(tok, 64); err == nil && v <= -180 {
						arrayParts = append(arrayParts, " ")
					}
				}
			}
		}
	}
	return strings.TrimSpace(out.String())
}

func isPDFDelimiter(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '\f', 0, '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func readPDFLiteralString(data []byte, start int) (string, int) {
	var buf bytes.Buffer
	depth := 0
	i := start
	for i < len(data) {
		c := data[i]
		if c == '(' {
			if depth > 0 {
				buf.WriteByte(c)
			}
			depth++
			i++
			continue
		}
		if c == ')' {
			depth--
			i++
			if depth == 0 {
				break
			}
			buf.WriteByte(c)
			continue
		}
		if c == '\\' && i+1 < len(data) {
			i++
			esc := data[i]
			switch esc {
			case 'n':
				buf.WriteByte('\n')
			case 'r':
				buf.WriteByte('\r')
			case 't':
				buf.WriteByte('\t')
			case 'b':
				buf.WriteByte('\b')
			case 'f':
				buf.WriteByte('\f')
			case '(', ')', '\\':
				buf.WriteByte(esc)
			case '\r':
				if i+1 < len(data) && data[i+1] == '\n' {
					i++
				}
			case '\n':
			default:
				if esc >= '0' && esc <= '7' {
					val := int(esc - '0')
					for k := 0; k < 2 && i+1 < len(data) && data[i+1] >= '0' && data[i+1] <= '7'; k++ {
						i++
						val = val*8 + int(data[i]-'0')
					}
					buf.WriteByte(byte(val))
				} else {
					buf.WriteByte(esc)
				}
			}
			i++
			continue
		}
		buf.WriteByte(c)
		i++
	}
	return decodePDFBytes(buf.Bytes()), i
}

func readPDFHexString(data []byte, start int) (string, int) {
	i := start + 1
	var hexDigits []byte
	for i < len(data) && data[i] != '>' {
		c := data[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			hexDigits = append(hexDigits, c)
		}
		i++
	}
	if i < len(data) && data[i] == '>' {
		i++
	}
	if len(hexDigits)%2 == 1 {
		hexDigits = append(hexDigits, '0')
	}
	raw := make([]byte, len(hexDigits)/2)
	if _, err := hex.Decode(raw, hexDigits); err != nil {
		return "", i
	}
	return decodePDFBytes(raw), i
}

func decodePDFBytes(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		u16 := make([]uint16, 0, (len(raw)-2)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			u16 = append(u16, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
		return string(utf16.Decode(u16))
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	var b strings.Builder
	for _, c := range raw {
		if c >= 0x20 && c < 0x7f || c == '\n' || c == '\t' {
			b.WriteByte(c)
		}
	}
	return b.String()
}
