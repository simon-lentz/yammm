package instance

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance/internal/eval"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// Validator validates raw instances against a schema. It is safe for concurrent use.
type Validator struct {
	schema    schema.Schema
	cfg       *validatorConfig
	evaluator *eval.Evaluator
}

// NewValidator returns a Validator for s, and panics on the zero Schema.
func NewValidator(s schema.Schema, opts ...Option) *Validator {
	if s.IsZero() {
		panic("instance.NewValidator: zero Schema")
	}
	cfg := applyOptions(opts)
	return &Validator{
		schema:    s,
		cfg:       cfg,
		evaluator: eval.NewEvaluator(),
	}
}

// Validate validates a batch. It returns one entry for each raw, zero where it was refused, beside a
// *[diag.ResultError] holding every refusal, and each issue about one element names it by
// [diag.DetailKeyInstanceIndex]. A batch that cannot run, for its type name or a cancellation, returns a nil
// slice. It panics if the receiver or ctx is nil.
func (v *Validator) Validate(ctx context.Context, typeName string, raws []RawInstance) ([]ValidInstance, error) {
	if v == nil {
		panic("instance.Validate: nil validator receiver")
	}
	if ctx == nil {
		panic("instance.Validate: nil context")
	}
	if err := v.cfg.refuse("Validate"); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, resultErr(cancelledResult(err, batchProvenance(raws)))
	}

	// The type is judged before the empty batch is answered, so a bad name fails whatever the batch holds.
	typ, found := v.schema.ResolveTypeName(typeName)
	if !found {
		return nil, resultErr(typeResolutionResultForBatch(typeName, raws))
	}
	if res, refused := instantiationRefusal(typ, typeName, false, batchProvenance(raws)); refused {
		return nil, resultErr(res)
	}
	if len(raws) == 0 {
		if raws == nil {
			return nil, nil
		}
		return []ValidInstance{}, nil
	}

	batchCollector := diag.NewCollector(diag.NoLimit)
	valids := make([]ValidInstance, 0, len(raws))

	for i := range raws {
		// A cancelled batch returns nil and one E_CONTEXT_CANCELLED, stamped with the row it stopped on. That
		// row's partial findings are dropped, since the caller is told it did not run.
		if err := ctx.Err(); err != nil {
			batchCollector.MergeFunc(cancelledResult(err, raws[i].Provenance), stampIndex(i))
			return nil, batchCollector.Err()
		}
		inst, result := v.validateComposedInstance(ctx, typeName, typ, raws[i], diagbuild.Base(raws[i].Provenance), false, 0)
		if err := ctx.Err(); err != nil {
			batchCollector.MergeFunc(keepInternalErrors(result), stampIndex(i))
			batchCollector.MergeFunc(cancelledResult(err, raws[i].Provenance), stampIndex(i))
			return nil, batchCollector.Err()
		}
		batchCollector.MergeFunc(result, stampIndex(i))
		valids = append(valids, inst)
	}

	return valids, batchCollector.Err()
}

// ValidateOne validates one instance of typeName. It returns the zero instance beside a *[diag.ResultError]
// when it refuses raw, and panics if the receiver or ctx is nil.
func (v *Validator) ValidateOne(ctx context.Context, typeName string, raw RawInstance) (ValidInstance, error) {
	if v == nil {
		panic("instance.ValidateOne: nil validator receiver")
	}
	if ctx == nil {
		panic("instance.ValidateOne: nil context")
	}
	if err := v.cfg.refuse("ValidateOne"); err != nil {
		return ValidInstance{}, err
	}
	if err := ctx.Err(); err != nil {
		return ValidInstance{}, resultErr(cancelledResult(err, raw.Provenance))
	}

	typ, found := v.schema.ResolveTypeName(typeName)
	if !found {
		return ValidInstance{}, resultErr(createErrorResult(diag.E_INSTANCE_TYPE_NOT_FOUND, typeNotFound(typeName), raw.Provenance))
	}
	inst, res := v.validateComposedInstance(ctx, typeName, typ, raw, diagbuild.Base(raw.Provenance), false, 0)
	// A cancelled row reports no partial finding here too.
	if err := ctx.Err(); err != nil {
		out := diag.NewCollector(diag.NoLimit)
		out.Merge(keepInternalErrors(res))
		out.Merge(cancelledResult(err, raw.Provenance))
		return ValidInstance{}, out.Err()
	}
	return inst, resultErr(res)
}

