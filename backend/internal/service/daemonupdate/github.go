package daemonupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/aoagents/agent-orchestrator/backend/internal/process"
)

type fetchFunc func(context.Context, string, bool, io.Writer) error

// Use only the service user's github.com CLI session, or explicitly anonymous
// HTTPS. Asset URLs in release metadata never reach either program.
func github(public bool) fetchFunc {
	return func(ctx context.Context, suffix string, asset bool, out io.Writer) error {
		path := "repos/" + publisher + "/releases" + suffix
		accept := "Accept: application/vnd.github+json"
		if asset {
			accept = "Accept: application/octet-stream"
		}
		var cmd *exec.Cmd
		if public {
			cmd = process.CommandContext(ctx, "curl", "-q", "-fsSL", "--proto", "=https", "--proto-redir", "=https", "-H", accept, "https://api.github.com/"+path)
		} else {
			cmd = process.CommandContext(ctx, "gh", "api", path, "--hostname", "github.com", "-H", accept)
		}
		cmd.Stdout = out
		return cmd.Run()
	}
}

type limitedWriter struct {
	writer    io.Writer
	remaining int64
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("oversized release asset")
	}
	w.remaining -= int64(len(p))
	return w.writer.Write(p)
}

type release struct {
	ID                int64
	Tag               string `json:"tag_name"`
	Draft, Prerelease *bool
	Immutable         bool
}
type asset struct {
	ID                  int64
	Name, State, Digest string
}

func pages[T any](ctx context.Context, fetch fetchFunc, path string) ([]T, error) {
	var all []T
	for page := 1; page <= 100; page++ {
		var data bytes.Buffer
		if err := fetch(ctx, fmt.Sprintf("%s?per_page=100&page=%d", path, page), false, &limitedWriter{&data, 16 << 20}); err != nil {
			return nil, err
		}
		var rows []T
		if json.Unmarshal(data.Bytes(), &rows) != nil || rows == nil || len(rows) > 100 {
			return nil, ErrInvalid
		}
		all = append(all, rows...)
		if len(rows) < 100 {
			return all, nil
		}
	}
	return nil, ErrInvalid
}

type selection struct {
	offer  Offer
	feed   []byte
	assets map[string]int64
}

func resolve(ctx context.Context, fetch fetchFunc) (selection, error) {
	releases, err := pages[release](ctx, fetch, "")
	if err != nil {
		return selection{}, err
	}
	seen := map[string]bool{}
	var candidates []release
	for _, r := range releases {
		if !r.Immutable || !stable(r.Tag) || r.Draft == nil || *r.Draft || r.Prerelease == nil || *r.Prerelease {
			continue
		}
		if seen[r.Tag] || r.ID <= 0 {
			return selection{}, ErrInvalid
		}
		seen[r.Tag] = true
		candidates = append(candidates, r)
	}
	sort.Slice(candidates, func(i, j int) bool { return semver.Compare(candidates[i].Tag, candidates[j].Tag) > 0 })
	for _, r := range candidates {
		assets, err := pages[asset](ctx, fetch, fmt.Sprintf("/%d/assets", r.ID))
		if err != nil {
			return selection{}, err
		}
		ids := map[string]int64{}
		digests := map[string]string{}
		for _, a := range assets {
			if a.Name != feedName && !strings.HasPrefix(a.Name, "ao-daemon-") {
				continue
			}
			if a.ID <= 0 || ids[a.Name] != 0 || a.State != "uploaded" {
				return selection{}, ErrInvalid
			}
			ids[a.Name] = a.ID
			digests[a.Name] = a.Digest
		}
		if ids[feedName] == 0 {
			continue
		}
		var data bytes.Buffer
		if err := fetch(ctx, fmt.Sprintf("/assets/%d", ids[feedName]), true, &limitedWriter{&data, 1 << 20}); err != nil {
			return selection{}, err
		}
		var f Feed
		if digests[feedName] != fmt.Sprintf("sha256:%x", sha256.Sum256(data.Bytes())) || json.Unmarshal(data.Bytes(), &f) != nil {
			return selection{}, ErrInvalid
		}
		o, err := f.selectTarget(r.Tag)
		if errors.Is(err, errAPI) {
			continue
		}
		if err != nil || digests[o.archive()] != "sha256:"+o.SHA256 || ids[o.archive()] == 0 || ids[o.archive()+".sha256"] == 0 || ids[o.stem()+".manifest.json"] == 0 {
			return selection{}, ErrInvalid
		}
		return selection{o, data.Bytes(), ids}, nil
	}
	return selection{}, nil
}

func (b *bare) Check(ctx context.Context) (Offer, error) {
	sel, err := resolve(ctx, b.fetch)
	return sel.offer, err
}

var errDownload = errors.New("release download failed")

// Keep raw filesystem paths and subprocess output on the host.
func stageFailure(err error) string {
	var pathErr *os.PathError
	switch {
	case errors.Is(err, ErrConflict):
		return "The published release changed. Check for updates again before retrying."
	case errors.Is(err, context.DeadlineExceeded):
		return "Release staging timed out. Check host connectivity and disk performance."
	case errors.As(err, &pathErr):
		return "Cannot write staging files. Check disk space and installation permissions."
	case errors.Is(err, errDownload):
		return "Release download failed. Check GitHub access and release assets on the host."
	default:
		return "Release metadata or archive verification failed. Check the published files and installed verifier."
	}
}

func (b *bare) download(ctx context.Context, o Offer, tx string) error {
	sel, err := resolve(ctx, b.fetch)
	if err != nil {
		if errors.Is(err, ErrInvalid) {
			return err
		}
		return errors.Join(errDownload, err)
	}
	if sel.offer != o {
		return ErrConflict
	}
	dir := b.stageDir(tx)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, feedName), sel.feed, 0600); err != nil {
		return err
	}
	for _, name := range []string{o.stem() + ".manifest.json", o.archive() + ".sha256", o.archive()} {
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		limit := int64(1 << 20)
		if name == o.archive() {
			limit = o.Size
		}
		w := &limitedWriter{file, limit}
		err = b.fetch(ctx, fmt.Sprintf("/assets/%d", sel.assets[name]), true, w)
		if err = errors.Join(err, file.Close()); err != nil {
			return errors.Join(errDownload, err)
		}
		if name == o.archive() && w.remaining != 0 {
			return ErrInvalid
		}
	}
	return nil
}

func (b *bare) Stage(ctx context.Context, o Offer, tx string) error {
	if err := b.download(ctx, o, tx); err != nil {
		return err
	}
	// Load the installed verifier, never Python from the downloaded archive.
	return process.CommandContext(ctx, b.python, "-I", "-c", verifyDownload, b.install, filepath.Join(b.stageDir(tx), o.archive()), o.Tag, o.SHA256, b.current.Tag, target).Run()
}

const verifyDownload = `
import sys
from pathlib import Path
sys.path.insert(0,sys.argv[1])
from release_feed import verify_daemon_download
verify_daemon_download(Path(sys.argv[2]), *sys.argv[3:6], target=sys.argv[6])
`
