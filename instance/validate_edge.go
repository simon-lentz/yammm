package instance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// fkPrefix leads the field that holds one component of a target's key: _target_<primary key property>.
const fkPrefix = "_target_"

// validateEdges returns each association's data by the association's declared name.
func (v *Validator) validateEdges(
	ctx context.Context,
	typ schema.Type,
	props map[string]any,
	collector *diag.Collector,
	prov Provenance,
	base path.Path,
) map[string]ValidEdgeData {
	var edges map[string]ValidEdgeData

	for rel := range typ.AllAssociations() {
		if err := ctx.Err(); err != nil {
			return edges
		}

		// An absent association is graph.Graph.Check's to judge.
		raw := props[rel.FieldName()]
		if value.Absent(raw) {
			continue
		}

		edgeData := v.validateEdgeData(ctx, rel, raw, collector, prov, base.Key(rel.FieldName()))
		if edges == nil {
			edges = make(map[string]ValidEdgeData)
		}
		// Zero data comes with an error or a cancellation, and on each the caller discards the map.
		edges[rel.Name()] = edgeData
	}

	return edges
}

// validateEdgeData validates a present association value at relPath.
func (v *Validator) validateEdgeData(
	ctx context.Context,
	rel schema.Relation,
	rawValue any,
	collector *diag.Collector,
	prov Provenance,
	relPath path.Path,
) ValidEdgeData {
	if rel.IsMany() {
		arr, ok := toSliceOfAny(rawValue)
		if !ok {
			collector.Collect(shapeMismatch(rel, "edge "+rel.Name()+": expected array, got "+kindOf(rawValue),
				"array", kindOf(rawValue), prov, relPath))
			return ValidEdgeData{}
		}

		// An empty array is valid here, and graph.Graph.Check judges it under a required association.
		targets := make([]ValidEdgeTarget, 0, len(arr))
		// Two listings of one target can carry different edge properties, so a repeat is refused rather than
		// one kept.
		var listedAt map[string]int
		for i, elem := range arr {
			if err := ctx.Err(); err != nil {
				return ValidEdgeData{}
			}
			target := v.validateEdgeTarget(rel, elem, collector, prov, relPath.Index(i))
			if target == nil {
				continue
			}
			key := target.targetKey.String()
			if first, repeated := listedAt[key]; repeated {
				issue := diag.NewIssue(diag.Error, diag.E_DUPLICATE_EDGE,
					fmt.Sprintf("edge %s: target key %s listed at indices %d and %d", rel.Name(), diag.CutValue(key), first, i)).
					WithDetails(pathRelation(rel.Name(), rel.FieldName())...).
					WithDetail(diag.DetailKeyTargetPK, key)
				diagbuild.PlaceAt(issue, prov, relPath.Index(i))
				collector.Collect(issue.Build())
				continue
			}
			if listedAt == nil {
				listedAt = make(map[string]int, len(arr))
			}
			listedAt[key] = i
			targets = append(targets, *target)
		}
		return ValidEdgeData{&validEdgeDataState{targets: targets}}
	}

	obj, ok := toMapOfAny(rawValue)
	if !ok {
		collector.Collect(shapeMismatch(rel, "edge "+rel.Name()+": expected object, got "+kindOf(rawValue),
			"object", kindOf(rawValue), prov, relPath))
		return ValidEdgeData{}
	}
	target := v.validateEdgeTarget(rel, obj, collector, prov, relPath)
	if target == nil {
		return ValidEdgeData{}
	}
	return ValidEdgeData{&validEdgeDataState{targets: []ValidEdgeTarget{*target}}}
}

// shapeMismatch is the E_EDGE_SHAPE_MISMATCH for a value of shape got where expected is wanted.
func shapeMismatch(rel schema.Relation, message, expected, got string, prov Provenance, at path.Path) diag.Issue {
	issue := diag.NewIssue(diag.Error, diag.E_EDGE_SHAPE_MISMATCH, message).
		WithDetails(expectedGot(expected, got)...).
		WithDetails(pathRelation(rel.Name(), rel.FieldName())...)
	return diagbuild.PlaceAt(issue, prov, at).Build()
}