// resultErr returns res as a *[diag.ResultError], or nil when it holds no failure. Every issue of res is a
// failure.
func resultErr(res diag.Result) error {
	if counts := res.SeverityCounts(); counts.Fatal+counts.Errors == 0 {
		return nil
	}
	return &diag.ResultError{Result: res}
}

// stampIndex returns the transform that adds the instance's batch index to an issue.
func stampIndex(i int) func(diag.Issue) diag.Issue {
	index := strconv.Itoa(i)
	return func(issue diag.Issue) diag.Issue {
		return diag.FromIssue(issue).WithDetail(diag.DetailKeyInstanceIndex, index).Build()
	}
}

// cancelledResult holds the one E_CONTEXT_CANCELLED of a call stopped at prov.
func cancelledResult(err error, prov Provenance) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(cancelledIssue(err, prov, diagbuild.Base(prov)))
	return c.Result()
}

func cancelledIssue(err error, prov Provenance, base path.Path) diag.Issue {
	return diagbuild.PlaceAt(diagbuild.Cancelled(err, err.Error()), prov, base).Build()
}

// cancelled reports whether ctx is done and, when it is, records an E_CONTEXT_CANCELLED at base.
func cancelled(ctx context.Context, collector *diag.Collector, prov Provenance, base path.Path) bool {
	err := ctx.Err()
	if err == nil {
		return false
	}
	collector.Collect(cancelledIssue(err, prov, base))
	return true
}

// keepInternalErrors keeps the E_INTERNAL issues of a cancelled row: reporting a library defect as the
// deadline would hide it.
func keepInternalErrors(res diag.Result) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.MergeRetag(res,
		func(sev diag.Severity, code diag.Code) (diag.Severity, bool) { return sev, code == diag.E_INTERNAL },
		func(issue diag.Issue) diag.Issue { return issue })
	return c.Result()
}

// internalIssue is the Fatal E_INTERNAL an internalError becomes, with its stack.
func internalIssue(internalErr *internalError, prov Provenance, base path.Path) diag.Issue {
	issue := diag.NewIssue(diag.Fatal, diag.E_INTERNAL, internalErr.Error()).
		WithDetail(diag.DetailKeyStackTrace, internalErr.Stack)
	diagbuild.PlaceAt(issue, prov, base)
	return issue.Build()
}

func firstProvenance(raws []RawInstance) Provenance {
	if len(raws) > 0 {
		return raws[0].Provenance
	}
	return Provenance{}
}

// validateComposedBatch validates raw children of rel's target type at depth, each at its base path, and
// hands collect each child's result. A cancellation stops the batch, and the entry above reports it.
func (v *Validator) validateComposedBatch(
	ctx context.Context,
	rel schema.Relation,
	raws []RawInstance,
	bases []path.Path,
	depth int,
	collect func(res diag.Result),
) ([]ValidInstance, schema.Type) {
	targetType, _ := resolveRelationTarget(v.schema, rel)
	// A child is named as graph and snapshot name it: relative to the entry schema, not by the declaring
	// schema's alias.
	targetTypeName := schema.TagForm(v.schema, targetType.ID())

	valids := make([]ValidInstance, 0, len(raws))
	for i := range raws {
		if ctx.Err() != nil {
			return nil, targetType
		}
		inst, result := v.validateComposedInstance(ctx, targetTypeName, targetType, raws[i], bases[i], true, depth)
		collect(result)
		valids = append(valids, inst)
	}
	return valids, targetType
}

// resolveRelationTarget resolves a relation's target by its [schema.Relation.TargetID]. The target's written
// name is relative to the schema that declares the relation, so the entry schema would misread it.
func resolveRelationTarget(s schema.Schema, rel schema.Relation) (schema.Type, bool) {
	return s.TypeByID(rel.TargetID())
}

// relationByEitherName resolves a relation by its DSL name or its field name.
func relationByEitherName(t schema.Type, name string) (schema.Relation, bool) {
	if r, ok := t.Relation(name); ok {
		return r, true
	}
	return t.RelationByField(name)
}

func typeNotFound(typeName string) string {
	return fmt.Sprintf("type %s not found", diag.QuoteValue(typeName))
}

// batchProvenance places a failure of the whole batch: the rows' source at its root, and no row.
func batchProvenance(raws []RawInstance) Provenance {
	return NewProvenance(firstProvenance(raws).SourceName(), path.Root, location.Span{})
}

