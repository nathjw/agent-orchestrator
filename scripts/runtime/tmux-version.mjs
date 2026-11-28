// Single source of truth for the bundled tmux release.
//
// tmux's client/server protocol is not compatible across versions, so this pin
// also decides which running tmux servers a packaged AO can still talk to.
export const BUNDLED_TMUX_VERSION = "3.8";
export const BUNDLED_TMUX_SHA256 = "e79c699c7e949dccd0a4a125e17b8d1261e311b16979dbc8eb34542f3966d82e";
