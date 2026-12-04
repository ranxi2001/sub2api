package service

import (
	"strings"

	xhtml "golang.org/x/net/html"
)

// Derive the text alternative from the rendered, escaped HTML snapshot so all
// numbers, classifications, locale choices and exact drill-down links agree.
func notificationEmailPlainText(body string) string {
	root, err := xhtml.Parse(strings.NewReader(body))
	if err != nil {
		return ""
	}
	var out strings.Builder
	var visit func(*xhtml.Node)
	visit = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && (n.Data == "style" || n.Data == "script" || n.Data == "head") {
			return
		}
		if n.Type == xhtml.TextNode {
			_, _ = out.WriteString(n.Data)
		}
		block := n.Type == xhtml.ElementNode && (n.Data == "p" || n.Data == "div" || n.Data == "tr" || n.Data == "h2" || n.Data == "h3" || n.Data == "li")
		if block {
			_ = out.WriteByte('\n')
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
		if n.Type == xhtml.ElementNode {
			switch n.Data {
			case "a":
				for _, attr := range n.Attr {
					if attr.Key == "href" && isSafeNotificationEmailURL(attr.Val) {
						_, _ = out.WriteString(" <" + attr.Val + ">")
					}
				}
			case "td", "th":
				_, _ = out.WriteString(" | ")
			case "br":
				_ = out.WriteByte('\n')
			}
		}
		if block {
			_ = out.WriteByte('\n')
		}
	}
	visit(root)
	var lines []string
	for _, line := range strings.Split(out.String(), "\n") {
		if line = strings.TrimSpace(strings.Join(strings.Fields(line), " ")); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