func typeResolutionResultForBatch(typeName string, raws []RawInstance) diag.Result {
	return createErrorResult(diag.E_INSTANCE_TYPE_NOT_FOUND, typeNotFound(typeName), batchProvenance(raws))
}

// validateComposedInstance validates one instance at base, its location in the input document. typeName is
// relative to the entry schema, and depth is 0 for a root.
func (v *Validator) validateComposedInstance(ctx context.Context, typeName string, typ schema.Type, raw RawInstance, base path.Path, allowPartType bool, depth int) (ValidInstance, diag.Result) {
	if res, refused := instantiationRefusal(typ, typeName, allowPartType, raw.Provenance); refused {
		return ValidInstance{}, res
	}
	return v.validateProperties(ctx, typ, typeName, raw, base, depth)
}

// instantiationRefusal refuses an abstract type, and a part type unless allowPartType holds. It needs no key
// check: completion refuses a concrete type with no primary key.
func instantiationRefusal(typ schema.Type, typeName string, allowPartType bool, prov Provenance) (diag.Result, bool) {
	switch {
	case typ.IsAbstract():
		return createErrorResult(diag.E_ABSTRACT_TYPE, fmt.Sprintf("cannot instantiate abstract type %q", typeName), prov), true
	case !allowPartType && typ.IsPart():
		return createErrorResult(diag.E_PART_TYPE_DIRECT, fmt.Sprintf("part type %q cannot be instantiated directly", typeName), prov), true
	}
	return diag.Result{}, false
}

// validateProperties validates an instance's properties, then its primary key, edges and compositions, and
// last its invariants.
func (v *Validator) validateProperties(ctx context.Context, typ schema.Type, typeName string, raw RawInstance, base path.Path, depth int) (ValidInstance, diag.Result) {
	collector := diag.NewCollector(v.cfg.maxIssuesPerInstance)
	prov := raw.Provenance

	checkUnknownFields(typ, typeName, raw.Properties, collector, prov, base)

	// Each pass stops on its own errors alone, so an unknown field does not hide the defects after it.
	beforeProperties := collector.ErrorCount()

	validatedProps := make(map[string]any)
	for prop := range typ.AllProperties() {
		rawValue := raw.Properties[prop.Name()]
		if value.Absent(rawValue) && prop.IsRequired() {
			issue := diag.NewIssue(
				diag.Error,
				diag.E_MISSING_REQUIRED,
				fmt.Sprintf("missing required property %q", prop.Name()),
			).WithDetails(typeProp(typeName, prop.Name())...)
			diagbuild.PlaceAt(issue, prov, base)
			collector.Collect(issue.Build())
			continue
		}

		if value.Absent(rawValue) {
			continue
		}

		propPath := base.Key(prop.Name())

		if err := checkValueRecovering(rawValue, prop.Constraint()); err != nil {
			issue := checkIssue(err, fmt.Sprintf("property %q", prop.Name())).
				WithDetails(typeProp(typeName, prop.Name())...)
			diagbuild.PlaceAt(issue, prov, propPath)
			built := issue.Build()
			collector.Collect(built)
			if built.Severity() == diag.Fatal {
				cancelled(ctx, collector, prov, base)
				return ValidInstance{}, collector.Result()
			}
			continue
		}

		coercedValue, err := coerceValueRecovering(rawValue, prop.Constraint())
		if err != nil {
			if internalErr, ok := errors.AsType[*internalError](err); ok {
				collector.Collect(internalIssue(internalErr, prov, base))
				cancelled(ctx, collector, prov, base)
				return ValidInstance{}, collector.Result()
			}
			issue := diag.NewIssue(
				diag.Error,
				diag.E_TYPE_MISMATCH,
				fmt.Sprintf("property %q: coercion error: %s", prop.Name(), err.Error()),
			).WithDetails(typeProp(typeName, prop.Name())...)
			diagbuild.PlaceAt(issue, prov, propPath)
			collector.Collect(issue.Build())
			continue
		}

		validatedProps[prop.Name()] = coercedValue
	}

	if cancelled(ctx, collector, prov, base) {
		return ValidInstance{}, collector.Result()
	}
	if collector.ErrorCount() > beforeProperties {
		return ValidInstance{}, collector.Result()
	}

	pkComponents := v.extractPrimaryKey(typ, validatedProps)

	beforeEdges := collector.ErrorCount()
	edges := v.validateEdges(ctx, typ, raw.Properties, collector, prov, base)
	if cancelled(ctx, collector, prov, base) {
		return ValidInstance{}, collector.Result()
	}
	if collector.ErrorCount() > beforeEdges {
		return ValidInstance{}, collector.Result()
	}

	beforeCompositions := collector.ErrorCount()
	composed := v.validateCompositions(ctx, typ, raw.Properties, collector, prov, base, depth)
	if cancelled(ctx, collector, prov, base) {
		return ValidInstance{}, collector.Result()
	}
	if collector.ErrorCount() > beforeCompositions {
		return ValidInstance{}, collector.Result()
	}

	// An instance with any error runs no invariants.
	if collector.HasErrors() {
		return ValidInstance{}, collector.Result()
	}

	// The instance is built first, so its invariants read the one scope its parent reads too.
	validInstance := newValidInstance(
		typeName,
		typ,
		immutable.WrapKey(pkComponents),
		immutable.WrapProperties(validatedProps),
		edges,
		composed,
		prov,
	)

	if err := v.evaluateInvariants(ctx, typ, typeName, validInstance, collector, prov, base); err != nil {
		if internalErr, ok := errors.AsType[*internalError](err); ok {
			collector.Collect(internalIssue(internalErr, prov, base))
		} else {
			cancelled(ctx, collector, prov, base)
		}
		return ValidInstance{}, collector.Result()
	}
	if collector.HasErrors() {
		return ValidInstance{}, collector.Result()
	}

	return validInstance, collector.Result()
}

