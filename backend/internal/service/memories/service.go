// Package memories manages explicitly configured Markdown collections on the daemon host.
package memories

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/memory"
)

// MaxFileBytes bounds both edited files and the standing-context index.
const MaxFileBytes = memory.MaxIndexBytes

// SyncInterval is the interval between automatic backup attempts.
const SyncInterval = 5 * time.Minute

// Config supplies the current host memory folder.
type Config interface {
	MemoryDirectory(context.Context) (string, error)
}

// Projects supplies project folder overrides and the active project registry.
type Projects interface {
	GetProject(context.Context, string) (domain.ProjectRecord, bool, error)
	ListProjects(context.Context) ([]domain.ProjectRecord, error)
}

// Collection describes the resolved collection and its latest backup outcome.
type Collection struct {
	Directory  string
	Scope      string
	Files      []string
	Repository bool
	SyncError  string
	LastSync   string
}

// File is a Markdown document with a content revision for optimistic writes.
type File struct{ Path, Content, Revision string }
type rootState struct {
	mu                  sync.Mutex
	lastSync, syncError string
}

// Service serializes editor and sync operations for each physical memory root.
type Service struct {
	config   Config
	projects Projects
	mu       sync.Mutex
	roots    map[string]*rootState
}

// New creates a manager without accessing or changing configured folders.
func New(config Config, projects Projects) *Service {
	return &Service{config: config, projects: projects, roots: make(map[string]*rootState)}
}
func (s *Service) state(directory string) *rootState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.roots[directory] == nil {
		s.roots[directory] = &rootState{}
	}
	return s.roots[directory]
}
func canonical(directory string) (string, error) {
	if err := memory.ValidateDirectory(directory); err != nil {
		return "", apierr.Invalid("MEMORY_DIRECTORY_INVALID", err.Error(), nil)
	}
	resolved, err := filepath.EvalSymlinks(directory)
	return resolved, err
}
func (s *Service) resolve(ctx context.Context, projectID string) (string, string, error) {
	host, err := s.config.MemoryDirectory(ctx)
	if err != nil {
		return "", "", err
	}
	directory, scope := host, "host"
	if projectID != "" {
		project, ok, err := s.projects.GetProject(ctx, projectID)
		if err != nil {
			return "", "", err
		}
		if !ok {
			return "", "", apierr.NotFound("PROJECT_NOT_FOUND", "Project not found")
		}
		if project.Config.MemoryDirectory != "" {
			directory = project.Config.MemoryDirectory
		}
		if directory != host {
			scope = "project"
		}
	}
	if directory == "" {
		return "", scope, nil
	}
	resolved, err := canonical(directory)
	if err != nil {
		return "", "", err
	}
	if scope == "project" && host != "" {
		if hostRoot, err := canonical(host); err == nil && hostRoot == resolved {
			scope = "host"
		}
	}
	return resolved, scope, nil
}
func (s *Service) open(ctx context.Context, projectID, expectedRoot string, write bool) (*os.Root, string, *rootState, error) {
	directory, scope, err := s.resolve(ctx, projectID)
	if err != nil {
		return nil, "", nil, err
	}
	if directory == "" {
		return nil, "", nil, apierr.Invalid("MEMORY_DIRECTORY_REQUIRED", "Configure a memory folder first", nil)
	}
	if write && projectID != "" && scope == "host" {
		return nil, "", nil, apierr.Conflict("MEMORY_HOST_SCOPE", "Edit this shared collection in host settings", nil)
	}
	if expectedRoot != "" && directory != expectedRoot {
		return nil, "", nil, apierr.Conflict("MEMORY_ROOT_CHANGED", "The memory folder changed. Reopen the editor before saving", nil)
	}
	state := s.state(directory)
	state.mu.Lock()
	if err := ctx.Err(); err != nil {
		state.mu.Unlock()
		return nil, "", nil, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		state.mu.Unlock()
		return nil, "", nil, err
	}
	return root, scope, state, nil
}
func closeRoot(root *os.Root, state *rootState) { _ = root.Close(); state.mu.Unlock() }

func validPath(name string) error {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00\r\n") || !strings.EqualFold(path.Ext(name), ".md") {
		return apierr.Invalid("MEMORY_PATH_INVALID", "Use a relative Markdown file path", nil)
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			return apierr.Invalid("MEMORY_PATH_INVALID", "Hidden paths are not memory files", nil)
		}
	}
	return nil
}

