package diagnostic

// Detail is one key and value of an [Issue], for tools to read. [IssueBuilder.WithDetails] sets it.
type Detail struct {
	Key   string
	Value string
}

// Standard detail keys. Each constant is named for its value: DetailKeyTargetType is "target_type". A custom
// key uses lower_snake_case.
const (
	DetailKeyExpected = "expected"

	DetailKeyGot = "got"

	DetailKeyType = "type"

	DetailKeyProperty = "property"

	DetailKeyRelation = "relation"

	// DetailKeyInvariant is the name of an invariant that failed or did not evaluate.
	DetailKeyInvariant = "invariant"

	DetailKeyPK = "pk"

	// DetailKeyReason is why a required relation is unresolved: "absent", "empty" or "target_missing".
	DetailKeyReason = "reason"

	// DetailKeyField is a field name of the instance data: the key as the data spells it for an unknown
	// field, and the `_target_` field the association declares for a foreign-key field's refusal.
	DetailKeyField = "field"

	// DetailKeyJSONField is a relation's JSON field name in a path: the relation name in lower case.
	DetailKeyJSONField = "json_field"

	DetailKeyDetail = "detail"

	// DetailKeyFormat names the format an issue is about: "json" for a data file the CLI reads, "neo4j" for
	// the Cypher the Neo4j packages write.
	DetailKeyFormat = "format"

	DetailKeyTargetType = "target_type"

	DetailKeyTargetPK = "target_pk"

	DetailKeyImportPath = "import_path"

	// DetailKeyFilePath is a file's path on disk.
	DetailKeyFilePath = "file_path"

	// DetailKeyAlias is an import's alias, written or derived from its path. It is absent when the import has
	// none.
	DetailKeyAlias = "alias"

	// DetailKeyFirstAlias is the alias of the first of two imports of one source, absent when it has none.
	DetailKeyFirstAlias = "first_alias"

	// DetailKeyFirstLine is the line number of the first occurrence.
	DetailKeyFirstLine = "first_line"

	// DetailKeyDuplicateAlias is the alias of the later of two imports of one source, absent when it has
	// none.
	DetailKeyDuplicateAlias = "duplicate_alias"

	// DetailKeyDuplicateLine is the line number of the duplicate occurrence.
	DetailKeyDuplicateLine = "duplicate_line"

	// DetailKeyImportCount is the count of imports a load that takes none was given.
	DetailKeyImportCount = "import_count"

	// DetailKeyInstanceIndex is the zero-based index of an instance in a batch, as
	// [instance.Validator.Validate] takes it.
	DetailKeyInstanceIndex = "instance_index"

	// DetailKeyStackTrace is the stack trace of a recovered panic, beside E_INTERNAL.
	DetailKeyStackTrace = "stack_trace"

	// DetailKeyExpectedHash is the hash a check expects: the schema's at E_SNAPSHOT_INCOMPATIBLE_SCHEMA, and
	// the one the header states at E_SNAPSHOT_INTEGRITY_MISMATCH, empty where it holds none.
	DetailKeyExpectedHash = "expected_hash"

	// DetailKeyGotHash is the hash a check found: the one the header states, or the one computed over the
	// document.
	DetailKeyGotHash = "got_hash"

	// DetailKeySchemaName is a schema's declared name: the snapshot header's for
	// E_SNAPSHOT_INCOMPATIBLE_SCHEMA, the colliding one for E_DUPLICATE_SCHEMA, and the one whose labels
	// E_NEO4J_INVALID_IDENTIFIER refuses.
	DetailKeySchemaName = "schema_name"

	// DetailKeyVersion is the snapshot format version.
	DetailKeyVersion = "version"

	// DetailKeyFeature is the name of the snapshot feature flag the reader does not know.
	DetailKeyFeature = "feature"

	// DetailKeyDepth is the nesting depth that exceeded the limit.
	DetailKeyDepth = "depth"

	// DetailKeyHashAlgorithm is the schema hash algorithm version the reader does not know.
	DetailKeyHashAlgorithm = "hash_algorithm"

	// DetailKeyModuleRoot is the module root the load resolved module-style imports against, empty when it
	// had none. A root on disk is written NFC and "/"-separated, as a span's source is, and a synthetic root
	// as the load normalizes it: scheme in lower case, NFC, cleaned. Every import-resolution issue carries
	// it, and so does E_LOAD_MODULE_ROOT_MALFORMED.
	DetailKeyModuleRoot = "module_root"

	// DetailKeyModuleRootOrigin names where the module root came from: one of the ModuleRoot constants.
	DetailKeyModuleRootOrigin = "module_root_origin"
)

// The origins [DetailKeyModuleRootOrigin] can name.
const (
	// ModuleRootExplicit means the caller supplied the root.
	ModuleRootExplicit = "explicit"

	// ModuleRootDiscovered means a yammm.mod marker in an ancestor directory supplied the root.
	ModuleRootDiscovered = "discovered"

	// ModuleRootSynthetic means a synthetic root stands in for the module root.
	ModuleRootSynthetic = "synthetic"

	// ModuleRootDefault means the root defaulted to the entry schema's own directory, because no marker was
	// found and none was given.
	ModuleRootDefault = "default"

	// ModuleRootNone means the load had no module root.
	ModuleRootNone = "none"
)
