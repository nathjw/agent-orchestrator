// Package scmtoken resolves provider credentials for SCM and issue trackers.
package scmtoken

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
)

type Source interface {
	Token(context.Context) (string, error)
}

// EnvCLI reads the environment on each request and caches only successful
// CLI lookups. Each provider instance owns a separate cache.
type EnvCLI struct {
	EnvVars    []string
	Run        func(context.Context) (string, error)
	ErrNoToken error
	Timeout    time.Duration

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

// EnvToken lets startup check for credentials without running a command.
func (s *EnvCLI) EnvToken() string {
	for _, name := range s.EnvVars {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

func (s *EnvCLI) Token(ctx context.Context) (string, error) {
	if token := s.EnvToken(); token != "" {
		return token, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.token != "" && now.Before(s.expiresAt) {
		return s.token, nil
	}
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}
	out, err := s.Run(ctx)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(out)
	if token == "" {
		return "", s.ErrNoToken
	}
	s.token = token
	s.expiresAt = now.Add(5 * time.Minute)
	return token, nil
}

// InvalidateToken forces the next fallback to pick up rotated credentials.
func (s *EnvCLI) InvalidateToken() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = ""
	s.expiresAt = time.Time{}
}