// unknownEdgeField is the E_UNKNOWN_EDGE_FIELD for a key of the edge object at targetPath that names no
// member of rel.
func unknownEdgeField(rel schema.Relation, name string, prov Provenance, targetPath path.Path) diag.Issue {
	issue := diag.NewIssue(diag.Error, diag.E_UNKNOWN_EDGE_FIELD, "unknown field in edge object: "+diag.QuoteValue(name)).
		WithDetails(relationField(rel.Name(), name)...)
	return diagbuild.PlaceAt(issue, prov, targetPath.Key(name)).Build()
}

// missingTargetFields is the issue for an edge object at targetPath that holds only present of the target-key
// fields expected.
func missingTargetFields(rel schema.Relation, expected, present []string, prov Provenance, targetPath path.Path) diag.Issue {
	all := strings.Join(expected, ", ")
	if len(present) == 0 {
		issue := diag.NewIssue(diag.Error, diag.E_MISSING_FK_TARGET, "missing FK field(s): "+all).
			WithDetail(diag.DetailKeyRelation, rel.Name()).
			WithDetail(diag.DetailKeyExpected, all)
		return diagbuild.PlaceAt(issue, prov, targetPath).Build()
	}
	missing := slices.DeleteFunc(slices.Clone(expected), func(f string) bool { return slices.Contains(present, f) })
	issue := diag.NewIssue(diag.Error, diag.E_PARTIAL_COMPOSITE_FK, "incomplete composite FK: missing "+strings.Join(missing, ", ")).
		WithDetail(diag.DetailKeyRelation, rel.Name()).
		WithDetails(expectedGot(all, strings.Join(present, ", "))...)
	return diagbuild.PlaceAt(issue, prov, targetPath).Build()
}

// targetKeyFields returns the edge-object field of each of the target's primary keys pks.
func targetKeyFields(pks []schema.Property) []string {
	fields := make([]string, len(pks))
	for i, pk := range pks {
		fields[i] = fkPrefix + pk.Name()
	}
	return fields
}

// checkIssue classifies an error of [checkValueRecovering]: a recovered panic is a Fatal E_INTERNAL with its
// stack, and any other is E_CONSTRAINT_FAIL or E_TYPE_MISMATCH.
func checkIssue(err error, message string) *diag.IssueBuilder {
	if internalErr, ok := errors.AsType[*internalError](err); ok {
		return diag.NewIssue(diag.Fatal, diag.E_INTERNAL, internalErr.Error()).
			WithDetail(diag.DetailKeyStackTrace, internalErr.Stack)
	}
	code := diag.E_TYPE_MISMATCH
	if checkErr, ok := errors.AsType[*value.CheckError](err); ok && checkErr.Kind == value.KindConstraintFail {
		code = diag.E_CONSTRAINT_FAIL
	}
	return diag.NewIssue(diag.Error, code, message+": "+err.Error())
}

// coercionIssue classifies an error of [coerceValueRecovering]: a recovered panic is a Fatal E_INTERNAL with
// its stack, and any other is E_TYPE_MISMATCH.
func coercionIssue(err error, message string) *diag.IssueBuilder {
	if internalErr, ok := errors.AsType[*internalError](err); ok {
		return diag.NewIssue(diag.Fatal, diag.E_INTERNAL, internalErr.Error()).
			WithDetail(diag.DetailKeyStackTrace, internalErr.Stack)
	}
	return diag.NewIssue(diag.Error, diag.E_TYPE_MISMATCH, message+": coercion error: "+err.Error())
}

