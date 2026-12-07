package chat

import "regexp"

var emojiShortcodePattern = regexp.MustCompile(`:[\w+-]+:`)

func replaceEmojiShortcodes(text string) string {
	return emojiShortcodePattern.ReplaceAllStringFunc(text, func(shortcode string) string {
		if emoji, ok := emojiShortcodes[shortcode]; ok {
			return emoji
		}
		return shortcode
	})
}
