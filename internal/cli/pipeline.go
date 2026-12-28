package cli

import (
	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/jsondata"
	"github.com/simon-lentz/yammm/schema"
)

// CheckDataOperands refuses a data operand [CheckSourceOperand] refuses. Call it before the first read,
// so a usage error is reported alone.
func CheckDataOperands(paths ...string) error {
	for _, path := range paths {
		if err := CheckSourceOperand("data file", path); err != nil {
			return err
		}
	}
	return nil
}

// AssembleGraph reads the JSON files as one document, whose valid instances go into base or a new graph. A
// cancellation stops it at the stage it cancels: a cancelled read or validation builds nothing and returns
// base.
func AssembleGraph(cmd *cobra.Command, sink *DiagnosticSink, s schema.Schema, paths []string, base *graph.Graph) (*graph.Graph, error) {
	parsed := make(map[string]jsondata.Batch)
	var read []diagnostic.Result
	for _, path := range paths {
		fileParsed, parseResult, err := loadAndParseJSON(cmd.Context(), path, s.ModuleRoot())
		if err != nil {
			return nil, err
		}
		sink.Add(parseResult)
		if parseResult.HasCode(diagnostic.E_CONTEXT_CANCELLED) {
			return base, nil
		}
		read = append(read, parseResult)
		// A type keeps the source of the first file that holds its array.
		for typeName, batch := range fileParsed {
			if held, ok := parsed[typeName]; ok {
				held.Elements = append(held.Elements, batch.Elements...)
				batch = held
			}
			parsed[typeName] = batch
		}
	}
	doc, validateResult := validateInstances(cmd.Context(), s, parsed)
	sink.Add(validateResult)
	if validateResult.HasCode(diagnostic.E_CONTEXT_CANCELLED) {
		return base, nil
	}
	g, graphResult := buildGraph(cmd.Context(), s, base, doc, MergeResults(read...))
	sink.Add(graphResult)
	return g, nil
}
