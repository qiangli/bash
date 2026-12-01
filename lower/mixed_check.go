package lower

import (
	"go/types"
	"strings"

	"github.com/qiangli/bash/internal/bashppvalue"
	"github.com/qiangli/bash/syntax"
)

type mixedNames struct {
	globals map[string]bool
	dynamic bool // source, eval or a dot import can introduce additional names
}

// A function may be called after later globals are initialized. Record their
// names without evaluating initializers or moving values into an earlier scope.
func mixedGlobalNames(file *syntax.File) *mixedNames {
	names := &mixedNames{globals: map[string]bool{}}
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.BashPPFuncDecl, *syntax.BashPPFuncLit:
			return false
		case *syntax.BashPPDecl:
			names.globals[n.Name.Value] = true
			for _, m := range n.EnumMembers {
				names.globals[m.Value] = true
			}
		case *syntax.BashPPConstSpec:
			names.globals[n.Name.Value] = true
		case *syntax.BashPPShortDecl:
			for _, id := range n.Lhs {
				names.globals[id.Value] = true
			}
		case *syntax.BashPPImport:
			if n.Alias != nil && n.Alias.Value == "." {
				names.dynamic = true
			}
		case *syntax.BashPPImportSpec:
			if n.Alias != nil && n.Alias.Value == "." {
				names.dynamic = true
			}
		case *syntax.Assign:
			if n.Name != nil {
				names.globals[n.Name.Value] = true
			}
		case *syntax.CallExpr:
			if len(n.Args) > 0 {
				switch n.Args[0].Lit() {
				case ".", "source", "eval":
					names.dynamic = true
				case "read", "readarray", "mapfile", "printf", "getopts":
					for _, arg := range n.Args[1:] {
						names.globals[arg.Lit()] = true
					}
				}
			}
		}
		return true
	})
	return names
}

// Check only names in scalar returns. Selectors, calls and other runtime
// values have additional resolution rules in the interpreter.
func (c *profileChecker) checkReturnNames(e syntax.BashPPExpr) {
	if c.done() || c.mixed.dynamic {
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
		if c.lookup(name) == nil && !c.mixed.globals[name] && !c.volatile[name] && c.funcs[name] == nil && types.Universe.Lookup(name) == nil {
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
		if index >= len(call.Args) || param.field.FieldType == nil {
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
