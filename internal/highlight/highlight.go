// Package highlight splits source code into colored parts.
package highlight

import (
	"path"
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// Class is the role of a part of the code. The theme gives each class a color.
type Class uint8

const (
	Plain Class = iota
	Keyword
	String
	Number
	Function
	Comment
	Punctuation
)

// Span is a part of a line with one class.
type Span struct {
	Text  string
	Class Class
}

// maxSize is the size of the largest file that gets colors. Larger files are
// usually generated, and they take too long.
const maxSize = 1 << 20

var matches sync.Map

// match returns the lexer for a file name, or nil. lexers.Match compares the
// name with the patterns of all languages, and this takes some milliseconds.
func match(name string) chroma.Lexer {
	base := path.Base(name)
	if l, ok := matches.Load(base); ok {
		lexer, _ := l.(chroma.Lexer)
		return lexer
	}
	lexer := lexers.Match(base)
	matches.Store(base, lexer)
	return lexer
}

// Lines returns the spans of each line of a file. It returns nil when the
// language is not known.
func Lines(name, text string) (lines [][]Span) {
	if len(text) > maxSize {
		return nil
	}
	lexer := match(name)
	if lexer == nil {
		return nil
	}
	return tokenise(lexer, text)
}

// Code returns the spans of each line of a snippet. lang is a name that
// Language returned.
func Code(lang, text string) [][]Span {
	lexer := lexers.Get(lang)
	if lang == "" || lexer == nil {
		return nil
	}
	return tokenise(lexer, text)
}

func tokenise(lexer chroma.Lexer, text string) (lines [][]Span) {
	// A lexer rule that fails must not stop the review. The code then has no
	// colors.
	defer func() {
		if recover() != nil {
			lines = nil
		}
	}()
	it, err := chroma.Coalesce(lexer).Tokenise(nil, text)
	if err != nil {
		return nil
	}
	lines = [][]Span{nil}
	for t := it(); t != chroma.EOF; t = it() {
		class := classify(t.Type)
		for i, part := range strings.Split(t.Value, "\n") {
			if i > 0 {
				lines = append(lines, nil)
			}
			if part != "" {
				last := &lines[len(lines)-1]
				*last = append(*last, Span{part, class})
			}
		}
	}
	return lines
}

// Language returns the name of the language for a Markdown code block, or an
// empty string.
func Language(name string) string {
	lexer := match(name)
	if lexer == nil || lexer.Config() == nil {
		return ""
	}
	if a := lexer.Config().Aliases; len(a) > 0 {
		return a[0]
	}
	return strings.ToLower(lexer.Config().Name)
}

func classify(t chroma.TokenType) Class {
	switch {
	case t == chroma.CommentPreproc || t == chroma.CommentPreprocFile || t == chroma.OperatorWord:
		return Keyword
	case t.InCategory(chroma.Comment):
		return Comment
	case t.InCategory(chroma.Keyword):
		return Keyword
	case t.InSubCategory(chroma.LiteralString):
		return String
	case t.InSubCategory(chroma.LiteralNumber):
		return Number
	case t.InCategory(chroma.Operator) || t.InCategory(chroma.Punctuation):
		return Punctuation
	}
	switch t {
	case chroma.NameFunction, chroma.NameFunctionMagic, chroma.NameBuiltin, chroma.NameClass,
		chroma.NameTag, chroma.NameAttribute, chroma.NameDecorator, chroma.NameProperty:
		return Function
	}
	return Plain
}
