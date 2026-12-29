package agydb

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var errUnsupportedDDL = errors.New("agydb: unsupported table DDL")

type defaultKind int

const (
	defaultNull defaultKind = iota
	defaultInt
	defaultFloat
	defaultString
	defaultBlob
)

type columnDefault struct {
	kind   defaultKind
	intVal int64
	fltVal float64
	strVal string
	blbVal []byte
}

type tableColumn struct {
	Name         string // lowercased identifier
	RawType      string // trimmed uppercase type tokens
	IsRowidAlias bool
	HasDefault   bool
	Default      columnDefault
}

type tableSchema struct {
	Name          string
	Columns       []tableColumn
	RowidAliasCol int // -1 if no column aliases rowid
}

func (ts *tableSchema) columnIndex(name string) int {
	want := strings.ToLower(name)
	for i, c := range ts.Columns {
		if c.Name == want {
			return i
		}
	}
	return -1
}

type sqlTokKind int

const (
	tokWord sqlTokKind = iota
	tokIdent
	tokString
	tokBlob
	tokNumber
	tokLParen
	tokRParen
	tokComma
	tokSemi
	tokPlus
	tokMinus
	tokOther
)

type sqlToken struct {
	kind sqlTokKind
	val  string
}

func lexSQL(src string) ([]sqlToken, error) {
	var toks []sqlToken
	i := 0
	n := len(src)
	for i < n {
		ch := src[i]
		// Skip whitespace.
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == '\f' {
			i++
			continue
		}
		// Line comment -- ...
		if ch == '-' && i+1 < n && src[i+1] == '-' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment /* ... */
		if ch == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			closed := false
			for i+1 < n {
				if src[i] == '*' && src[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("%w: unterminated block comment", errUnsupportedDDL)
			}
			continue
		}
		// Blob literal X'...' or x'...'
		if (ch == 'x' || ch == 'X') && i+1 < n && src[i+1] == '\'' {
			i += 2
			start := i
			for i < n && src[i] != '\'' {
				i++
			}
			if i >= n {
				return nil, fmt.Errorf("%w: unterminated blob literal", errUnsupportedDDL)
			}
			toks = append(toks, sqlToken{kind: tokBlob, val: src[start:i]})
			i++
			continue
		}
		// Single-quoted string literal '...'
		if ch == '\'' {
			s, next, err := readQuotedSQL(src, i, '\'')
			if err != nil {
				return nil, err
			}
			toks = append(toks, sqlToken{kind: tokString, val: s})
			i = next
			continue
		}
		// Double-quoted or backtick-quoted identifier.
		if ch == '"' || ch == '`' {
			s, next, err := readQuotedSQL(src, i, ch)
			if err != nil {
				return nil, err
			}
			toks = append(toks, sqlToken{kind: tokIdent, val: s})
			i = next
			continue
		}
		// Bracketed identifier [...]
		if ch == '[' {
			i++
			start := i
			for i < n && src[i] != ']' {
				i++
			}
			if i >= n {
				return nil, fmt.Errorf("%w: unterminated bracket identifier", errUnsupportedDDL)
			}
			toks = append(toks, sqlToken{kind: tokIdent, val: src[start:i]})
			i++
			continue
		}
		// Punctuation.
		switch ch {
		case '(':
			toks = append(toks, sqlToken{kind: tokLParen, val: "("})
			i++
			continue
		case ')':
			toks = append(toks, sqlToken{kind: tokRParen, val: ")"})
			i++
			continue
		case ',':
			toks = append(toks, sqlToken{kind: tokComma, val: ","})
			i++
			continue
		case ';':
			toks = append(toks, sqlToken{kind: tokSemi, val: ";"})
			i++
			continue
		case '+':
			toks = append(toks, sqlToken{kind: tokPlus, val: "+"})
			i++
			continue
		case '-':
			toks = append(toks, sqlToken{kind: tokMinus, val: "-"})
			i++
			continue
		}
		// Numbers.
		if ch >= '0' && ch <= '9' {
			start := i
			if ch == '0' && i+1 < n && (src[i+1] == 'x' || src[i+1] == 'X') {
				i += 2
				for i < n && isHexDigit(src[i]) {
					i++
				}
			} else {
				for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '.') {
					i++
				}
				if i < n && (src[i] == 'e' || src[i] == 'E') {
					i++
					if i < n && (src[i] == '+' || src[i] == '-') {
						i++
					}
					for i < n && src[i] >= '0' && src[i] <= '9' {
						i++
					}
				}
			}
			toks = append(toks, sqlToken{kind: tokNumber, val: src[start:i]})
			continue
		}
		// Unquoted words / identifiers.
		if isWordStart(ch) {
			start := i
			i++
			for i < n && isWordCont(src[i]) {
				i++
			}
			toks = append(toks, sqlToken{kind: tokWord, val: src[start:i]})
			continue
		}
		toks = append(toks, sqlToken{kind: tokOther, val: src[i : i+1]})
		i++
	}
	return toks, nil
}

