package lower

import (
	"go/types"
	"strings"

	"github.com/qiangli/bash/internal/bashppvalue"
	"github.com/qiangli/bash/syntax"
)

// Mixed scripts admit shell bindings that have no Go declaration. Reuse
// the profile's scalar initializer rule and registries, without applying
// constraints that belong to the full Go profile.
func checkMixedScalars(file *syntax.File) ErrorList {
	c := newProfileChecker(file.Name)
	c.collectFile(file)
	c.collectVolatile(file)
	// A shell command inside a function can set names visible to its caller
	// and to sibling functions. Only unknown-name diagnostics need this
	// file-wide uncertainty; typed declarations and calls remain checkable.
	dynamic := false
	syntax.Walk(file, func(n syntax.Node) bool {
		if call, ok := n.(*syntax.CallExpr); ok && !dynamic {
			dynamic = mixedShellBindings(call.Args, func(string) {})
		}
		return !dynamic
	})
	c.checkMixedScope(file, dynamic)
	return c.out
}

// Function bodies may run after later declarations. Collect possible bindings
// in this scope first; a nested function gets a fresh scope over its caller's
// lexical bindings. Never resolve a shell-computed value by running the shell.
func (c *profileChecker) checkMixedScope(root syntax.Node, dynamic bool) {
	c.push()
	defer c.pop()
	syntax.Walk(root, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.BashPPFuncDecl:
			if n != root {
				return false
			}
			c.bindFields(x.Params)
			c.bindFields(x.Results)
			if x.Receiver != nil && x.Receiver.Name != nil {
				c.declare(x.Receiver.Name.Value, nil)
			}
		case *syntax.BashPPFuncLit:
			if n != root {
				return false
			}
			c.bindFields(x.Params)
			c.bindFields(x.Results)
		case *syntax.BashPPDecl:
			if x.Name != nil {
				c.declare(x.Name.Value, nil)
			}
			for _, m := range x.EnumMembers {
				c.declare(m.Value, nil)
			}
		case *syntax.BashPPConstSpec:
			c.declare(x.Name.Value, nil)
		case *syntax.BashPPShortDecl:
			for _, id := range x.Lhs {
				c.declare(id.Value, nil)
			}
		case *syntax.BashPPImport:
			dynamic = dynamic || (x.Alias != nil && x.Alias.Value == ".")
		case *syntax.BashPPImportSpec:
			dynamic = dynamic || (x.Alias != nil && x.Alias.Value == ".")
		case *syntax.Assign:
			if x.Name != nil {
				c.declare(x.Name.Value, nil)
			}
		case *syntax.ParamExp:
			if x.Exp != nil && x.Param != nil && (x.Exp.Op == syntax.AssignUnset || x.Exp.Op == syntax.AssignUnsetOrNull) {
				c.declare(x.Param.Value, nil)
			}
		case *syntax.BinaryArithm:
			switch x.Op {
			case syntax.Assgn, syntax.AddAssgn, syntax.SubAssgn, syntax.MulAssgn, syntax.QuoAssgn, syntax.RemAssgn, syntax.AndAssgn, syntax.OrAssgn, syntax.XorAssgn, syntax.ShlAssgn, syntax.ShrAssgn:
				c.mixedArithmeticBinding(x.X)
			}
		case *syntax.UnaryArithm:
			if x.Op == syntax.Inc || x.Op == syntax.Dec {
				c.mixedArithmeticBinding(x.X)
			}
		case *syntax.CallExpr:
			mixedShellBindings(x.Args, func(name string) { c.declare(name, nil) })
		}
		return true
	})
	syntax.Walk(root, func(n syntax.Node) bool {
		if c.done() {
			return false
		}
		switch x := n.(type) {
		case *syntax.BashPPFuncDecl, *syntax.BashPPFuncLit:
			if n != root {
				c.checkMixedScope(n, dynamic)
				return false
			}
		case *syntax.BashPPDecl:
			if x.InitExpr != nil && x.DeclTypeExpr != nil && c.types[namedBase(x.DeclTypeExpr)] == nil {
				c.checkScalarDeclValue(x.DeclTypeExpr, x.InitExpr, x.InitExpr.Pos())
			}
		case *syntax.BashPPCall:
			c.checkLiteralArguments(x)
		case *syntax.BashPPReturn:
			if !dynamic {
				c.checkReturnNames(x.Expr)
			}
		}
		return true
	})
}

