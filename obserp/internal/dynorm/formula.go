package dynorm

import (
	"fmt"
	"math/bits"
	"strings"
	"unicode"
)

// Deterministic int64 expression parser & evaluator for computed Dynamic ORM fields.
// Zero floating point, zero eval, zero network/IO: supports integers, field references,
// +, -, *, / (half-up integer division), unary -, parentheses, and bps(amt, rate_bps),
// min(a, b), max(a, b).

type exprTokenKind int

const (
	tokEOF exprTokenKind = iota
	tokInt
	tokIdent
	tokPlus
	tokMinus
	tokMul
	tokDiv
	tokLParen
	tokRParen
	tokComma
)

type exprToken struct {
	kind exprTokenKind
	text string
	num  int64
}

func tokenizeExpr(src string) ([]exprToken, error) {
	var out []exprToken
	for i := 0; i < len(src); {
		r := rune(src[i])
		if unicode.IsSpace(r) {
			i++
			continue
		}
		switch src[i] {
		case '+':
			out = append(out, exprToken{kind: tokPlus, text: "+"})
			i++
		case '-':
			out = append(out, exprToken{kind: tokMinus, text: "-"})
			i++
		case '*':
			out = append(out, exprToken{kind: tokMul, text: "*"})
			i++
		case '/':
			out = append(out, exprToken{kind: tokDiv, text: "/"})
			i++
		case '(':
			out = append(out, exprToken{kind: tokLParen, text: "("})
			i++
		case ')':
			out = append(out, exprToken{kind: tokRParen, text: ")"})
			i++
		case ',':
			out = append(out, exprToken{kind: tokComma, text: ","})
			i++
		default:
			if src[i] >= '0' && src[i] <= '9' {
				j := i
				for j < len(src) && src[j] >= '0' && src[j] <= '9' {
					j++
				}
				if j < len(src) && src[j] == '.' {
					return nil, fail(ErrInvalid, "float_forbidden", "decimal literals are forbidden in int64 formulas")
				}
				var val int64
				for k := i; k < j; k++ {
					d := int64(src[k] - '0')
					if val > (MaxSafeSatang-d)/10 {
						return nil, fail(ErrInvalid, "formula_overflow", "integer literal exceeds safe bounds")
					}
					val = val*10 + d
				}
				out = append(out, exprToken{kind: tokInt, text: src[i:j], num: val})
				i = j
				continue
			}
			if (src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z') || src[i] == '_' {
				j := i + 1
				for j < len(src) && ((src[j] >= 'a' && src[j] <= 'z') || (src[j] >= 'A' && src[j] <= 'Z') || (src[j] >= '0' && src[j] <= '9') || src[j] == '_') {
					j++
				}
				out = append(out, exprToken{kind: tokIdent, text: src[i:j]})
				i = j
				continue
			}
			return nil, fail(ErrInvalid, "invalid_formula_token", fmt.Sprintf("unexpected character %q in formula", src[i]))
		}
	}
	out = append(out, exprToken{kind: tokEOF})
	return out, nil
}

type exprNode interface {
	refs(out map[string]struct{})
	eval(vals map[string]int64) (int64, error)
}

type intNode struct{ val int64 }

func (n intNode) refs(map[string]struct{}) {}
func (n intNode) eval(map[string]int64) (int64, error) {
	return n.val, nil
}

type identNode struct{ name string }

func (n identNode) refs(out map[string]struct{}) { out[n.name] = struct{}{} }
func (n identNode) eval(vals map[string]int64) (int64, error) {
	return vals[n.name], nil
}

type unaryNegNode struct{ inner exprNode }

func (n unaryNegNode) refs(out map[string]struct{}) { n.inner.refs(out) }
func (n unaryNegNode) eval(vals map[string]int64) (int64, error) {
	v, err := n.inner.eval(vals)
	if err != nil {
		return 0, err
	}
	return checkSafeInt64(-v)
}

type binaryNode struct {
	op          exprTokenKind
	left, right exprNode
}

func (n binaryNode) refs(out map[string]struct{}) {
	n.left.refs(out)
	n.right.refs(out)
}

