package attachmentstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"io/fs"
	"net/http"
	"os"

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
	buf := make([]byte, blockSize)
	for offset := int64(0); offset < p.Size; offset += blockSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		block := buf[:min(blockSize, p.Size-offset)]
		if _, err := io.ReadFull(f, block); err != nil {
			return nil, err
		}
		if offset == 0 {
			p.Type = http.DetectContentType(block)
			if bytes.HasPrefix(block, []byte("PK\x05\x06")) {
				p.Type = "application/zip"
			}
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