// checkUnknownFields reports each input key that names no member of typ, in sorted order, so a limited
// collector keeps the same issues on every run.
func checkUnknownFields(typ schema.Type, typeName string, props map[string]any, collector *diag.Collector, prov Provenance, base path.Path) {
	for _, inputName := range slices.Sorted(maps.Keys(props)) {
		if _, ok := typ.Property(inputName); ok {
			continue
		}
		if _, ok := typ.RelationByField(inputName); ok {
			continue
		}
		collector.Collect(unknownField(typeName, inputName, prov, base))
	}
}

// unknownField is the E_UNKNOWN_FIELD for a key of the instance at base that names no member of its type.
func unknownField(typeName, name string, prov Provenance, base path.Path) diag.Issue {
	issue := diag.NewIssue(diag.Error, diag.E_UNKNOWN_FIELD, "unknown field "+diag.QuoteValue(name)).
		WithDetails(typeField(typeName, name)...)
	return diagbuild.PlaceAt(issue, prov, base.Key(name)).Build()
}

// scopeOf returns inst's invariant scope, built once and shared with every parent's scope. Sharing it keeps a
// composed tree's evaluation linear in its depth.
func (v *Validator) scopeOf(inst ValidInstance) immutable.Properties {
	inst.scope.once.Do(func() {
		inst.scope.m = immutable.WrapProperties(v.invariantScope(inst))
	})
	return inst.scope.m
}

// invariantScope returns the values an invariant on inst reads, by declared name, as docs/SPEC.md states
// them. It is a function of the records a graph holds, so a merged and a reloaded root read alike.
func (v *Validator) invariantScope(inst ValidInstance) map[string]any {
	props := inst.Properties()
	scope := make(map[string]any, props.Len()+len(inst.edges)+len(inst.composed))
	for k, val := range props.All() {
		scope[k] = val.Any()
	}
	typ := inst.typ

	for rel := range typ.AllAssociations() {
		var keys []any
		for t := range inst.edges[rel.Name()].Targets() {
			keys = append(keys, keyValue(t.TargetKey()))
		}
		if len(keys) == 0 && !rel.IsMany() {
			continue
		}
		if keys == nil {
			keys = []any{}
		}
		slices.SortFunc(keys, keyOrder)
		scope[rel.Name()] = relationValue(rel, keys)
	}

	for rel := range typ.AllCompositions() {
		children := inst.composed[rel.Name()]
		if len(children) == 0 && !rel.IsMany() {
			continue
		}
		scope[rel.Name()] = v.composedScopeValue(rel, children)
	}

	return scope
}

// composedScopeValue returns the one child's scope, or the list of them for a (many) composition.
func (v *Validator) composedScopeValue(rel schema.Relation, children []ValidInstance) any {
	scopes := make([]any, 0, len(children))
	for _, child := range children {
		scopes = append(scopes, v.scopeOf(child))
	}
	if rel.IsMany() {
		return scopes
	}
	if len(scopes) == 0 {
		return nil
	}
	return scopes[0]
}

