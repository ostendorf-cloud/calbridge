// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"html"
	"strings"
)

// Google keeps an event's description as HTML: the web client writes line
// breaks as <br> and a user can paste links and lists. The normalised
// event holds plain text, so the connector converts in both directions.
//
// A text written out is escaped completely, and a text read back has its
// tags replaced and its entities decoded. The two are exact inverses for
// every text the connector wrote, apart from the line ending form and the
// trailing line breaks normaliseText names, which is what makes
// Capabilities.NormalisesContent honest and NormaliseEvent possible.

// textToHTML renders plain text as the HTML Google stores.
func textToHTML(text string) string {
	text = strings.TrimRight(unixLines(text), "\n")

	return strings.ReplaceAll(html.EscapeString(text), "\n", "<br>")
}

// htmlToText reduces Google's HTML to plain text. A line break tag and the
// end of a block become a newline, every other tag is dropped, and
// entities are decoded. A "<" with no closing ">" is text.
func htmlToText(markup string) string {
	var out strings.Builder
	out.Grow(len(markup))

	for rest := markup; rest != ""; {
		open := strings.IndexByte(rest, '<')
		if open < 0 {
			out.WriteString(rest)

			break
		}
		out.WriteString(rest[:open])

		end := strings.IndexByte(rest[open:], '>')
		if end < 0 {
			out.WriteString(rest[open:])

			break
		}
		if breaksLine(rest[open+1 : open+end]) {
			out.WriteByte('\n')
		}
		rest = rest[open+end+1:]
	}

	return strings.TrimRight(unixLines(html.UnescapeString(out.String())), "\n")
}

// breaksLine reports whether the tag body, the text between "<" and ">",
// ends a line in the plain text reading.
func breaksLine(tag string) bool {
	tag = strings.ToLower(strings.TrimSpace(tag))
	closing := strings.HasPrefix(tag, "/")
	name := strings.TrimPrefix(tag, "/")
	if i := strings.IndexAny(name, " \t\r\n/"); i >= 0 {
		name = name[:i]
	}

	switch name {
	case "br":
		return !closing
	case "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6":
		return closing
	default:
		return false
	}
}

// unixLines rewrites every line ending to a bare newline.
func unixLines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")

	return strings.ReplaceAll(s, "\r", "\n")
}

// normaliseText is what a description becomes once it went through the
// API: line endings in one form and no trailing line breaks. It is
// idempotent.
func normaliseText(text string) string { return htmlToText(textToHTML(text)) }
