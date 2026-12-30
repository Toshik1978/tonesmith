package facts

import (
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

const (
	// maxDescription bounds a description, in characters. It is as long as one that a user writes.
	maxDescription = 5000
	// maxMarkup bounds the bytes of a description that are looked at.
	maxMarkup = 1 << 20
)

// PlainText returns the text of a description, which can be HTML: without tags, scripts and styles, with the characters
// that entities stand for, and with each paragraph in a line of its own. A text without tags keeps its lines.
func PlainText(description string) string {
	var lines []string

	for _, line := range paragraphsOf(strings.ToValidUTF8(description[:min(len(description), maxMarkup)], "")) {
		line = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && !unicode.IsSpace(r) {
				return -1
			}

			return r
		}, line)

		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}

	characters := []rune(strings.Join(lines, "\n"))

	return strings.TrimSpace(string(characters[:min(len(characters), maxDescription)]))
}

// paragraphsOf returns the paragraphs of markup, or the lines of a text without tags.
func paragraphsOf(markup string) []string {
	const paragraph = "\x00" // Every one of the text itself is taken out.

	var (
		text      strings.Builder
		hasTags   bool
		isDropped bool // the text that comes next is of an element that is not shown
	)

	for tokens := html.NewTokenizer(strings.NewReader(markup)); tokens.Next() != html.ErrorToken; {
		token := tokens.Token()

		switch token.Type { //nolint:exhaustive // The others are comments and the like.
		case html.TextToken:
			if !isDropped {
				text.WriteString(strings.ReplaceAll(token.Data, paragraph, ""))
			}
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			hasTags = true
			isDropped = token.Type != html.EndTagToken && isHidden(token.Data)

			if isBlock(token.Data) {
				text.WriteString(paragraph)
			}
		}
	}

	if !hasTags {
		return strings.Split(text.String(), "\n")
	}

	return strings.Split(text.String(), paragraph)
}

// isHidden reports whether what an element holds is no text to read. The tokenizer returns all of it as one text, with
// the tags in it.
func isHidden(element string) bool {
	switch element {
	case "script", "style", "title", "iframe", "noembed", "noframes", "noscript", "textarea", "xmp", "plaintext":
		return true
	default:
		return false
	}
}

// isBlock reports whether an element begins and ends a line.
func isBlock(element string) bool {
	switch element {
	case "p", "div", "br", "hr", "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "li", "dl", "dt", "dd", "blockquote",
		"pre", "table", "tr", "td", "th", "section", "article", "header", "footer":
		return true
	default:
		return false
	}
}
