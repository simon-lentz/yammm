package schema

// TagForm renders a type identity as a graph and its diagnostics name it: bare for a type of s's own source,
// "alias.Name" for one s imports directly, and "schema#Name" for one of any other schema of s's closure. Any
// other identity renders bare. For one s, each rendering of a type of its closure denotes one type.
func TagForm(s Schema, id TypeID) string {
	if s.IsZero() || id.IsZero() || id.SchemaPath() == s.SourceID() {
		return id.Name()
	}
	if alias, ok := s.FindImportAlias(id.SchemaPath()); ok {
		return alias + "." + id.Name()
	}
	for member := range s.Closure() {
		if member.SourceID() == id.SchemaPath() {
			return member.Name() + "#" + id.Name()
		}
	}
	return id.Name()
}
