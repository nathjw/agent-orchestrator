package ports

import "context"

// RemoteBrowserCommand is the limited human-control surface, not arbitrary CDP.
type RemoteBrowserCommand struct {
	Type      string  `json:"type"`
	URL       string  `json:"url,omitempty"`
	X         float64 `json:"x,omitempty"`
	Y         float64 `json:"y,omitempty"`
	DeltaX    float64 `json:"deltaX,omitempty"`
	DeltaY    float64 `json:"deltaY,omitempty"`
	Button    string  `json:"button,omitempty"`
	Buttons   int     `json:"buttons,omitempty"`
	Key       string  `json:"key,omitempty"`
	Code      string  `json:"code,omitempty"`
	Text      string  `json:"text,omitempty"`
	Modifiers int     `json:"modifiers,omitempty"`
}

// RemoteBrowserEvent contains pixels or navigation state, never page HTML.
type RemoteBrowserEvent struct {
	Type         string `json:"type"`
	Data         string `json:"data,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	URL          string `json:"url,omitempty"`
	Title        string `json:"title,omitempty"`
	CanGoBack    bool   `json:"canGoBack,omitempty"`
	CanGoForward bool   `json:"canGoForward,omitempty"`
	Error        string `json:"error,omitempty"`
}

// RemoteBrowserView owns one sandboxed browser process and its private pipe.
type RemoteBrowserView interface {
	Events() <-chan RemoteBrowserEvent
	Command(context.Context, RemoteBrowserCommand) error
	Close() error
}

// RemoteBrowserDriver runs a browser on the daemon host with an isolated profile.
type RemoteBrowserDriver interface {
	Open(context.Context, string) (RemoteBrowserView, error)
}
