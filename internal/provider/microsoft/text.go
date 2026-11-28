// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"html"
	"strings"
)

// Graph keeps an event body as text or as HTML. The connector asks for text
// on every read and writes text, so the HTML reduction below is the way out
// only where Graph hands back a markup body anyway, as Outlook's own events
// do when the header is not honoured.

// htmlToText reduces a markup body to plain text. A line break tag and the
// end of a block become a newline, every other tag is dropped, and the
// content of a style, script, head or title element is dropped with it.
// Whitespace in the markup collapses the way a browser collapses it.
func htmlToText(markup string) string {
	var (
		out  strings.Builder
		skip string
	)
	out.Grow(len(markup))

	for rest := markup; rest != ""; {
		open := strings.IndexByte(rest, '<')
		if open < 0 {
			if skip == "" {
				out.WriteString(collapseSpace(rest))
			}

			break
		}
		if skip == "" {
			out.WriteString(collapseSpace(rest[:open]))
		}

		end := strings.IndexByte(rest[open:], '>')
		if end < 0 {
			if skip == "" {
				out.WriteString(collapseSpace(rest[open:]))
			}

			break
		}

		name, closing := tagName(rest[open+1 : open+end])
		switch {
		case skip != "":
			if closing && name == skip {
				skip = ""
			}
		case !closing && dropsContent(name):
			skip = name
		case breaksLine(name, closing):
			out.WriteByte('\n')
		}
		rest = rest[open+end+1:]
	}

	return tidyLines(html.UnescapeString(out.String()))
}

// tagName reads the element name off a tag body, the text between "<" and
// ">", and reports whether it is a closing tag.
func tagName(tag string) (name string, closing bool) {
	tag = strings.ToLower(strings.TrimSpace(tag))
	closing = strings.HasPrefix(tag, "/")
	name = strings.TrimPrefix(tag, "/")
	if i := strings.IndexAny(name, " \t\r\n/"); i >= 0 {
		name = name[:i]
	}

	return name, closing
}

// dropsContent reports whether an element's content is no text a reader sees.
func dropsContent(name string) bool {
	switch name {
	case "style", "script", "head", "title":
		return true
	default:
		return false
	}
}

// breaksLine reports whether a tag ends a line in the plain text reading.
func breaksLine(name string, closing bool) bool {
	switch name {
	case "br":
		return !closing
	case "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6":
		return closing
	default:
		return false
	}
}

// sourceSpace turns a line ending or a tab in markup into a space, because
// markup treats them as white space and not as a line break.
var sourceSpace = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ")

// collapseSpace rewrites the white space in a stretch of markup text.
func collapseSpace(s string) string { return sourceSpace.Replace(s) }

// tidyLines joins the runs of spaces in each line and drops the blank lines
// around the text.
func tidyLines(s string) string {
	lines := strings.Split(unixLines(s), "\n")
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(line), " ")
	}

	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// unixLines rewrites every line ending to a bare newline.
func unixLines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")

	return strings.ReplaceAll(s, "\r", "\n")
}

// normaliseText is what a plain text body becomes once Graph stored it: line
// endings in one form and no trailing line breaks. It is idempotent.
func normaliseText(text string) string {
	return strings.TrimRight(unixLines(text), "\n")
}
