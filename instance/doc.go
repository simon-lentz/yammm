// Package instance validates instance data against a [schema.Schema]. A [Validator] takes a [RawInstance] and
// gives a [ValidInstance], which a graph takes:
//
//	validator := instance.NewValidator(s)
//	valid, err := validator.ValidateOne(ctx, "Order", instance.RawInstance{Properties: map[string]any{
//		"id":        "o1",
//		"placed_by": map[string]any{"_target_id": "c1"},
//		"lines":     []any{map[string]any{"sku": "A-1", "quantity": 2}},
//	}})
//
// Here placed_by is an association to one target, and an association to many takes an array of such objects.
// The composition lines takes an array under every multiplicity. When the map comes from JSON, decode it with
// UseNumber, since an Integer refuses a float64.
//
// The validator looks for no target. [github.com/simon-lentz/yammm/graph.Graph.Check] reports a required
// association that is absent or whose target is missing.
//
// [SchemaBuilder] builds a RawInstance one call at a time and reports each fault with the file:line of its
// call:
//
//	b, err := instance.BuilderFor(s, "Person")
//	if err != nil {
//		return err
//	}
//	raw, err := b.
//		Property("id", "p1").
//		Property("name", "Alice").
//		EdgeTo("works_at", "c1").
//		Build()
//
// # Refusals
//
// A refusal is one *[diagnostic.ResultError] that holds the failures as issues with stable codes. The
// validator draws no issue below failure severity, so its calls take no warnings callback.
//
// # Names
//
// Every input key names its member exactly: a property by its declared name, and a relation by its field
// name, which is its declared name in lower case. In an edge object, the target's key is held under
// `_target_` and the key property's name, and an edge property under its own. A key that names no member
// draws E_UNKNOWN_FIELD, or E_UNKNOWN_EDGE_FIELD in an edge object, and the member a key in another case was
// meant for stays absent.
//
// A type name is read as [schema.Schema.ResolveTypeName] reads it: bare for a type of the schema, and
// "alias.Name" for one it imports directly. A validator refuses any other name, an abstract type and, as a
// root, a part type.
package instance
