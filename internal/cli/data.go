package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/clicode"
	"github.com/simon-lentz/yammm/internal/jsondata"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// loadAndParseJSON parses the file at path into its elements. The error is the filesystem's refusal, and the
// result carries its diagnostics.
func loadAndParseJSON(ctx context.Context, path string) (map[string]jsondata.Batch, diagnostic.Result, error) {
	data, err := ReadFile(ctx, path)
	if stopped, ok := errors.AsType[*diagnostic.ResultError](err); ok {
		return nil, stopped.Result, nil
	}
	if err != nil {
		return nil, diagnostic.Result{}, fmt.Errorf("read data file: %w", err)
	}
	sourceID, err := location.SourceIDFromPath(path)
	if err != nil {
		return nil, diagnostic.Result{}, fmt.Errorf("resolve data file: %w", err)
	}
	parsed, result := jsondata.Parse(ctx, sourceID, data)
	return parsed, result, nil
}

// validatedDocument is a document's instances after validation: type names sorted, and each type's instances in
// document order.
type validatedDocument struct {
	validator *instance.Validator
	batches   []validatedBatch
}

// validatedBatch is one type name's instances. valids holds one entry per raw, zero where the instance was
// refused, and is nil when the batch was refused whole or did not complete.
type validatedBatch struct {
	typeName string
	raws     []instance.RawInstance
	valids   []instance.ValidInstance
}

// validateInstances validates parsed elements against s, each type's in document order.
func validateInstances(ctx context.Context, s schema.Schema, parsed map[string]jsondata.Batch) (validatedDocument, diagnostic.Result) {
	doc := validatedDocument{validator: instance.NewValidator(s)}
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	for _, typeName := range slices.Sorted(maps.Keys(parsed)) {
		batch := parsed[typeName]
		raws := make([]instance.RawInstance, len(batch.Elements))
		for i, e := range batch.Elements {
			raws[i] = e.RawInstance
		}
		valids, result := validateBatch(ctx, doc.validator, typeName, batch)
		collector.Merge(result)
		doc.batches = append(doc.batches, validatedBatch{typeName: typeName, raws: raws, valids: valids})
		if result.HasCode(diagnostic.E_CONTEXT_CANCELLED) {
			break
		}
	}
	return doc, collector.Result()
}

// validateBatch judges batch's type once, then each element the parser kept alone, so an issue names its
// element by its path and an issue about the type stands at the root of the batch's source. valids is nil
// when the type is refused or the run is cancelled.
func validateBatch(ctx context.Context, v *instance.Validator, typeName string, batch jsondata.Batch) ([]instance.ValidInstance, diagnostic.Result) {
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	// An empty batch is judged for its type name alone.
	if _, err := v.Validate(ctx, typeName, []instance.RawInstance{}); err != nil {
		collector.MergeFunc(FailureIssues(err), atSourceRoot(batch.Source))
		return nil, collector.Result()
	}
	valids := make([]instance.ValidInstance, len(batch.Elements))
	for i, e := range batch.Elements {
		if e.Refused {
			continue
		}
		valid, err := v.ValidateOne(ctx, typeName, e.RawInstance)
		result := FailureIssues(err)
		collector.Merge(result)
		if result.HasCode(diagnostic.E_CONTEXT_CANCELLED) {
			return nil, collector.Result()
		}
		valids[i] = valid
	}
	return valids, collector.Result()
}

// atSourceRoot returns the transform that places an issue at the root of source.
func atSourceRoot(source location.SourceID) func(diagnostic.Issue) diagnostic.Issue {
	return func(issue diagnostic.Issue) diagnostic.Issue {
		return diagnostic.FromIssue(issue).WithPath(source.String(), path.Root.String()).Build()
	}
}

func (d validatedDocument) instances() []instance.ValidInstance {
	var out []instance.ValidInstance
	for _, b := range d.batches {
		for _, valid := range b.valids {
			if !valid.IsZero() {
				out = append(out, valid)
			}
		}
	}
	return out
}

// buildGraph adds the document's valid instances to base, or to a new graph when base is nil, and returns the
// graph with its checks' and the [documentVerdict]. After an E_DATA_PARSE in read, what reading the document
// drew, no target is reported missing, since the refused part can hold it.
func buildGraph(ctx context.Context, s schema.Schema, base *graph.Graph, doc validatedDocument, read diagnostic.Result) (*graph.Graph, diagnostic.Result) {
	g := base
	if g == nil {
		g = graph.New(s)
	}
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	valids := doc.instances()
	added := make(map[instance.ValidInstance]error, len(valids))
	cancelled := false
	for _, valid := range valids {
		err := g.Add(ctx, valid)
		added[valid] = err
		if err != nil && FailureIssues(err).HasCode(diagnostic.E_CONTEXT_CANCELLED) {
			cancelled = true
			break
		}
	}
	var check diagnostic.Result
	var dv verdict
	if !cancelled {
		check = FailureIssues(g.Check(ctx))
		// When every instance validated, the graph answers for the whole document.
		if !check.HasCode(diagnostic.E_CONTEXT_CANCELLED) && len(valids) < doc.rootCount() {
			dv = documentVerdict(s, g, base != nil, doc, added)
			check = dv.explain(check)
		}
		if read.HasCode(clicode.DataParse) {
			check = withoutMissingTargets(check)
		}
	}
	for _, valid := range valids {
		if !dv.renamed[valid] {
			collector.Merge(FailureIssues(added[valid]))
		}
	}
	collector.Merge(dv.duplicates)
	collector.Merge(check)
	return g, collector.Result()
}

func (d validatedDocument) rootCount() int {
	n := 0
	for _, b := range d.batches {
		n += len(b.raws)
	}
	return n
}

// FailureIssues returns the failures err holds as one result, empty for a nil err. An err that holds no
// [diagnostic.ResultError] reads as one Fatal E_INTERNAL.
func FailureIssues(err error) diagnostic.Result {
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
		c.Merge(re.Result)
	} else if err != nil {
		c.Collect(diagnostic.NewIssue(diagnostic.Fatal, diagnostic.E_INTERNAL, err.Error()).Build())
	}
	return c.Result()
}

func MergeResults(results ...diagnostic.Result) diagnostic.Result {
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	for _, r := range results {
		collector.Merge(r)
	}
	return collector.Result()
}

// LoadSnapshotFile reads the .ys file at path and returns its snapshot and the header the document carries.
// The header is nil when the error is not. A document the load refuses, or a read the run's end stops, returns
// a *[diagnostic.ResultError], and any other error is an I/O failure.
func LoadSnapshotFile(ctx context.Context, path string, s schema.Schema) (graph.Snapshot, *snapshot.Header, error) {
	data, err := ReadFile(ctx, path)
	if err != nil {
		return graph.Snapshot{}, nil, fmt.Errorf("read snapshot file: %w", err)
	}
	snap, err := snapshot.Unmarshal(ctx, data, s)
	if err != nil {
		return graph.Snapshot{}, nil, err
	}
	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	if err != nil {
		return graph.Snapshot{}, nil, err
	}
	return snap, header, nil
}
