package agentauth

import (
	"strings"
	"testing"
)

// nativeScreens are first screens of real native sign-in and setup flows, as
// AO's hidden terminal sees them on each platform. A screen AO cannot drive
// must hand off to the terminal ("terminal_required"), never sit at
// "waiting": the panel would otherwise show a spinner with nothing to do.
var nativeScreens = []struct {
	name     string
	output   string
	kind     string
	selected string
	options  []string
}{
	{
		// @clack/prompts select, as OpenCode-style provider pickers draw it.
		name:     "clack provider picker with reviewed labels",
		output:   "┌  Add credential\n│\n◆  Select provider\n│  ● OpenAI\n│  ○ Anthropic\n│  ○ OpenRouter\n└\n",
		kind:     "menu",
		selected: "OpenAI",
	},
	{
		name:   "clack provider picker with an unreviewed label",
		output: "┌  Add credential\n│\n◆  Select provider\n│  ● Anthropic (recommended)\n│  ○ OpenAI\n└\n",
		kind:   "terminal_required",
	},
	{
		name:   "clack picker, Windows console",
		output: "T  Add credential\r\n|\r\n*  Select provider\r\n|  > OpenRouter\r\n|    OpenAI\r\n—\r\n",
		kind:   "menu", selected: "OpenRouter",
	},
	{
		name:    "line-oriented numbered menu",
		output:  "Choose a provider:\n1. Anthropic\n2. OpenAI\nEnter choice: ",
		kind:    "menu",
		options: []string{"Anthropic", "OpenAI"},
	},
	{
		name:   "API key prompt",
		output: "┌  Add credential\n│\n◇  Select provider\n│  OpenAI\n│\n◆  Enter your API key\n│  _\n└\n",
		kind:   "terminal_required",
	},
	{
		name:   "starting up",
		output: "Loading configuration…\n",
		kind:   "waiting",
	},
}

func TestNativePromptReadsRealSignInScreens(t *testing.T) {
	for _, screen := range nativeScreens {
		t.Run(screen.name, func(t *testing.T) {
			kind, selected, options, _ := nativePrompt(screen.output)
			if kind != screen.kind || selected != screen.selected || strings.Join(options, ",") != strings.Join(screen.options, ",") {
				t.Fatalf("nativePrompt = %q %q %v, want %q %q %v", kind, selected, options, screen.kind, screen.selected, screen.options)
			}
		})
	}
}