// validateEdgeTarget validates one edge object at targetPath, and returns nil when it fails. A target-key
// field holding a [value.Resolved] gives the key its component unjudged.
func (v *Validator) validateEdgeTarget(
	rel schema.Relation,
	elem any,
	collector *diag.Collector,
	prov Provenance,
	targetPath path.Path,
) *ValidEdgeTarget {
	// The parent applies the issue limit on merge.
	targetCollector := diag.NewCollector(diag.NoLimit)
	defer func() { collector.Merge(targetCollector.Result()) }()

	obj, ok := toMapOfAny(elem)
	if !ok {
		targetCollector.Collect(shapeMismatch(rel, "expected object for edge target, got "+kindOf(elem),
			"object", kindOf(elem), prov, targetPath))
		return nil
	}

	targetType, _ := resolveRelationTarget(v.schema, rel)

	pkFields := slices.Collect(targetType.PrimaryKeys())
	allExpectedFKFields := targetKeyFields(pkFields)

	// An unknown key is reported whether or not the key it was meant to be is present.
	for _, fieldName := range slices.Sorted(maps.Keys(obj)) {
		if slices.Contains(allExpectedFKFields, fieldName) {
			continue
		}
		if _, ok := rel.Property(fieldName); ok {
			continue
		}
		targetCollector.Collect(unknownEdgeField(rel, fieldName, prov, targetPath))
	}

	pkComponents := make([]any, 0, len(pkFields))
	presentFKFields := make([]string, 0, len(pkFields))

	for i, pk := range pkFields {
		fkFieldName := allExpectedFKFields[i]
		val, hasFKField := obj[fkFieldName]

		if !hasFKField {
			continue
		}

		// A field whose value is refused is present, so it is not also reported missing.
		presentFKFields = append(presentFKFields, fkFieldName)
		fkPath := targetPath.Key(fkFieldName)
		if r, ok := val.(value.Resolved); ok {
			pkComponents = append(pkComponents, r.Value)
			continue
		}
		if value.Absent(val) {
			expectedType := strings.ToLower(schema.ResolveAlias(pk.Constraint()).Kind().String())
			issue := diag.NewIssue(
				diag.Error,
				diag.E_TYPE_MISMATCH,
				fmt.Sprintf("FK field %q: expected %s, got null", fkFieldName, expectedType),
			).WithDetails(relationField(rel.Name(), fkFieldName)...).
				WithDetails(expectedGot(expectedType, "null")...)
			diagbuild.PlaceAt(issue, prov, fkPath)
			targetCollector.Collect(issue.Build())
			continue
		}

		// A Fatal ends the target, as it ends the instance for a property.
		if err := checkValueRecovering(val, pk.Constraint()); err != nil {
			issue := checkIssue(err, fmt.Sprintf("FK field %q", fkFieldName)).
				WithDetails(relationField(rel.Name(), fkFieldName)...)
			diagbuild.PlaceAt(issue, prov, fkPath)
			built := issue.Build()
			targetCollector.Collect(built)
			if built.Severity() == diag.Fatal {
				return nil
			}
			continue
		}

		coercedVal, err := coerceValueRecovering(val, pk.Constraint())
		if err != nil {
			issue := coercionIssue(err, fmt.Sprintf("FK field %q", fkFieldName)).
				WithDetails(relationField(rel.Name(), fkFieldName)...)
			diagbuild.PlaceAt(issue, prov, fkPath)
			built := issue.Build()
			targetCollector.Collect(built)
			if built.Severity() == diag.Fatal {
				return nil
			}
			continue
		}
		pkComponents = append(pkComponents, coercedVal)
	}

	expectedCount := len(allExpectedFKFields)
	presentCount := len(presentFKFields)

	if presentCount < expectedCount {
		targetCollector.Collect(missingTargetFields(rel, allExpectedFKFields, presentFKFields, prov, targetPath))
		return nil
	}

	if len(pkComponents) < expectedCount {
		return nil
	}

	edgeProps := make(map[string]any)
	present := make(map[string]bool)
	for prop := range rel.Properties() {
		fieldVal := obj[prop.Name()]
		if value.Absent(fieldVal) {
			continue
		}
		present[prop.Name()] = true
		propPath := targetPath.Key(prop.Name())

		if err := checkValueRecovering(fieldVal, prop.Constraint()); err != nil {
			issue := checkIssue(err, fmt.Sprintf("edge property %q", prop.Name())).
				WithDetail(diag.DetailKeyRelation, rel.Name()).
				WithDetail(diag.DetailKeyProperty, prop.Name())
			diagbuild.PlaceAt(issue, prov, propPath)
			built := issue.Build()
			targetCollector.Collect(built)
			if built.Severity() == diag.Fatal {
				return nil
			}
			continue
		}

		coercedVal, err := coerceValueRecovering(fieldVal, prop.Constraint())
		if err != nil {
			issue := coercionIssue(err, fmt.Sprintf("edge property %q", prop.Name())).
				WithDetail(diag.DetailKeyRelation, rel.Name()).
				WithDetail(diag.DetailKeyProperty, prop.Name())
			diagbuild.PlaceAt(issue, prov, propPath)
			built := issue.Build()
			targetCollector.Collect(built)
			if built.Severity() == diag.Fatal {
				return nil
			}
			continue
		}
		edgeProps[prop.Name()] = coercedVal
	}

	// A value that failed its check is present, so it is not also missing.
	for prop := range rel.Properties() {
		if prop.IsRequired() && !present[prop.Name()] {
			issue := diag.NewIssue(
				diag.Error,
				diag.E_MISSING_REQUIRED,
				fmt.Sprintf("missing required edge property %q", prop.Name()),
			).WithDetail(diag.DetailKeyRelation, rel.Name()).
				WithDetail(diag.DetailKeyProperty, prop.Name())
			diagbuild.PlaceAt(issue, prov, targetPath)
			targetCollector.Collect(issue.Build())
		}
	}

	// The shared collector holds other targets' errors too.
	if targetCollector.HasErrors() {
		return nil
	}

	targetKey := immutable.WrapKey(pkComponents)
	var edgeProperties immutable.Properties
	if len(edgeProps) > 0 {
		edgeProperties = immutable.WrapProperties(edgeProps)
	}

	return &ValidEdgeTarget{targetKey: targetKey, properties: edgeProperties}
}