// relationValue returns a (one) relation's only entry, or nil, so `WORKS_AT != nil` tests presence.
func relationValue(rel schema.Relation, entries []any) any {
	if rel.IsMany() {
		return entries
	}
	if len(entries) == 0 {
		return nil
	}
	return entries[0]
}

// keyOrder orders two target keys as the DSL's Sort does. It panics only on a defect, which the invariant
// pass recovers.
func keyOrder(a, b any) int {
	c, err := value.Order(a, b)
	if err != nil {
		panic("instance: a target key the total order cannot rank: " + err.Error())
	}
	return c
}

// keyValue returns a one-component key as its component, so `WORKS_AT == "c1"` holds, and a composite key as
// a list.
func keyValue(k immutable.Key) any {
	parts := k.Clone()
	if len(parts) == 1 {
		return parts[0]
	}
	return parts
}

// evaluateInvariants collects each failed invariant of typ. The scope is built under the recover, since
// building it can panic.
func (v *Validator) evaluateInvariants(
	ctx context.Context,
	typ schema.Type,
	typeName string,
	inst ValidInstance,
	collector *diag.Collector,
	prov Provenance,
	base path.Path,
) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = wrapPanicValue(r, kindInvariantPanic)
		}
	}()

	var scope eval.Scope
	for inv := range typ.AllInvariants() {
		if err := ctx.Err(); err != nil {
			return err //nolint:wrapcheck // spec: return ctx.Err() directly for cancellation
		}

		tree := expr.InvariantExpression(inv)
		if scope == nil {
			scope = eval.PropertyScopeOf(v.scopeOf(inst))
		}

		result, err := v.evaluator.EvaluateBool(ctx, tree, scope)
		if err != nil {
			issue := diag.NewIssue(
				diag.Error,
				diag.E_EVAL_ERROR,
				fmt.Sprintf("invariant %q: %v", inv.Name(), err),
			).WithDetail(diag.DetailKeyType, typeName).
				WithDetail(diag.DetailKeyInvariant, inv.Name())
			diagbuild.PlaceAt(issue, prov, base)
			collector.Collect(issue.Build())
			continue
		}

		if !result {
			issue := diag.NewIssue(
				diag.Error,
				diag.E_INVARIANT_FAIL,
				inv.Name(),
			).WithDetail(diag.DetailKeyType, typeName).
				WithDetail(diag.DetailKeyInvariant, inv.Name())
			diagbuild.PlaceAt(issue, prov, base)
			collector.Collect(issue.Build())
		}
	}

	return nil
}

// extractPrimaryKey skips an absent component, which the property pass already reported.
func (v *Validator) extractPrimaryKey(typ schema.Type, props map[string]any) []any {
	var pkComponents []any

	for pk := range typ.PrimaryKeys() {
		val, ok := props[pk.Name()]
		if !ok || val == nil {
			continue
		}
		pkComponents = append(pkComponents, val)
	}

	return pkComponents
}

// PrimaryKeyOf returns the type and primary key raw would have as a root instance of typeName, whether or not
// the rest of raw is valid. It reports false when there is no such key, and panics if the receiver is nil.
func (v *Validator) PrimaryKeyOf(typeName string, raw RawInstance) (schema.TypeID, immutable.Key, bool) {
	if v == nil {
		panic("instance.PrimaryKeyOf: nil validator receiver")
	}
	typ, found := v.schema.ResolveTypeName(typeName)
	if !found {
		return schema.TypeID{}, immutable.Key{}, false
	}
	if _, refused := instantiationRefusal(typ, typeName, false, Provenance{}); refused {
		return schema.TypeID{}, immutable.Key{}, false
	}
	var components []any
	for pk := range typ.PrimaryKeys() {
		val := raw.Properties[pk.Name()]
		if value.Absent(val) || checkValueRecovering(val, pk.Constraint()) != nil {
			return schema.TypeID{}, immutable.Key{}, false
		}
		coerced, err := coerceValueRecovering(val, pk.Constraint())
		if err != nil {
			return schema.TypeID{}, immutable.Key{}, false
		}
		components = append(components, coerced)
	}
	if len(components) == 0 {
		return schema.TypeID{}, immutable.Key{}, false
	}
	return typ.ID(), immutable.WrapKey(components), true
}

// createErrorResult returns a result holding one error placed at prov.
func createErrorResult(code diag.Code, message string, prov Provenance) diag.Result {
	collector := diag.NewCollector(diag.NoLimit)
	collector.Collect(diagbuild.Place(diag.NewIssue(diag.Error, code, message), prov).Build())
	return collector.Result()
}
