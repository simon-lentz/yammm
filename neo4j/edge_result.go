package neo4j

import "fmt"

// EdgeResult says what became of the rows of an [EdgeQuery]. Written, Missing and the length of Refused add
// up to their count.
type EdgeResult struct {
	Written int
	Missing int // Rows with an end that the database does not hold
	Refused []RefusedEdge
}

// RefusedEdge is a row that would give its source a second target of a (one) association. Each field holds
// the values of a node's primary key in its order, as the driver returns them.
type RefusedEdge struct {
	Source, Target []any
	Held           []any // The key of a target that the source has, nil at a property that this node lacks
}

// ParseResult reads the record that q's Statement returned, from the driver's Record.AsMap(). A missing or
// refused row is part of the result and no error. It returns a plain error for records that the statement
// cannot return, and for two stored nodes with one key, whose row counts more than once.
func (q EdgeQuery) ParseResult(records []map[string]any) (EdgeResult, error) {
	rows, ok := q.Params["rows"].([]map[string]any)
	if !ok {
		return EdgeResult{}, fmt.Errorf("the query's rows are %T, want []map[string]any", q.Params["rows"])
	}
	if len(records) != 1 {
		return EdgeResult{}, fmt.Errorf("the result has %d records, want 1", len(records))
	}
	var counts [2]int64
	for i, column := range [...]string{MatchedRowsColumn, foundColumn} {
		if counts[i], ok = records[0][column].(int64); !ok {
			return EdgeResult{}, fmt.Errorf("record 0: %s is %T, want int64", column, records[0][column])
		}
	}
	matched, found := counts[0], counts[1]
	refused, err := parseRefused(records[0][refusedColumn])
	if err != nil {
		return EdgeResult{}, fmt.Errorf("record 0: %w", err)
	}
	if matched > found {
		return EdgeResult{}, fmt.Errorf("record 0: %d matches for %d rows, so two nodes hold one key", matched, found)
	}
	if found > int64(len(rows)) {
		return EdgeResult{}, fmt.Errorf("record 0: %s is %d, and the query has %d rows", foundColumn, found, len(rows))
	}
	if int64(len(refused)) > matched {
		return EdgeResult{}, fmt.Errorf("record 0: %d refused rows of %d matches", len(refused), matched)
	}
	return EdgeResult{
		Written: int(matched) - len(refused),
		Missing: len(rows) - int(matched),
		Refused: refused,
	}, nil
}

func parseRefused(column any) ([]RefusedEdge, error) {
	list, ok := column.([]any)
	if !ok {
		return nil, fmt.Errorf("%s is %T, want a list", refusedColumn, column)
	}
	var out []RefusedEdge
	for i, elem := range list {
		row, _ := elem.(map[string]any) //nolint:errcheck // a value of another type holds no key
		source, hasSource := row["source"].([]any)
		target, hasTarget := row["target"].([]any)
		held, hasHeld := row["held"].([]any)
		if !hasSource || !hasTarget || !hasHeld {
			return nil, fmt.Errorf("%s row %d holds no source, target and held key", refusedColumn, i)
		}
		out = append(out, RefusedEdge{Source: source, Target: target, Held: held})
	}
	return out, nil
}
