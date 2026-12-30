package attachmentstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Preview owns a canonical descriptor until Close. Verify the entire selection
// before committing any headers, then recheck each block before releasing it.
// This also prevents in-place changes between passes from reaching a reader.
type Preview struct {
	file        *os.File
	blocks      [][sha256.Size]byte
	Size        int64
	Fingerprint string
	Type        string
	UTF8Text    bool
}

const blockSize = 64 << 10

func (p *Preview) Close() { _ = p.file.Close() }

func (p *Preview) Write(ctx context.Context, w io.Writer) error {
	buf := make([]byte, blockSize)
	for i, want := range p.blocks {
		if err := ctx.Err(); err != nil {
			return err
		}
		offset := int64(i) * blockSize
		block := buf[:min(blockSize, p.Size-offset)]
		if _, err := p.file.ReadAt(block, offset); err != nil {
			return err
		}
		if sha256.Sum256(block) != want {
			return fs.ErrInvalid
		}
		if _, err := w.Write(block); err != nil {
			return err
		}
	}
	return nil
}

// Match the Android reader's document check after any leading comments.
// The HTTP sniffer alone treats a Markdown comment as HTML and "BMI" as BMP.
var htmlDocument = regexp.MustCompile(`(?i)^<(?:!doctype\s+html|html|head|body|script|iframe|object|embed|frameset|meta|title|link|style)\b`)

func textCandidate(saved domain.WorkQueueAttachment, prefix []byte, detected string) bool {
	mime, _, _ := strings.Cut(strings.ToLower(saved.MimeType), ";")
	mime = strings.TrimSpace(mime)
	ext := strings.ToLower(path.Ext(saved.Name))
	switch ext {
	case ".html", ".htm", ".mhtml", ".xhtml", ".svg", ".svgz":
		return false
	}
	if mime == "text/html" || mime == "application/xhtml+xml" || mime == "image/svg+xml" {
		return false
	}
	for {
		prefix = bytes.TrimLeftFunc(prefix, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' })
		switch {
		case bytes.HasPrefix(prefix, []byte("<!--")):
			_, rest, closed := bytes.Cut(prefix[4:], []byte("-->"))
			if !closed {
				return false
			}
			prefix = rest
		case len(prefix) >= 5 && bytes.EqualFold(prefix[:5], []byte("<?xml")):
			_, rest, closed := bytes.Cut(prefix[5:], []byte("?>"))
			if !closed {
				return false
			}
			prefix = rest
		default:
			if htmlDocument.Match(prefix) || strings.HasPrefix(http.DetectContentType(prefix), "text/html") {
				return false
			}
			return strings.HasPrefix(mime, "text/") || ext == ".md" || ext == ".markdown" || ext == ".csv" ||
				detected == "text/plain; charset=utf-8" || detected == "text/xml; charset=utf-8"
		}
	}
}

func (s *Store) OpenPreview(ctx context.Context, id domain.SessionID, name string, saved domain.WorkQueueAttachment) (*Preview, error) {
	if saved.Bytes <= 0 || saved.Bytes > MaxFileBytes {
		return nil, fs.ErrInvalid
	}
	f, info, err := s.Open(ctx, id, name)
	if err != nil {
		return nil, err
	}
	p := &Preview{file: f, Size: saved.Bytes}
	ok := false
	defer func() {
		if !ok {
			p.Close()
		}
	}()
	if info.Size() != p.Size {
		return nil, fs.ErrInvalid
	}
	digest := sha256.New()
	// Carry at most one incomplete scalar between blocks. Validate text in
	// the digest pass without changing the block boundaries used by Write.
	buf := make([]byte, blockSize+utf8.UTFMax)
	carry := 0
	for offset := int64(0); offset < p.Size; offset += blockSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		block := buf[utf8.UTFMax:][:min(blockSize, p.Size-offset)]
		if _, err := io.ReadFull(f, block); err != nil {
			return nil, err
		}
		if offset == 0 {
			p.Type = http.DetectContentType(block)
			if bytes.HasPrefix(block, []byte("PK\x05\x06")) {
				p.Type = "application/zip"
			}
			p.UTF8Text = textCandidate(saved, block, p.Type)
		}
		if p.UTF8Text {
			text := buf[utf8.UTFMax-carry : utf8.UTFMax+len(block)]
			end := len(text)
			if offset+int64(len(block)) < p.Size {
				last := end - 1
				for last > end-utf8.UTFMax && !utf8.RuneStart(text[last]) {
					last--
				}
				if !utf8.FullRune(text[last:]) {
					end = last
				}
			}
			p.UTF8Text = bytes.IndexByte(text, 0) < 0 && utf8.Valid(text[:end])
			carry = len(text) - end
			copy(buf[utf8.UTFMax-carry:], text[end:])
		}
		digest.Write(block)
		p.blocks = append(p.blocks, sha256.Sum256(block))
	}
	if n, err := f.Read(buf[:1]); n != 0 || err != io.EOF {
		return nil, fs.ErrInvalid
	}
	p.Fingerprint, ok = saved.VerifiedDigest([sha256.Size]byte(digest.Sum(nil)))
	if !ok {
		return nil, fs.ErrInvalid
	}
	return p, nil
}