func safeMulDivHalfUp(a, mul, div int64) (int64, error) {
	if div == 0 {
		return 0, fail(ErrInvalid, "division_by_zero", "computed formula divided by zero")
	}
	neg := (a < 0) != (mul < 0) != (div < 0)
	ua := absUint64(a)
	um := absUint64(mul)
	ud := absUint64(div)
	hi, lo := bits.Mul64(ua, um)
	half := ud / 2
	var carry uint64
	lo, carry = bits.Add64(lo, half, 0)
	hi, _ = bits.Add64(hi, 0, carry)
	if hi >= ud {
		return 0, fail(ErrInvalid, "formula_overflow", "computed result overflows 64-bit integer")
	}
	q, _ := bits.Div64(hi, lo, ud)
	if q > uint64(MaxSafeSatang) {
		return 0, fail(ErrInvalid, "formula_overflow", "computed result exceeds safe satang bounds")
	}
	if neg && q != 0 {
		return -int64(q), nil
	}
	return int64(q), nil
}

func absUint64(v int64) uint64 {
	if v >= 0 {
		return uint64(v)
	}
	return uint64(-(v + 1)) + 1
}

func (n binaryNode) eval(vals map[string]int64) (int64, error) {
	lv, err := n.left.eval(vals)
	if err != nil {
		return 0, err
	}
	rv, err := n.right.eval(vals)
	if err != nil {
		return 0, err
	}
	switch n.op {
	case tokPlus:
		return checkSafeInt64(lv + rv)
	case tokMinus:
		return checkSafeInt64(lv - rv)
	case tokMul:
		return safeMulDivHalfUp(lv, rv, 1)
	case tokDiv:
		return safeMulDivHalfUp(lv, 1, rv)
	default:
		return 0, fail(ErrInvalid, "invalid_formula", "unknown binary operator")
	}
}

type callNode struct {
	fn   string
	args []exprNode
}

func (n callNode) refs(out map[string]struct{}) {
	for _, a := range n.args {
		a.refs(out)
	}
}

func (n callNode) eval(vals map[string]int64) (int64, error) {
	a0, err := n.args[0].eval(vals)
	if err != nil {
		return 0, err
	}
	a1, err := n.args[1].eval(vals)
	if err != nil {
		return 0, err
	}
	switch n.fn {
	case "bps":
		return safeMulDivHalfUp(a0, a1, 10000)
	case "min":
		if a0 < a1 {
			return a0, nil
		}
		return a1, nil
	case "max":
		if a0 > a1 {
			return a0, nil
		}
		return a1, nil
	default:
		return 0, fail(ErrInvalid, "invalid_formula_function", fmt.Sprintf("unsupported function %s", n.fn))
	}
}

type exprParser struct {
	tokens []exprToken
	pos    int
}

func (p *exprParser) peek() exprToken {
	if p.pos >= len(p.tokens) {
		return exprToken{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *exprParser) next() exprToken {
	t := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return t
}

func parseFormula(src string) (exprNode, error) {
	toks, err := tokenizeExpr(src)
	if err != nil {
		return nil, err
	}
	p := &exprParser{tokens: toks}
	node, err := p.parseAddSub()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fail(ErrInvalid, "invalid_formula", "unexpected trailing tokens in formula")
	}
	return node, nil
}

func (p *exprParser) parseAddSub() (exprNode, error) {
	left, err := p.parseMulDiv()
	if err != nil {
		return nil, err
	}
	for {
		op := p.peek().kind
		if op != tokPlus && op != tokMinus {
			return left, nil
		}
		p.next()
		right, err := p.parseMulDiv()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: op, left: left, right: right}
	}
}

func (p *exprParser) parseMulDiv() (exprNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		op := p.peek().kind
		if op != tokMul && op != tokDiv {
			return left, nil
		}
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: op, left: left, right: right}
	}
}

func (p *exprParser) parseUnary() (exprNode, error) {
	if p.peek().kind == tokMinus {
		p.next()
		inner, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return unaryNegNode{inner: inner}, nil
	}
	return p.parsePrimary()
}

