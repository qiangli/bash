// Copyright (c) 2026, the bashy authors.
// See LICENSE for licensing information.

package syntax

import "strings"

// bashppDecoratedDecl recognizes an entire decorator stack and its function
// declaration, or the command it stands above, in one transaction. Any
// unsupported argument, missing separator or other target restores the ordinary
// Bash parse byte for byte.
func (p *Parser) bashppDecoratedDecl(s *Stmt, binCmd bool) bool {
	if p.tok != _LitWord || !strings.HasPrefix(p.val, "@") || p.r != '(' {
		return false
	}
	txn := p.beginBashPPTxn()
	// Function parsing can register a name before discovering a malformed body.
	// Isolate the map as part of this outer transaction so a fallback cannot
	// leave that speculative name callable later in a recovering parse.
	if p.bashppFuncNames != nil {
		cloned := make(map[string]bool, len(p.bashppFuncNames))
		for name, callable := range p.bashppFuncNames {
			cloned[name] = callable
		}
		p.bashppFuncNames = cloned
	}
	var decorators []*BashPPDecorator
	for {
		text := strings.TrimPrefix(p.val, "@")
		if text == "" || !bashppSelector(text) {
			txn.rollback(p)
			return false
		}
		at := p.pos
		namePos := posAddCol(at, 1)
		name := &Lit{ValuePos: namePos, ValueEnd: posAddCol(namePos, len(text)), Value: text}
		p.next()
		if p.tok != leftParen || p.spaced {
			txn.rollback(p)
			return false
		}
		lparen := p.pos
		open := txn.checkpoint(p)
		p.next()
		var check *Subshell
		args, argNames, ellipsis, ok := p.bashppCallArgs()
		rparen := p.pos
		switch {
		case ok && !ellipsis.IsValid() && p.tok == rightParen:
			p.next()
		case text == "require" || text == "ensure":
			txn.rewind(p, open)
			var held Stmt
			p.subshell(&held)
			check, _ = held.Cmd.(*Subshell)
			if p.err != nil || check == nil || len(check.Stmts) == 0 {
				txn.rollback(p)
				return false
			}
			rparen = check.Rparen
			args, argNames = []*Word{codeWord(check)}, nil
		default:
			txn.rollback(p)
			return false
		}

		// @n() followed by a compound command is already Bash's definition
		// syntax for a function literally named @n. Look only past newlines,
		// then restore the separator before continuing the decorator parse.
		if len(args) == 0 {
			checkpoint := txn.checkpoint(p)
			for p.got(_Newl) {
			}
			compound := p.startsCompoundCommand()
			txn.rewind(p, checkpoint)
			if compound {
				txn.rollback(p)
				return false
			}
		}

		decorator := &BashPPDecorator{
			At: at, Name: name, Args: args, ArgNames: argNames,
			Lparen: lparen, Rparen: rparen, Check: check,
		}
		switch p.tok {
		case semicolon:
			decorator.Semicolon = p.pos
			p.next()
			for p.got(_Newl) {
			}
		case _Newl:
			for p.got(_Newl) {
			}
		default:
			// A list may end on the same line, as in `$(cmd; @ensure(CHECK))`.
			if p.tok == _LitWord || !p.bashppListEnd() {
				txn.rollback(p)
				return false
			}
		}
		decorator.Comments, p.accComs = p.accComs, nil
		decorators = append(decorators, decorator)

		if p.tok == _LitWord && strings.HasPrefix(p.val, "@") && p.r == '(' {
			continue
		}
		break
	}

	// Checks at the end of a file or of a list, with nothing below them, are made there. `@name()`
	// alone stays the head of a Bash function without a body.
	if p.bashppListEnd() && len(decorators[len(decorators)-1].Args) > 0 {
		txn.commit(p)
		s.Cmd = &BashPPDecorated{Decorators: decorators}
		return true
	}

	// Parse only the one target. The recursive statement parser
	// is intentional: it keeps typed methods, agentic declarations, both shell
	// function spellings, and their diagnostics on their existing code paths.
	// A pipe comes back as another statement than the one its first command
	// was read into.
	probe := p.gotStmtPipe(&Stmt{Position: p.pos}, false)
	if probe == nil || p.err != nil {
		txn.rollback(p)
		return false
	}
	switch decl := probe.Cmd.(type) {
	case *BashPPFuncDecl:
		decl.Decorators = decorators
	case *FuncDecl:
		decl.Decorators = decorators
	case *SourceBlock:
		txn.rollback(p)
		return false
	default:
		// The whole line below: `a && b` is one thing to who writes a check above it.
		if !binCmd {
			probe = p.andOrList(probe, false)
			if probe == nil || p.err != nil {
				txn.rollback(p)
				return false
			}
		}
		txn.commit(p)
		s.Cmd = &BashPPDecorated{Decorators: decorators, Stmt: probe}
		return true
	}
	txn.commit(p)
	s.Cmd, s.Redirs = probe.Cmd, probe.Redirs
	return true
}

// codeWord is the text of a check that was written as a command, without
// quotes: @require(test -s out && ready).
func codeWord(check *Subshell) *Word {
	var b strings.Builder
	_ = NewPrinter(SingleLine(true)).Print(&b, &File{Stmts: check.Stmts, Last: check.Last})
	at := posAddCol(check.Lparen, 1)
	w := &Word{}
	for i, part := range strings.Split(strings.TrimSpace(b.String()), "'") {
		if i > 0 {
			w.Parts = append(w.Parts, &DblQuoted{Left: at, Right: check.Rparen, Parts: []WordPart{&Lit{ValuePos: at, ValueEnd: check.Rparen, Value: "'"}}})
		}
		w.Parts = append(w.Parts, &SglQuoted{Left: at, Right: check.Rparen, Value: part})
	}
	return w
}

// bashppListEnd reports whether a list of commands ends here. Whether this end
// belongs to the construct around it is for the parser of that to say.
func (p *Parser) bashppListEnd() bool {
	switch p.tok {
	case _EOF:
		return true
	case rightParen:
		return p.quote == subCmd
	case bckQuote:
		return p.backquoteEnd()
	case dblSemicolon, semiAnd, dblSemiAnd, semiOr:
		return p.quote == switchCase
	case _LitWord:
		switch p.val {
		case "}", "then", "elif", "else", "fi", "do", "done", "esac":
			return true
		}
	}
	return false
}

// BashPPDecorated is a command under a decorator stack: the decorators hold for
// that line, `&&` and `||` included, which runs where it stands, in the current
// shell. Stmt is nil for a stack at the end of a file or of a list.
type BashPPDecorated struct {
	Decorators []*BashPPDecorator
	Stmt       *Stmt
}

func (d *BashPPDecorated) Pos() Pos { return d.Decorators[0].Pos() }
func (d *BashPPDecorated) End() Pos {
	if d.Stmt != nil {
		return d.Stmt.End()
	}
	return d.Decorators[len(d.Decorators)-1].End()
}
func (*BashPPDecorated) commandNode() {}
