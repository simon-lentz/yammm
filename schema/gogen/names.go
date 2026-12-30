package gogen

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/schema"
)

// goExportedIdent converts a yammm name to an exported Go identifier. Its UpperCamelCase form takes "X_" when
// it starts with an ASCII digit, and "X" when it is empty or starts with another rune not in upper or title
// case.
func goExportedIdent(name string, inits map[string]bool) string {
	out := upperCamel(name, inits)
	first, _ := utf8.DecodeRuneInString(out)
	switch {
	case '0' <= first && first <= '9':
		return "X_" + out
	case !unicode.IsUpper(first) && !unicode.IsTitle(first):
		return "X" + out
	}
	return out
}

// goPackageName lowers a schema name into a package name and drops its underscores. A keyword, "main", "init"
// and a predeclared identifier, which an importing file would lose, take "_", as does [ignoredPackage].
func goPackageName(name string) string {
	out := strings.ReplaceAll(strings.ToLower(name), "_", "")
	if token.IsKeyword(out) || types.Universe.Lookup(out) != nil || out == "main" || out == "init" || out == ignoredPackage {
		return out + "_"
	}
	return out
}

// The words that open each family's exact spelling. None ends in "X" and none is "EDGE", which keeps every
// exact spelling off every bare one.
const (
	wordType            = "Type"
	wordDataType        = "DataType"
	wordAssociation     = "Association"
	wordEnum            = "Enum"
	wordAssociationEnum = "AssociationEnum"
	wordElement         = "Element"
	wordConst           = "Const"
	wordField           = "Field"
	wordLabel           = "Label"
	wordRel             = "Rel"
)

// exactSpelling is word, "_", and each identity part written by [exactPart], joined by "__". The package
// doc's Names section states why no other entity can hold it.
func exactSpelling(word string, parts ...string) string {
	written := make([]string, len(parts))
	for i, p := range parts {
		written[i] = exactPart(p)
	}
	return word + "_" + strings.Join(written, "__")
}

// exactPart writes s with every letter and digit kept and every other rune as "_<hex>_", its code point in
// upper-case hexadecimal.
func exactPart(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		fmt.Fprintf(&b, "_%X_", r)
	}
	return b.String()
}

// constExact is a value constant's exact spelling: its enum's, whose word fixes how many parts follow, and
// the value as one more part.
func constExact(enumExact, value string) string {
	return wordConst + "_" + enumExact + "__" + exactPart(value)
}

// reservedNames are the identifiers gogen emits or once emitted. Freeing one would move the emitted name of
// an entity that claims it.
//
//nolint:gochecknoglobals // Intentional: static reserved-name list.
var reservedNames = []string{
	"Graph",
	"SerializedModel",
	"SerializedModelEntry",
	"SerializedSources",
	"SerializedEntry",
	"SchemaHash",
	dateGoName,
}

type enumKey struct {
	owner, property string
}

type constKey struct {
	enum, value string
}

// nameTable holds the Go name of every top-level declaration a schema entity gives.
type nameTable struct {
	inits       map[string]bool
	types       map[schema.TypeID]string
	dataTypes   map[schema.DataType]string
	dtKeys      map[schema.DataType]string // exact spellings
	edges       map[schema.Relation]string
	inlineEnum  map[enumKey]string
	enumKeys    map[enumKey]string // exact spellings
	elements    map[schema.DataType]string
	elementKeys map[schema.DataType]string // exact spellings
	consts      map[constKey]string
	labels      map[schema.TypeID]string // empty without [WithLabels]
	rels        map[string]string        // by relation name, and empty without [WithLabels]
}

// claim is one entity's two spellings and where its assigned name is kept.
type claim struct {
	bare, exact string
	assign      func(name string)
}