func readQuotedSQL(src string, start int, quote byte) (string, int, error) {
	var b strings.Builder
	i := start + 1
	n := len(src)
	for i < n {
		if src[i] == quote {
			if i+1 < n && src[i+1] == quote {
				b.WriteByte(quote)
				i += 2
				continue
			}
			return b.String(), i + 1, nil
		}
		b.WriteByte(src[i])
		i++
	}
	return "", 0, fmt.Errorf("%w: unterminated quoted token", errUnsupportedDDL)
}

func isWordStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b >= 0x80
}

func isWordCont(b byte) bool {
	return isWordStart(b) || (b >= '0' && b <= '9') || b == '$'
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isKW(tok sqlToken, kw string) bool {
	return tok.kind == tokWord && strings.EqualFold(tok.val, kw)
}

func parseCreateTableDDL(ddl string) (*tableSchema, error) {
	toks, err := lexSQL(ddl)
	if err != nil {
		return nil, err
	}
	pos := 0
	if pos >= len(toks) || !isKW(toks[pos], "CREATE") {
		return nil, fmt.Errorf("%w: expected CREATE", errUnsupportedDDL)
	}
	pos++
	if pos < len(toks) && (isKW(toks[pos], "TEMP") || isKW(toks[pos], "TEMPORARY")) {
		pos++
	}
	if pos < len(toks) && isKW(toks[pos], "VIRTUAL") {
		return nil, fmt.Errorf("%w: virtual table is not supported", errUnsupportedDDL)
	}
	if pos >= len(toks) || !isKW(toks[pos], "TABLE") {
		return nil, fmt.Errorf("%w: expected TABLE", errUnsupportedDDL)
	}
	pos++
	// Optional IF NOT EXISTS
	if pos+2 < len(toks) && isKW(toks[pos], "IF") && isKW(toks[pos+1], "NOT") && isKW(toks[pos+2], "EXISTS") {
		pos += 3
	}
	// Table name (optional schema.name)
	if pos >= len(toks) {
		return nil, fmt.Errorf("%w: missing table name", errUnsupportedDDL)
	}
	tableName := toks[pos].val
	pos++
	if pos+1 < len(toks) && toks[pos].val == "." {
		pos++
		tableName = toks[pos].val
		pos++
	}

	if pos >= len(toks) || toks[pos].kind != tokLParen {
		return nil, fmt.Errorf("%w: expected '(' after table name", errUnsupportedDDL)
	}
	openIdx := pos
	closeIdx, err := findMatchingRParen(toks, openIdx)
	if err != nil {
		return nil, err
	}

	// Check trailing table options after ')' for WITHOUT ROWID.
	tail := toks[closeIdx+1:]
	for i := 0; i < len(tail); i++ {
		if isKW(tail[i], "WITHOUT") && i+1 < len(tail) && isKW(tail[i+1], "ROWID") {
			return nil, fmt.Errorf("%w: WITHOUT ROWID table is not supported", errUnsupportedDDL)
		}
	}

	// Split body tokens between openIdx and closeIdx by top-level commas.
	items := splitTopLevelCommas(toks[openIdx+1 : closeIdx])

	ts := &tableSchema{
		Name:          strings.ToLower(tableName),
		RowidAliasCol: -1,
	}

	var tablePKCols []string
	hasTablePK := false

	for _, item := range items {
		if len(item) == 0 {
			continue
		}
		if isTableConstraintStart(item) {
			pkCols, isPK, err := parseTableConstraint(item)
			if err != nil {
				return nil, err
			}
			if isPK {
				hasTablePK = true
				tablePKCols = pkCols
			}
			continue
		}
		col, isInlineRowidAlias, err := parseColumnDef(item)
		if err != nil {
			return nil, err
		}
		colIdx := len(ts.Columns)
		if isInlineRowidAlias {
			col.IsRowidAlias = true
			ts.RowidAliasCol = colIdx
		}
		ts.Columns = append(ts.Columns, col)
	}

	// Rule 2: table-level single-column PRIMARY KEY (col) where col has exact type "INTEGER".
	if hasTablePK && len(tablePKCols) == 1 && ts.RowidAliasCol < 0 {
		idx := ts.columnIndex(tablePKCols[0])
		if idx >= 0 && strings.EqualFold(ts.Columns[idx].RawType, "INTEGER") {
			ts.Columns[idx].IsRowidAlias = true
			ts.RowidAliasCol = idx
		}
	}

	return ts, nil
}

func findMatchingRParen(toks []sqlToken, openIdx int) (int, error) {
	depth := 0
	for i := openIdx; i < len(toks); i++ {
		if toks[i].kind == tokLParen {
			depth++
		} else if toks[i].kind == tokRParen {
			depth--
			if depth == 0 {
				return i, nil
			}
		}
	}
	return -1, fmt.Errorf("%w: unmatched '('", errUnsupportedDDL)
}

func splitTopLevelCommas(toks []sqlToken) [][]sqlToken {
	var parts [][]sqlToken
	depth := 0
	start := 0
	for i, tok := range toks {
		switch tok.kind {
		case tokLParen:
			depth++
		case tokRParen:
			if depth > 0 {
				depth--
			}
		case tokComma:
			if depth == 0 {
				parts = append(parts, toks[start:i])
				start = i + 1
			}
		}
	}
	if start < len(toks) {
		parts = append(parts, toks[start:])
	}
	return parts
}

func isTableConstraintStart(item []sqlToken) bool {
	if len(item) == 0 {
		return false
	}
	i := 0
	if isKW(item[i], "CONSTRAINT") {
		i += 2
		if i >= len(item) {
			return false
		}
	}
	switch {
	case isKW(item[i], "PRIMARY") && i+1 < len(item) && isKW(item[i+1], "KEY"):
		return true
	case isKW(item[i], "UNIQUE"), isKW(item[i], "CHECK"):
		return true
	case isKW(item[i], "FOREIGN") && i+1 < len(item) && isKW(item[i+1], "KEY"):
		return true
	default:
		return false
	}
}

func parseTableConstraint(item []sqlToken) (pkCols []string, isPK bool, err error) {
	i := 0
	if isKW(item[i], "CONSTRAINT") {
		i += 2
		if i >= len(item) {
			return nil, false, nil
		}
	}
	if !(isKW(item[i], "PRIMARY") && i+1 < len(item) && isKW(item[i+1], "KEY")) {
		return nil, false, nil
	}
	i += 2
	if i >= len(item) || item[i].kind != tokLParen {
		return nil, false, fmt.Errorf("%w: expected '(' after PRIMARY KEY", errUnsupportedDDL)
	}
	closeIdx, err := findMatchingRParen(item, i)
	if err != nil {
		return nil, false, err
	}
	colItems := splitTopLevelCommas(item[i+1 : closeIdx])
	cols := make([]string, 0, len(colItems))
	for _, ci := range colItems {
		if len(ci) == 0 {
			continue
		}
		cols = append(cols, strings.ToLower(ci[0].val))
	}
	return cols, true, nil
}

func isColumnConstraintKeyword(toks []sqlToken, i int) bool {
	if i >= len(toks) || toks[i].kind != tokWord {
		return false
	}
	w := strings.ToUpper(toks[i].val)
	switch w {
	case "CONSTRAINT", "PRIMARY", "NOT", "NULL", "UNIQUE", "CHECK", "DEFAULT", "COLLATE", "REFERENCES", "GENERATED", "AS":
		return true
	default:
		return false
	}
}

func parseColumnDef(item []sqlToken) (tableColumn, bool, error) {
	if len(item) == 0 {
		return tableColumn{}, false, fmt.Errorf("%w: empty column def", errUnsupportedDDL)
	}
	col := tableColumn{
		Name: strings.ToLower(item[0].val),
	}
	i := 1
	// Collect type tokens until a column constraint starts.
	var typeParts []string
	for i < len(item) && !isColumnConstraintKeyword(item, i) {
		if item[i].kind == tokLParen {
			closeIdx, err := findMatchingRParen(item, i)
			if err != nil {
				return tableColumn{}, false, err
			}
			// Type precision like VARCHAR(255) is ignored for exact "INTEGER" check.
			typeParts = append(typeParts, "(...)")
			i = closeIdx + 1
			continue
		}
		typeParts = append(typeParts, strings.ToUpper(item[i].val))
		i++
	}
	col.RawType = strings.Join(typeParts, " ")

	isInlineRowidAlias := false

	// Parse column constraints.
	for i < len(item) {
		if isKW(item[i], "CONSTRAINT") {
			i += 2
			continue
		}
		switch {
		case isKW(item[i], "GENERATED"):
			return tableColumn{}, false, fmt.Errorf("%w: generated column is not supported", errUnsupportedDDL)
		case isKW(item[i], "AS"):
			return tableColumn{}, false, fmt.Errorf("%w: generated AS column is not supported", errUnsupportedDDL)
		case isKW(item[i], "PRIMARY") && i+1 < len(item) && isKW(item[i+1], "KEY"):
			i += 2
			isDesc := false
			if i < len(item) && isKW(item[i], "ASC") {
				i++
			} else if i < len(item) && isKW(item[i], "DESC") {
				isDesc = true
				i++
			}
			// Skip optional ON CONFLICT <clause> and AUTOINCREMENT.
			if i+2 < len(item) && isKW(item[i], "ON") && isKW(item[i+1], "CONFLICT") {
				i += 3
			}
			if i < len(item) && isKW(item[i], "AUTOINCREMENT") {
				i++
			}
			// Rule 1 & Rule 3 & Rule 4: ONLY exact "INTEGER PRIMARY KEY [ASC]" (not INT, not DESC) aliases rowid.
			if strings.EqualFold(col.RawType, "INTEGER") && !isDesc {
				isInlineRowidAlias = true
			}
		case isKW(item[i], "DEFAULT"):
			i++
			def, nextI, err := parseLiteralDefault(item, i)
			if err != nil {
				return tableColumn{}, false, err
			}
			col.HasDefault = true
			col.Default = def
			i = nextI
		case isKW(item[i], "CHECK"):
			i++
			if i < len(item) && item[i].kind == tokLParen {
				closeIdx, err := findMatchingRParen(item, i)
				if err != nil {
					return tableColumn{}, false, err
				}
				i = closeIdx + 1
			}
		default:
			if item[i].kind == tokLParen {
				closeIdx, err := findMatchingRParen(item, i)
				if err != nil {
					return tableColumn{}, false, err
				}
				i = closeIdx + 1
			} else {
				i++
			}
		}
	}

	return col, isInlineRowidAlias, nil
}

func parseLiteralDefault(toks []sqlToken, i int) (columnDefault, int, error) {
	if i >= len(toks) {
		return columnDefault{}, i, fmt.Errorf("%w: missing DEFAULT value", errUnsupportedDDL)
	}
	// Parenthesized literal like DEFAULT (-1) or DEFAULT (3); reject expressions like DEFAULT (idx + 1).
	if toks[i].kind == tokLParen {
		closeIdx, err := findMatchingRParen(toks, i)
		if err != nil {
			return columnDefault{}, i, err
		}
		inner := toks[i+1 : closeIdx]
		def, consumed, err := parseSingleConstantLiteral(inner, 0)
		if err != nil || consumed != len(inner) {
			return columnDefault{}, i, fmt.Errorf("%w: non-constant DEFAULT expression is not supported", errUnsupportedDDL)
		}
		return def, closeIdx + 1, nil
	}
	return parseSingleConstantLiteral(toks, i)
}

func parseSingleConstantLiteral(toks []sqlToken, i int) (columnDefault, int, error) {
	if i >= len(toks) {
		return columnDefault{}, i, fmt.Errorf("%w: missing literal", errUnsupportedDDL)
	}
	tok := toks[i]
	if isKW(tok, "NULL") {
		return columnDefault{kind: defaultNull}, i + 1, nil
	}
	if isKW(tok, "TRUE") {
		return columnDefault{kind: defaultInt, intVal: 1}, i + 1, nil
	}
	if isKW(tok, "FALSE") {
		return columnDefault{kind: defaultInt, intVal: 0}, i + 1, nil
	}
	if isKW(tok, "CURRENT_TIMESTAMP") || isKW(tok, "CURRENT_DATE") || isKW(tok, "CURRENT_TIME") {
		return columnDefault{}, i, fmt.Errorf("%w: non-constant DEFAULT %s is not supported", errUnsupportedDDL, tok.val)
	}
	if tok.kind == tokString {
		return columnDefault{kind: defaultString, strVal: tok.val}, i + 1, nil
	}
	if tok.kind == tokBlob {
		b, err := hex.DecodeString(tok.val)
		if err != nil {
			return columnDefault{}, i, fmt.Errorf("%w: invalid hex blob default", errUnsupportedDDL)
		}
		return columnDefault{kind: defaultBlob, blbVal: b}, i + 1, nil
	}
	sign := ""
	if tok.kind == tokPlus || tok.kind == tokMinus {
		sign = tok.val
		i++
		if i >= len(toks) || toks[i].kind != tokNumber {
			return columnDefault{}, i, fmt.Errorf("%w: expected numeric literal after sign", errUnsupportedDDL)
		}
		tok = toks[i]
	}
	if tok.kind == tokNumber {
		raw := sign + tok.val
		if !strings.ContainsAny(raw, ".eE") {
			if n, err := strconv.ParseInt(raw, 0, 64); err == nil {
				return columnDefault{kind: defaultInt, intVal: n}, i + 1, nil
			}
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return columnDefault{}, i, fmt.Errorf("%w: invalid numeric default %q", errUnsupportedDDL, raw)
		}
		return columnDefault{kind: defaultFloat, fltVal: f}, i + 1, nil
	}
	return columnDefault{}, i, fmt.Errorf("%w: non-constant DEFAULT token %q", errUnsupportedDDL, tok.val)
}
