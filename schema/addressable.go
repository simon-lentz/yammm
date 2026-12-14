package schema

// AddressableTag returns the name that [Schema.ResolveTypeName] resolves to id: the bare name for a type s
// declares, "alias.Name" for one s imports directly. It returns false for any other id, such as one s reaches
// only through an intermediate import. [TagForm] renders every identity.
func AddressableTag(s Schema, id TypeID) (string, bool) {
	if s.IsZero() || id.IsZero() {
		return "", false
	}
	if id.SchemaPath() == s.SourceID() {
		if _, ok := s.Type(id.Name()); !ok {
			return "", false
		}
		return id.Name(), true
	}
	alias, ok := s.FindImportAlias(id.SchemaPath())
	if !ok {
		return "", false
	}
	imp, ok := s.ImportByAlias(alias)
	if !ok {
		return "", false
	}
	// An id from another load can name a type this import lacks.
	if _, ok := imp.Schema().Type(id.Name()); !ok {
		return "", false
	}
	return alias + "." + id.Name(), true
}