// kindOf names v's shape in a message: the JSON shape, and the Go type's name for a value that has none.
func kindOf(v any) string {
	if value.Absent(v) {
		return "null"
	}
	switch x := v.(type) {
	case map[string]any, immutable.Properties:
		return "object"
	case []any, immutable.Slice:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "number"
	case json.Number:
		if value.IsNumberLiteral(x) {
			return "number"
		}
		return "json.Number"
	}
	switch reflect.TypeOf(v).Kind() {
	case reflect.Map:
		// toMapOfAny refuses a map keyed by no string.
		if reflect.TypeOf(v).Key().Kind() == reflect.String {
			return "object"
		}
	case reflect.Slice:
		return "array"
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	}
	return reflect.TypeOf(v).String()
}

// toSliceOfAny reads a []any, an [immutable.Slice] or a typed slice, under [value.ListElems]'s rules.
func toSliceOfAny(val any) ([]any, bool) {
	return value.ListElems(val)
}

// toMapOfAny reads a map[string]any, an [immutable.Properties] or a typed map with string keys. A nil map is
// no object.
func toMapOfAny(val any) (map[string]any, bool) {
	if value.Absent(val) {
		return nil, false
	}
	switch m := val.(type) {
	case map[string]any:
		return m, true
	case immutable.Properties:
		return unwrapEntries(m.Len(), m.All()), true
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() != reflect.Map {
		return nil, false
	}
	if rv.Type().Key().Kind() != reflect.String {
		return nil, false
	}
	result := make(map[string]any, rv.Len())
	for _, key := range rv.MapKeys() {
		result[key.String()] = rv.MapIndex(key).Interface()
	}
	return result, true
}

// unwrapEntries unwraps each entry one level, so a field no reader reads is never walked.
func unwrapEntries(n int, entries iter.Seq2[string, immutable.Value]) map[string]any {
	out := make(map[string]any, n)
	for k, v := range entries {
		out[k] = v.Any()
	}
	return out
}
