package server

import (
	"bytes"
	"html/template"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type mathBlock struct {
	ast.BaseBlock
	content []byte
	closed  bool
}

var kindMathBlock = ast.NewNodeKind("MathBlock")

func (n *mathBlock) Kind() ast.NodeKind { return kindMathBlock }

func (n *mathBlock) Text(_ []byte) []byte { return n.content }

func (n *mathBlock) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Content": string(n.content)}, nil)
}

type mathInline struct {
	ast.BaseInline
	content []byte
}

var kindMathInline = ast.NewNodeKind("MathInline")

func (n *mathInline) Inline() {}

func (n *mathInline) Kind() ast.NodeKind { return kindMathInline }

func (n *mathInline) Text(_ []byte) []byte { return n.content }

func (n *mathInline) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Content": string(n.content)}, nil)
}

type mathBlockParser struct{}

func (p *mathBlockParser) Trigger() []byte { return []byte{'$'} }

func (p *mathBlockParser) Open(_ ast.Node, reader text.Reader, _ parser.Context) (ast.Node, parser.State) {
	line, _ := reader.PeekLine()
	w, pos := util.IndentWidth(line, reader.LineOffset())
	if w > 3 || pos+1 >= len(line) || line[pos] != '$' || line[pos+1] != '$' {
		return nil, parser.NoChildren
	}
	node := &mathBlock{}
	rest := line[pos+2:]
	if before, after, ok := bytes.Cut(rest, []byte("$$")); ok && len(bytes.TrimSpace(after)) == 0 {
		node.content = bytes.TrimSpace(before)
		node.closed = true
		reader.AdvanceToEOL()
		return node, parser.NoChildren
	}
	if trimmed := bytes.TrimSpace(rest); len(trimmed) > 0 {
		node.content = append(node.content, trimmed...)
		node.content = append(node.content, '\n')
	}
	reader.AdvanceToEOL()
	return node, parser.NoChildren
}

func (p *mathBlockParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	n := node.(*mathBlock)
	if n.closed {
		return parser.Close
	}
	line, _ := reader.PeekLine()
	if before, after, ok := bytes.CutLast(line, []byte("$$")); ok && len(bytes.TrimSpace(after)) == 0 {
		if trimmed := bytes.TrimSpace(before); len(trimmed) > 0 {
			n.content = append(n.content, trimmed...)
		}
		n.closed = true
		reader.AdvanceToEOL()
		return parser.Close
	}
	n.content = append(n.content, bytes.TrimRight(line, " \t\r\n")...)
	n.content = append(n.content, '\n')
	reader.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

func (p *mathBlockParser) Close(_ ast.Node, _ text.Reader, _ parser.Context) {}

func (p *mathBlockParser) CanInterruptParagraph() bool { return true }

func (p *mathBlockParser) CanAcceptIndentedLine() bool { return false }

type mathInlineParser struct{}

func (p *mathInlineParser) Trigger() []byte { return []byte{'$'} }

func (p *mathInlineParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, _ := block.PeekLine()
	if len(line) < 3 || line[0] != '$' || line[1] == '$' || isASCIISpace(line[1]) {
		return nil
	}
	for i := 2; i < len(line); i++ {
		if line[i] == '\n' || line[i] == '\r' {
			return nil
		}
		if line[i] != '$' || isEscaped(line, i) {
			continue
		}
		if isASCIISpace(line[i-1]) || (i+1 < len(line) && line[i+1] >= '0' && line[i+1] <= '9') {
			return nil
		}
		node := &mathInline{content: bytes.TrimSpace(line[1:i])}
		block.Advance(i + 1)
		return node
	}
	return nil
}

func isASCIISpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func isEscaped(line []byte, pos int) bool {
	backslashes := 0
	for i := pos - 1; i >= 0 && line[i] == '\\'; i-- {
		backslashes++
	}
	return backslashes%2 == 1
}

type mathRenderer struct{}

func (r mathRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindMathBlock, r.renderBlock)
	reg.Register(kindMathInline, r.renderInline)
}

func (r mathRenderer) renderBlock(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString("<div class=\"math-display\">")
		_, _ = w.Write(util.EscapeHTML(bytes.TrimSpace(node.(*mathBlock).content)))
		_, _ = w.WriteString("</div>\n")
		return ast.WalkSkipChildren, nil
	}
	return ast.WalkContinue, nil
}

func (r mathRenderer) renderInline(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString("<span class=\"math-inline\">")
		_, _ = w.Write(util.EscapeHTML(node.(*mathInline).content))
		_, _ = w.WriteString("</span>")
		return ast.WalkSkipChildren, nil
	}
	return ast.WalkContinue, nil
}

type mathExtension struct{}

func (mathExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithBlockParsers(util.Prioritized(&mathBlockParser{}, 250)),
		parser.WithInlineParsers(util.Prioritized(&mathInlineParser{}, 600)),
	)
	m.Renderer().AddOptions(
		renderer.WithNodeRenderers(util.Prioritized(mathRenderer{}, 500)),
	)
}

func newMarkdownRenderer() goldmark.Markdown {
	return goldmark.New(goldmark.WithExtensions(mathExtension{}))
}

func (s *Server) renderMarkdown(src string) template.HTML {
	var buf bytes.Buffer
	if err := s.md.Convert([]byte(src), &buf); err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(src) + "</pre>") // #nosec G203 -- escaped fallback
	}
	return template.HTML(strings.TrimSpace(buf.String())) // #nosec G203 -- goldmark escapes raw HTML by default
}
