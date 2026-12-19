package instance

import (
	"context"
	"fmt"
	"strconv"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// MaxComposedDepth is the deepest composed nesting an instance may hold: a root is at depth 0 and its
// composed children at depth 1. A child past it draws [diag.E_COMPOSITION_DEPTH_EXCEEDED], and the .ys reader
// refuses a document nested past it.
const MaxComposedDepth = 32

// validateCompositions returns each relation's composed children by the relation's declared name.
func (v *Validator) validateCompositions(
	ctx context.Context,
	typ schema.Type,
	props map[string]any,
	collector *diag.Collector,
	prov Provenance,
	base path.Path,
	depth int,
) map[string][]ValidInstance {
	var composed map[string][]ValidInstance

	for rel := range typ.AllCompositions() {
		if err := ctx.Err(); err != nil {
			return composed
		}

		raw := props[rel.FieldName()]
		if value.Absent(raw) {
			if !rel.IsOptional() {
				issue := diag.NewIssue(
					diag.Error,
					diag.E_UNRESOLVED_REQUIRED_COMPOSITION,
					fmt.Sprintf("missing required composition %q", rel.Name()),
				).WithDetail(diag.DetailKeyReason, "absent").
					WithDetail(diag.DetailKeyRelation, rel.Name()).
					WithDetail(diag.DetailKeyJSONField, rel.FieldName())
				diagbuild.PlaceAt(issue, prov, base)
				collector.Collect(issue.Build())
			}
			continue
		}

		children := v.validateComposition(ctx, rel, raw, collector, prov, base.Key(rel.FieldName()), depth)
		if children != nil {
			if composed == nil {
				composed = make(map[string][]ValidInstance)
			}
			composed[rel.Name()] = children
		}
	}
	return composed
}

// validateComposition validates a present composition value at relPath, whose children sit at depth+1. It
// returns nil when it fails, and a non-nil empty slice for an empty composition.
func (v *Validator) validateComposition(
	ctx context.Context,
	rel schema.Relation,
	rawValue any,
	collector *diag.Collector,
	prov Provenance,
	relPath path.Path,
	depth int,
) []ValidInstance {
	arr, ok := value.ListElems(rawValue)
	if !ok {
		collector.Collect(shapeMismatch(rel, fmt.Sprintf("composition %q: expected array, got %s", rel.Name(), kindOf(rawValue)),
			"array", kindOf(rawValue), prov, relPath))
		return nil
	}

	if len(arr) == 0 {
		if !rel.IsOptional() {
			issue := diag.NewIssue(
				diag.Error,
				diag.E_UNRESOLVED_REQUIRED_COMPOSITION,
				fmt.Sprintf("composition %q: required composition cannot be empty", rel.Name()),
			).WithDetail(diag.DetailKeyReason, "empty").
				WithDetail(diag.DetailKeyRelation, rel.Name()).
				WithDetail(diag.DetailKeyJSONField, rel.FieldName())
			diagbuild.PlaceAt(issue, prov, relPath)
			collector.Collect(issue.Build())
			return nil
		}
		return []ValidInstance{}
	}

	// A composition always arrives as an array, so its shape does not settle its multiplicity.
	if !rel.IsMany() && len(arr) > 1 {
		issue := diag.NewIssue(
			diag.Error,
			diag.E_DUPLICATE_COMPOSED_PK,
			fmt.Sprintf("composition %q: (one) cardinality violated, got %d children", rel.Name(), len(arr)),
		).WithDetails(expectedGot("1 child", fmt.Sprintf("%d children", len(arr)))...).
			WithDetail(diag.DetailKeyRelation, rel.Name()).
			WithDetail(diag.DetailKeyJSONField, rel.FieldName())
		diagbuild.PlaceAt(issue, prov, relPath)
		collector.Collect(issue.Build())
		return nil
	}

	childDepth := depth + 1
	if childDepth > MaxComposedDepth {
		issue := diag.NewIssue(
			diag.Error,
			diag.E_COMPOSITION_DEPTH_EXCEEDED,
			fmt.Sprintf("composition %q: composed nesting depth %d exceeds limit %d", rel.Name(), childDepth, MaxComposedDepth),
		).WithDetail(diag.DetailKeyDepth, strconv.Itoa(childDepth)).
			WithDetail(diag.DetailKeyRelation, rel.Name()).
			WithDetail(diag.DetailKeyJSONField, rel.FieldName())
		diagbuild.PlaceAt(issue, prov, relPath)
		collector.Collect(issue.Build())
		return nil
	}

	// Each child keeps its position in the caller's array, since the shape filter below drops some.
	childRaws := make([]RawInstance, 0, len(arr))
	childBases := make([]path.Path, 0, len(arr))
	inputIndex := make([]int, 0, len(arr))
	for i, elem := range arr {
		childObj, ok := toMapOfAny(elem)
		if !ok {
			collector.Collect(shapeMismatch(rel, "composition child must be an object, got "+kindOf(elem),
				"object", kindOf(elem), prov, relPath.Index(i)))
			continue
		}

		childBase := relPath.Index(i)
		var childProv Provenance
		if !prov.IsZero() {
			childProv = NewProvenance(prov.SourceName(), childBase, prov.Span())
		}
		childRaws = append(childRaws, RawInstance{Properties: childObj, Provenance: childProv})
		childBases = append(childBases, childBase)
		inputIndex = append(inputIndex, i)
	}

	// The relation detail is the innermost one, so an outer level adds no second entry under the same keys.
	relationDetails := pathRelation(rel.Name(), rel.FieldName())
	validChildren, childType := v.validateComposedBatch(ctx, rel, childRaws, childBases, childDepth, func(res diag.Result) {
		collector.MergeFunc(res, func(issue diag.Issue) diag.Issue {
			if hasDetailKey(issue, diag.DetailKeyRelation) || hasDetailKey(issue, diag.DetailKeyJSONField) {
				return issue
			}
			return diag.FromIssue(issue).WithDetails(relationDetails...).Build()
		})
	})

	// A composed child of a type with no primary key is identified by its index.
	if len(validChildren) > 0 {
		if childType.HasPrimaryKey() {
			seenPKs := make(map[string]int)
			for i, child := range validChildren {
				if child.IsZero() {
					continue
				}
				pkStr := child.PrimaryKey().String()
				if firstIdx, exists := seenPKs[pkStr]; exists {
					issue := diag.NewIssue(
						diag.Error,
						diag.E_DUPLICATE_COMPOSED_PK,
						fmt.Sprintf("duplicate primary key in composed children at indices %d and %d", firstIdx, inputIndex[i]),
					).WithDetail(diag.DetailKeyRelation, rel.Name()).
						WithDetail(diag.DetailKeyJSONField, rel.FieldName()).
						WithDetail(diag.DetailKeyPK, pkStr)
					diagbuild.PlaceAt(issue, prov, relPath.Index(inputIndex[i]))
					collector.Collect(issue.Build())
				} else {
					seenPKs[pkStr] = inputIndex[i]
				}
			}
		}
	}

	if collector.HasErrors() {
		return nil
	}
	return validChildren
}

func hasDetailKey(issue diag.Issue, key string) bool {
	for _, d := range issue.Details() {
		if d.Key == key {
			return true
		}
	}
	return false
}
