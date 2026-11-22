//go:build ao_local

package cli

import "testing"

func TestLocalProfileDoesNotExposeEmbeddedProviderOrDesktopStartup(t *testing.T) {
	r := NewRootCommand(Deps{})
	for _, name := range []string{"unreal-provider", "start", "browser", "browser-host"} {
		for _, cmd := range r.Commands() {
			if cmd.Name() == name {
				t.Errorf("excluded command remains: %s", name)
			}
		}
	}
}
