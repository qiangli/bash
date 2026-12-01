package lower

import (
	"github.com/qiangli/bash/syntax"
	"strings"
)

// returnStatement preserves typed results and the existing resultless status
// return contract. Parenthesize conversion types so pointer results remain
// conversions: (*Box)(p), not a dereference of Box(p).
func (e *emitter) returnStatement(n *syntax.BashPPReturn) (string, error) {
	if e.goSource && len(n.ResultExprs) > 0 {
		values := make([]string, len(n.ResultExprs))
		for i, x := range n.ResultExprs {
			var err error
			values[i], err = e.expr(x)
			if err != nil {
				return "", err
			}
		}
		return "return " + strings.Join(values, ", "), nil
	}
	if e.execution && len(e.resultTypes) > 0 {
		return e.recordedReturn(n)
	}
	if n.Expr != nil {
		value, err := e.expr(n.Expr)
		return "return " + value, err
	}
	if n.Call != nil {
		value, err := e.call(n.Call)
		return "return " + value, err
	}
	if len(e.resultTypes) == 0 && len(n.Results) > 0 {
		if e.goSource {
			return "", e.fail(n, CodeResult, "Go resultless function cannot return a shell status")
		}
		if len(n.Results) != 1 {
			return "", e.fail(n, CodeResult, "resultless function return requires one status")
		}
		x, err := e.valueWord(n.Results[0])
		if err != nil {
			return "", err
		}
		e.bridge = true
		if e.execution {
			return e.program() + ".SetStatus(int(" + x + "))\nreturn", nil
		}
		return e.prefix + "rt.Status = int(" + x + ")\nreturn", nil
	}
	if n.FuncLit != nil {
		x, err := e.literal(n.FuncLit)
		return "return " + x, err
	}
	var values []string
	for i := range n.Results {
		x, err := e.resultWord(n, i)
		if err != nil {
			return "", err
		}
		if i < len(e.resultTypes) && e.resultTypes[i] != "" {
			x = "(" + e.resultTypes[i] + ")(" + x + ")"
		}
		values = append(values, x)
	}
	return "return " + strings.Join(values, ", "), nil
}

// resultWord lowers one value of a result list. A list such as
// `return 0, errors.New("boom")` carries the positioned call for that result
// in ResultCalls; it is emitted as the call, never as the text of its word.
func (e *emitter) resultWord(n *syntax.BashPPReturn, i int) (string, error) {
	if i < len(n.ResultCalls) && n.ResultCalls[i] != nil {
		return e.call(n.ResultCalls[i])
	}
	return e.valueWord(n.Results[i])
}