func (c *profileChecker) mixedArithmeticBinding(e syntax.ArithmExpr) {
	if w, ok := e.(*syntax.Word); ok {
		c.declare(rootWordName(w), nil)
	}
}

// Return true when a command may introduce names outside its literal operands.
func mixedShellBindings(args []*syntax.Word, bind func(string)) bool {
	for len(args) > 0 {
		cmd := args[0].Lit()
		if cmd == "" {
			var ok bool
			cmd, ok = mixedLiteralArgument(args[0])
			if !ok {
				return true
			}
		}
		args = args[1:]
		switch cmd {
		case "builtin", "command":
			for len(args) > 0 && (args[0].Lit() == "--" || args[0].Lit() == "-p") {
				args = args[1:]
			}
			continue
		case ".", "source", "eval":
			return true
		case "read":
			bind("REPLY")
		case "readarray", "mapfile":
			bind("MAPFILE")
		case "getopts":
			bind("OPTARG")
			bind("OPTIND")
		case "printf":
			if len(args) == 0 || args[0].Lit() != "-v" {
				return false
			}
		default:
			return false
		}
		for _, arg := range args {
			if name := arg.Lit(); syntax.BashPPValidIdent(name) {
				bind(name)
			} else if name == "" {
				return true
			}
		}
		return false
	}
	return false
}

// Check only names in scalar returns. Selectors, calls and other runtime
// values have additional resolution rules in the interpreter.
func (c *profileChecker) checkReturnNames(e syntax.BashPPExpr) {
	if c.done() {
		return
	}
	switch x := e.(type) {
	case *syntax.BashPPParenExpr:
		c.checkReturnNames(x.X)
	case *syntax.BashPPUnaryExpr:
		c.checkReturnNames(x.X)
	case *syntax.BashPPBinaryExpr:
		c.checkReturnNames(x.X)
		c.checkReturnNames(x.Y)
	case *syntax.BashPPIdent:
		name := x.Name.Value
		if c.lookup(name) == nil && !c.volatile[name] && c.funcs[name] == nil && types.Universe.Lookup(name) == nil {
			c.emit("BASHPP-EEXPR-UNDEFINED", "BashPPIdent", x.Pos(), false, "undefined: %s", name)
		}
	}
}

func (c *profileChecker) checkLiteralArguments(call *syntax.BashPPCall) {
	if len(call.Fun) != 1 || call.Ellipsis.IsValid() {
		return
	}
	name := call.Fun[0].Value
	fn := c.funcs[name]
	if fn == nil || len(fn.TypeParams) != 0 || c.lookup(name) != nil {
		return
	}
	plan, err := planSharpCall(call, fn)
	if err != nil {
		return
	}
	for i, index := range plan.ParameterOrder {
		param := plan.Parameters[i]
		if index < 0 || index >= len(call.Args) || param.field.FieldType == nil {
			continue
		}
		arg := call.Args[index]
		text, ok := mixedLiteralArgument(arg)
		if !ok {
			continue
		}
		typ := param.field.FieldType.Value
		if c.types[typ] == nil && !bashppvalue.FitsScalar(typ, text) {
			c.emit("BASHPP-EARG-TYPE", "BashPPCall", arg.Pos(), false, "%s: cannot use %q as %s value for parameter %s", name, text, typ, param.name)
			return
		}
	}
}

// A shell expansion, escape sequence or expression can change the value.
// Only compare literal spellings whose parameter text is known.
func mixedLiteralArgument(arg *syntax.Word) (string, bool) {
	if len(arg.Parts) != 1 {
		return "", false
	}
	switch part := arg.Parts[0].(type) {
	case *syntax.SglQuoted:
		return part.Value, !part.Dollar
	case *syntax.DblQuoted:
		if len(part.Parts) == 0 {
			return "", true
		}
		if len(part.Parts) == 1 {
			if lit, ok := part.Parts[0].(*syntax.Lit); ok && !part.Dollar && !strings.Contains(lit.Value, `\`) {
				return lit.Value, true
			}
		}
	case *syntax.Lit:
		text := part.Value
		if text == "true" || text == "false" || (text != "" && strings.Trim(text, "0123456789") == "") {
			return text, true
		}
	}
	return "", false
}
