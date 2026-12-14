package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/jsondata"
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/clicode"
	"github.com/simon-lentz/yammm/internal/snapread"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// LoadAndParseJSON reads the file at path through [ReadFile] and parses it into its elements. An error is a
// read or an identity the filesystem refused; the result carries the parse's diagnostics. The caller judges
// path with [CheckSourceOperand] first.
func LoadAndParseJSON(ctx context.Context, path string) (map[string]jsondata.Batch, diag.Result, error) {
	data, err := ReadFile(path)
	if err != nil {
		return nil, diag.Result{}, fmt.Errorf("read data file: %w", err)
	}
	sourceID, err := location.SourceIDFromPath(path)
	if err != nil {
		return nil, diag.Result{}, fmt.Errorf("resolve data file: %w", err)
	}
	parsed, result := jsondata.Parse(ctx, sourceID, data)
	return parsed, result, nil
}

// Validated is a document's instances after validation: type names sorted, and each type's instances in
// document order.
type Validated struct {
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

// ValidateInstances validates parsed elements against the schema. An element the parser refused is not
// validated, and its entry is zero, as a refused instance's is. A diagnostic's instance index names its
// element among the type's elements, refused or not, and one that names no element stands at the root of the
// batch's source.
func ValidateInstances(ctx context.Context, s schema.Schema, parsed map[string]jsondata.Batch) (Validated, diag.Result) {
	doc := Validated{validator: instance.NewValidator(s)}
	collector := diag.NewCollector(diag.NoLimit)
	for _, typeName := range slices.Sorted(maps.Keys(parsed)) {
		elements := parsed[typeName].Elements
		raws := make([]instance.RawInstance, len(elements))
		judged := []instance.RawInstance{}
		var at []int // at[j] is the index in elements of judged[j]
		for i, e := range elements {
			raws[i] = e.RawInstance
			if !e.Refused {
				judged = append(judged, e.RawInstance)
				at = append(at, i)
			}
		}
		judgedValids, err := doc.validator.Validate(ctx, typeName, judged)
		var valids []instance.ValidInstance
		if judgedValids != nil {
			valids = make([]instance.ValidInstance, len(elements))
			for j, valid := range judgedValids {
				valids[at[j]] = valid
			}
		}
		collector.MergeFunc(FailureIssues(err), anchorIssue(parsed[typeName].Source, at))
		doc.batches = append(doc.batches, validatedBatch{typeName: typeName, raws: raws, valids: valids})
	}
	return doc, collector.Result()
}

// anchorIssue returns the transform that rewrites an element's instance index j as at[j], and places an issue
// that names no element at the root of source. The validator anchors such an issue at the first element it
// judged.
func anchorIssue(source location.SourceID, at []int) func(diag.Issue) diag.Issue {
	return func(issue diag.Issue) diag.Issue {
		for _, d := range issue.Details() {
			if d.Key != diag.DetailKeyInstanceIndex {
				continue
			}
			if j, err := strconv.Atoi(d.Value); err == nil && j >= 0 && j < len(at) {
				return diag.FromIssue(issue).WithDetail(d.Key, strconv.Itoa(at[j])).Build()
			}
			return issue
		}
		return diag.FromIssue(issue).WithSpan(location.Span{}).WithPath(source.String(), path.Root.String()).Build()
	}
}

func (d Validated) Valids() []instance.ValidInstance {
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

// BuildGraph adds the document's valid instances to base, or to a new graph when base is nil, and returns the
// graph with its checks' and the [documentVerdict]. read is what reading the document drew. After an
// E_DATA_PARSE no target is reported missing, since the refused part can hold it.
func BuildGraph(ctx context.Context, s schema.Schema, base *graph.Graph, doc Validated, read diag.Result) (*graph.Graph, diag.Result) {
	g := base
	if g == nil {
		g = graph.New(s)
	}
	collector := diag.NewCollector(diag.NoLimit)
	valids := doc.Valids()
	added := make(map[instance.ValidInstance]error, len(valids))
	refusals := false
	for _, valid := range valids {
		err := g.Add(ctx, valid)
		added[valid] = err
		refusals = refusals || err != nil
	}
	check := FailureIssues(g.Check(ctx))
	var dv verdict
	if ctx.Err() == nil && (refusals || len(valids) < doc.rootCount()) {
		dv = documentVerdict(s, g, base != nil, doc, added)
		check = dv.explain(check)
	}
	if read.HasCode(clicode.DataParse) {
		check = withoutMissingTargets(check)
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

func (d Validated) rootCount() int {
	n := 0
	for _, b := range d.batches {
		n += len(b.raws)
	}
	return n
}

// FailureIssues returns the failures err holds as one result, empty for a nil err. An err that holds no
// [diag.ResultError] reads as one Fatal E_INTERNAL.
func FailureIssues(err error) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	if re, ok := errors.AsType[*diag.ResultError](err); ok {
		c.Merge(re.Result)
	} else if err != nil {
		c.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, err.Error()).Build())
	}
	return c.Result()
}

func MergeResults(results ...diag.Result) diag.Result {
	collector := diag.NewCollector(diag.NoLimit)
	for _, r := range results {
		collector.Merge(r)
	}
	return collector.Result()
}

// WriteTo writes data to path, or to w if path is empty.
func WriteTo(data []byte, path string, w io.Writer) error {
	if path != "" {
		return WriteFile(path, data)
	}
	_, err := w.Write(data)
	return err
}

// LoadSnapshotFile reads the .ys file at path and returns its snapshot and the header the document carries.
// The header is nil when the error is not. A document the load refuses returns a *[diag.ResultError], and any
// other error is an I/O failure.
func LoadSnapshotFile(ctx context.Context, path string, s schema.Schema) (graph.Snapshot, *snapshot.Header, error) {
	data, err := ReadFile(path)
	if err != nil {
		return graph.Snapshot{}, nil, fmt.Errorf("read snapshot file: %w", err)
	}
	snap, header, err := snapread.UnmarshalWithHeader(ctx, data, s)
	if err != nil {
		return graph.Snapshot{}, nil, err
	}
	return snap, header.(*snapshot.Header), nil
}