// Root confines all file operations even if a directory is concurrently replaced.
// Reject links as well, so editing one memory never silently changes another.
func checkPath(root *os.Root, name string) error {
	if err := validPath(name); err != nil {
		return err
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		info, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if errors.Is(err, os.ErrNotExist) && i == len(parts)-1 {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || (i == len(parts)-1 && !info.Mode().IsRegular()) {
			return apierr.Invalid("MEMORY_PATH_INVALID", "Memory files must be regular files without symbolic links", nil)
		}
	}
	return nil
}
func read(root *os.Root, name string) (File, error) {
	if err := checkPath(root, name); err != nil {
		return File{}, err
	}
	f, err := root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return File{}, apierr.NotFound("MEMORY_NOT_FOUND", "Memory file no longer exists")
	}
	if err != nil {
		return File{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return File{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxFileBytes {
		return File{}, apierr.Invalid("MEMORY_FILE_INVALID", "Memory files must be regular UTF-8 files of at most 256 KiB", nil)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return File{}, err
	}
	if len(data) > MaxFileBytes || !utf8.Valid(data) {
		return File{}, apierr.Invalid("MEMORY_FILE_INVALID", "Memory files must be UTF-8 text of at most 256 KiB", nil)
	}
	sum := sha256.Sum256(data)
	return File{Path: name, Content: string(data), Revision: hex.EncodeToString(sum[:])}, nil
}
func fileNames(ctx context.Context, root *os.Root) ([]string, error) {
	names := []string{}
	count := 0
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		count++
		if count > 10000 {
			return apierr.Invalid("MEMORY_COLLECTION_TOO_LARGE", "Memory collection exceeds 10,000 entries", nil)
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && validPath(name) == nil {
			names = append(names, name)
		}
		return nil
	})
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == "MEMORY.md") != (names[j] == "MEMORY.md") {
			return names[i] == "MEMORY.md"
		}
		return names[i] < names[j]
	})
	return names, err
}

// Collection lists visible Markdown files and resolves host/project ownership.
func (s *Service) Collection(ctx context.Context, projectID string) (Collection, error) {
	directory, scope, err := s.resolve(ctx, projectID)
	if err != nil {
		return Collection{}, err
	}
	if directory == "" {
		return Collection{Scope: scope, Files: []string{}}, nil
	}
	root, scope, state, err := s.open(ctx, projectID, directory, false)
	if err != nil {
		return Collection{}, err
	}
	defer closeRoot(root, state)
	names, err := fileNames(ctx, root)
	if err != nil {
		return Collection{}, err
	}
	repo := repository(ctx, directory)
	return Collection{Directory: directory, Scope: scope, Files: names, Repository: repo, SyncError: state.syncError, LastSync: state.lastSync}, nil
}

// Read returns a bounded regular Markdown file from the configured root.
func (s *Service) Read(ctx context.Context, projectID, directory, name string) (File, error) {
	root, _, state, err := s.open(ctx, projectID, directory, false)
	if err != nil {
		return File{}, err
	}
	defer closeRoot(root, state)
	return read(root, name)
}
func checkRevision(root *os.Root, name, revision string) error {
	current, err := read(root, name)
	var apiError *apierr.Error
	if errors.As(err, &apiError) && apiError.Code == "MEMORY_NOT_FOUND" && revision == "" {
		return nil
	}
	if err != nil {
		return err
	}
	if revision == "" || current.Revision != revision {
		return apierr.Conflict("MEMORY_CHANGED", "This file changed on disk. Reopen it before saving or deleting; your draft has been kept", nil)
	}
	return nil
}

// Save explicitly creates or replaces a file after checking its opened revision.
func (s *Service) Save(ctx context.Context, projectID, directory, name, content, revision string) (File, error) {
	if directory == "" {
		return File{}, apierr.Invalid("MEMORY_ROOT_REQUIRED", "The opened memory folder is required", nil)
	}
	if len(content) > MaxFileBytes || !utf8.ValidString(content) {
		return File{}, apierr.Invalid("MEMORY_FILE_INVALID", "Memory files must be UTF-8 text of at most 256 KiB", nil)
	}
	root, _, state, err := s.open(ctx, projectID, directory, true)
	if err != nil {
		return File{}, err
	}
	defer closeRoot(root, state)
	if err := checkRevision(root, name, revision); err != nil {
		return File{}, err
	}
	// A same-directory temporary file keeps readers from seeing a partial write.
	temp := path.Join(path.Dir(name), fmt.Sprintf(".memory-%d", time.Now().UnixNano()))
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return File{}, err
	}
	defer func() { _ = root.Remove(temp) }()
	if revision != "" {
		info, err := root.Stat(name)
		if err != nil {
			_ = f.Close()
			return File{}, err
		}
		if err := f.Chmod(info.Mode().Perm()); err != nil {
			_ = f.Close()
			return File{}, err
		}
	}
	_, writeErr := f.WriteString(content)
	closeErr := f.Close()
	if writeErr != nil {
		return File{}, writeErr
	}
	if closeErr != nil {
		return File{}, closeErr
	}
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	if err := checkRevision(root, name, revision); err != nil {
		return File{}, err
	}
	// Hard-link publication gives create its no-overwrite guarantee.
	if revision == "" {
		err = root.Link(temp, name)
	} else {
		err = root.Rename(temp, name)
	}
	if err != nil {
		return File{}, err
	}
	return read(root, name)
}

// Delete removes only the file revision the user has opened.
func (s *Service) Delete(ctx context.Context, projectID, directory, name, revision string) error {
	if directory == "" || revision == "" {
		return apierr.Invalid("MEMORY_REVISION_REQUIRED", "The opened folder and file revision are required", nil)
	}
	root, _, state, err := s.open(ctx, projectID, directory, true)
	if err != nil {
		return err
	}
	defer closeRoot(root, state)
	if err := checkRevision(root, name, revision); err != nil {
		return err
	}
	return root.Remove(name)
}