func (p *exprParser) parsePrimary() (exprNode, error) {
	t := p.next()
	switch t.kind {
	case tokInt:
		return intNode{val: t.num}, nil
	case tokLParen:
		inner, err := p.parseAddSub()
		if err != nil {
			return nil, err
		}
		if p.next().kind != tokRParen {
			return nil, fail(ErrInvalid, "invalid_formula", "expected closing parenthesis")
		}
		return inner, nil
	case tokIdent:
		if p.peek().kind == tokLParen {
			p.next()
			arg0, err := p.parseAddSub()
			if err != nil {
				return nil, err
			}
			if p.next().kind != tokComma {
				return nil, fail(ErrInvalid, "invalid_formula", "function calls expect two arguments")
			}
			arg1, err := p.parseAddSub()
			if err != nil {
				return nil, err
			}
			if p.next().kind != tokRParen {
				return nil, fail(ErrInvalid, "invalid_formula", "expected closing parenthesis after function arguments")
			}
			fn := strings.ToLower(t.text)
			if fn != "bps" && fn != "min" && fn != "max" {
				return nil, fail(ErrInvalid, "invalid_formula_function", fmt.Sprintf("unsupported function %s", t.text))
			}
			return callNode{fn: fn, args: []exprNode{arg0, arg1}}, nil
		}
		return identNode{name: t.text}, nil
	default:
		return nil, fail(ErrInvalid, "invalid_formula", "unexpected token in formula")
	}
}

func isNumericFieldType(ft FieldType) bool {
	return ft == FieldInteger || ft == FieldSatang || ft == FieldBPS || ft == FieldComputed
}

// ValidateComputedDAG verifies syntax, referenced numeric fields, and acyclicity across computed fields.
func ValidateComputedDAG(fields []Field) error {
	_, err := compileComputedOrder(fields)
	return err
}

type compiledField struct {
	field Field
	ast   exprNode
}

func compileComputedOrder(fields []Field) ([]compiledField, error) {
	byKey := make(map[string]Field, len(fields))
	asts := make(map[string]exprNode)
	deps := make(map[string][]string)

	for _, f := range fields {
		if f.ArchivedAt != nil {
			continue
		}
		byKey[f.FieldKey] = f
	}
	for _, f := range byKey {
		if f.FieldType != FieldComputed {
			continue
		}
		ast, err := parseFormula(f.Formula)
		if err != nil {
			return nil, err
		}
		refSet := make(map[string]struct{})
		ast.refs(refSet)
		var d []string
		for ref := range refSet {
			if ref == f.FieldKey {
				return nil, fail(ErrInvalid, "formula_cycle", fmt.Sprintf("computed field %s cannot reference itself", f.FieldKey))
			}
			target, ok := byKey[ref]
			if !ok {
				return nil, fail(ErrInvalid, "unknown_formula_field", fmt.Sprintf("formula references unknown field %s", ref))
			}
			if !isNumericFieldType(target.FieldType) {
				return nil, fail(ErrInvalid, "non_numeric_formula_field", fmt.Sprintf("formula field %s must be integer, satang, bps, or computed", ref))
			}
			if target.FieldType == FieldComputed {
				d = append(d, ref)
			}
		}
		asts[f.FieldKey] = ast
		deps[f.FieldKey] = d
	}

	var ordered []compiledField
	state := make(map[string]int, len(asts)) // 0=unvisited, 1=visiting, 2=done
	var visit func(string) error
	visit = func(k string) error {
		switch state[k] {
		case 1:
			return fail(ErrInvalid, "formula_cycle", "cyclic dependency detected across computed fields")
		case 2:
			return nil
		}
		state[k] = 1
		for _, dep := range deps[k] {
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[k] = 2
		ordered = append(ordered, compiledField{field: byKey[k], ast: asts[k]})
		return nil
	}
	for k := range asts {
		if err := visit(k); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

// EvaluateComputedFields evaluates all active computed fields in topological order using int64 math.
func EvaluateComputedFields(fields []Field, data map[string]any) (map[string]any, error) {
	ordered, err := compileComputedOrder(fields)
	if err != nil {
		return nil, err
	}
	vals := make(map[string]int64, len(data)+len(ordered))
	for _, f := range fields {
		if f.ArchivedAt != nil || f.FieldType == FieldComputed || !isNumericFieldType(f.FieldType) {
			continue
		}
		raw, ok := data[f.FieldKey]
		if !ok || raw == nil {
			vals[f.FieldKey] = 0
			continue
		}
		n, err := coerceExactInt64(raw)
		if err != nil {
			return nil, err
		}
		vals[f.FieldKey] = n
	}
	computed := make(map[string]any, len(ordered))
	for _, item := range ordered {
		val, err := item.ast.eval(vals)
		if err != nil {
			return nil, err
		}
		vals[item.field.FieldKey] = val
		computed[item.field.FieldKey] = val
	}
	return computed, nil
}
