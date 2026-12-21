package diagnostic

import (
	"encoding/json"

	"github.com/simon-lentz/yammm/location"
)

// The wire types are a stable format that consumers read.

type issueWire struct {
	Span       *spanWire         `json:"span,omitzero"`
	SourceName string            `json:"sourceName,omitzero"`
	Path       string            `json:"path,omitzero"`
	Severity   string            `json:"severity"`
	Code       string            `json:"code"`
	Message    string            `json:"message"`
	Hint       string            `json:"hint,omitzero"`
	Related    []relatedInfoWire `json:"related,omitzero"`
	Details    []detailWire      `json:"details,omitzero"`
}

type spanWire struct {
	Source string       `json:"source"`
	Start  positionWire `json:"start"`
	End    positionWire `json:"end"`
}

// positionWire writes the offset of a valid position, 0 included, and none for one that is not valid.
type positionWire struct {
	Line   int  `json:"line"`
	Column int  `json:"column"`
	Offset *int `json:"offset,omitzero"`
}

type relatedInfoWire struct {
	Message    string    `json:"message"`
	Span       *spanWire `json:"span,omitzero"`
	SourceName string    `json:"sourceName,omitzero"`
	Path       string    `json:"path,omitzero"`
}

type detailWire struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type resultWire struct {
	Issues       []issueWire `json:"issues"`
	LimitReached bool        `json:"limitReached,omitzero"`
	DroppedCount int         `json:"droppedCount,omitzero"`
}

// FormatResultJSON returns res as JSON: an array of issues, and the truncation facts when issues were
// dropped. Every span's source is its identity, whatever module root the renderer holds.
func (r *Renderer) FormatResultJSON(res Result) json.RawMessage {
	wire := toResultWire(res)
	//nolint:errchkjson // Wire types are safe; error check is defensive
	data, err := json.Marshal(wire)
	if err != nil {
		panic("diagnostic: unexpected JSON marshal error: " + err.Error())
	}
	return data
}

func toResultWire(res Result) resultWire {
	var issues []issueWire
	for issue := range res.Issues() {
		issues = append(issues, toIssueWire(issue))
	}

	if issues == nil {
		issues = []issueWire{}
	}

	wire := resultWire{
		Issues: issues,
	}

	if res.LimitReached() {
		wire.LimitReached = true
		wire.DroppedCount = res.DroppedCount()
	}

	return wire
}

func toIssueWire(issue Issue) issueWire {
	wire := issueWire{
		Severity: issue.Severity().String(),
		Code:     issue.Code().String(),
		Message:  issue.Message(),
		Span:     toSpanWire(issue.Span()),
	}

	if name := issue.SourceName(); name != "" {
		wire.SourceName = name
	}

	if path := issue.Path(); path != "" {
		wire.Path = path
	}

	if hint := issue.Hint(); hint != "" {
		wire.Hint = hint
	}

	related := issue.Related()
	if len(related) > 0 {
		wire.Related = make([]relatedInfoWire, len(related))
		for i, rel := range related {
			wire.Related[i] = toRelatedInfoWire(rel)
		}
	}

	details := issue.Details()
	if len(details) > 0 {
		wire.Details = make([]detailWire, len(details))
		for i, d := range details {
			wire.Details[i] = detailWire(d)
		}
	}

	return wire
}

// toSpanWire returns nil for the zero span, which the wire leaves out.
func toSpanWire(span location.Span) *spanWire {
	if span.IsZero() {
		return nil
	}
	return &spanWire{
		Source: span.Source.String(),
		Start:  toPositionWire(span.Start),
		End:    toPositionWire(span.End),
	}
}

func toPositionWire(pos location.Position) positionWire {
	wire := positionWire{
		Line:   pos.Line,
		Column: pos.Column,
	}
	if pos.IsValid() {
		offset := pos.Offset
		wire.Offset = &offset
	}
	return wire
}

func toRelatedInfoWire(rel RelatedInfo) relatedInfoWire {
	return relatedInfoWire{
		Message:    rel.Message,
		Span:       toSpanWire(rel.Span),
		SourceName: rel.SourceName,
		Path:       rel.Path,
	}
}