// buildNameTable names every declaration by the package doc's Names rule. It counts every bare spelling
// before it assigns any name, so no name depends on the order of the claims.
func buildNameTable(s schema.Schema, inits map[string]bool, edges []edgeRec, written graphNames) *nameTable {
	nt := &nameTable{
		inits:       inits,
		types:       map[schema.TypeID]string{},
		dataTypes:   map[schema.DataType]string{},
		dtKeys:      map[schema.DataType]string{},
		edges:       map[schema.Relation]string{},
		inlineEnum:  map[enumKey]string{},
		enumKeys:    map[enumKey]string{},
		elements:    map[schema.DataType]string{},
		elementKeys: map[schema.DataType]string{},
		consts:      map[constKey]string{},
		labels:      map[schema.TypeID]string{},
		rels:        map[string]string{},
	}
	var claims []claim
	enumValues := func(bare, exact string, values []string) {
		for _, v := range values {
			key := constKey{enum: exact, value: v}
			claims = append(claims, claim{
				bare:   bare + nt.ident(v),
				exact:  constExact(exact, v),
				assign: func(name string) { nt.consts[key] = name },
			})
		}
	}
	inlineEnums := func(ownerBare, ownerWord string, ownerParts []string, props []schema.Property) {
		ownerKey := exactSpelling(ownerWord, ownerParts...)
		enumWord := wordEnum
		if ownerWord == wordAssociation {
			enumWord = wordAssociationEnum
		}
		for _, p := range props {
			ec, ok := inlineEnum(p.Constraint())
			if !ok {
				continue
			}
			key := enumKey{owner: ownerKey, property: p.Name()}
			bare := ownerBare + nt.ident(p.Name())
			exact := exactSpelling(enumWord, append(slices.Clone(ownerParts), p.Name())...)
			nt.enumKeys[key] = exact
			claims = append(claims, claim{bare: bare, exact: exact, assign: func(name string) { nt.inlineEnum[key] = name }})
			enumValues(bare, exact, ec.Values())
		}
	}

	for sc := range s.Closure() {
		for t := range sc.Types() {
			id := t.ID()
			claims = append(claims, claim{bare: nt.ident(t.Name()), exact: typeKey(t), assign: func(name string) { nt.types[id] = name }})
		}
		for dt := range sc.DataTypes() {
			bare := nt.ident(dt.Name())
			exact := exactSpelling(wordDataType, sc.Name(), dt.Name())
			nt.dtKeys[dt] = exact
			claims = append(claims, claim{bare: bare, exact: exact, assign: func(name string) { nt.dataTypes[dt] = name }})
			if lc, isList := dt.Constraint().(schema.ListConstraint); isList {
				if ec, ok := inlineEnum(lc); ok {
					elemBare := bare + "Element"
					elemExact := exactSpelling(wordElement, sc.Name(), dt.Name())
					nt.elementKeys[dt] = elemExact
					claims = append(claims, claim{bare: elemBare, exact: elemExact, assign: func(name string) { nt.elements[dt] = name }})
					enumValues(elemBare, elemExact, ec.Values())
				}
			}
			if ec, ok := dt.Constraint().(schema.EnumConstraint); ok {
				enumValues(bare, exact, ec.Values())
			}
		}
	}
	for sc := range s.Closure() {
		for t := range sc.Types() {
			inlineEnums(nt.ident(t.Name()), wordType, []string{t.SchemaName(), t.Name()}, slices.Collect(t.AllProperties()))
		}
	}
	for _, e := range edges {
		rel := e.rel
		bare := "EDGE_" + nt.ident(e.owner.Name()) + "_" + rel.FieldName() + "_" + nt.ident(e.target.Name())
		parts := []string{e.owner.SchemaName(), e.owner.Name(), rel.Name()}
		claims = append(claims, claim{bare: bare, exact: edgeKey(e), assign: func(name string) { nt.edges[rel] = name }})
		inlineEnums(bare, wordAssociation, parts, slices.Collect(rel.Properties()))
	}
	for _, t := range written.types {
		id := t.ID()
		claims = append(claims, claim{
			bare:   wordLabel + nt.ident(t.Name()),
			exact:  exactSpelling(wordLabel, t.SchemaName(), t.Name()),
			assign: func(name string) { nt.labels[id] = name },
		})
	}
	for _, rel := range written.rels {
		relName := rel.Name()
		claims = append(claims, claim{
			bare:   wordRel + nt.ident(rel.FieldName()),
			exact:  exactSpelling(wordRel, relName),
			assign: func(name string) { nt.rels[relName] = name },
		})
	}

	claimants := map[string]int{}
	for _, r := range reservedNames {
		claimants[r]++
	}
	for _, c := range claims {
		claimants[c.bare]++
	}
	for _, c := range claims {
		if claimants[c.bare] == 1 {
			c.assign(c.bare)
		} else {
			c.assign(c.exact)
		}
	}
	return nt
}

// typeKey is t's exact spelling, which also keys its struct as an enum owner.
func typeKey(t schema.Type) string {
	return exactSpelling(wordType, t.SchemaName(), t.Name())
}

// edgeKey is an association's exact spelling, which also keys its EDGE_ struct as an enum owner.
func edgeKey(e edgeRec) string {
	return exactSpelling(wordAssociation, e.owner.SchemaName(), e.owner.Name(), e.rel.Name())
}

func (nt *nameTable) ident(name string) string {
	return goExportedIdent(name, nt.inits)
}

// fieldWire is one struct field before it is named: its wire key, unique in its struct, and its bare Go
// spelling.
type fieldWire struct {
	wire, bare string
}

// fieldNames names every field of one struct, by wire key: the bare spelling when no other field claims it and
// none of the struct's methods has it, or else "Field_" and the key.
func fieldNames(fields []fieldWire, methods ...string) map[string]string {
	claimants := map[string]int{}
	for _, m := range methods {
		claimants[m]++
	}
	for _, f := range fields {
		claimants[f.bare]++
	}
	names := make(map[string]string, len(fields))
	for _, f := range fields {
		if claimants[f.bare] == 1 {
			names[f.wire] = f.bare
		} else {
			names[f.wire] = wordField + "_" + f.wire
		}
	}
	return names
}
