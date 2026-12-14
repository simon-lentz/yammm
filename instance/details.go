package instance

import "github.com/simon-lentz/yammm/diag"

// typeProp returns the details that name a property of a type.
func typeProp(typeName, propName string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyType, Value: typeName},
		{Key: diag.DetailKeyProperty, Value: propName},
	}
}

// relationField returns the details that name a field of an edge object.
func relationField(relationName, fieldName string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyRelation, Value: relationName},
		{Key: diag.DetailKeyField, Value: fieldName},
	}
}

// typeField returns the details that name an input key of an instance.
func typeField(typeName, fieldName string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyType, Value: typeName},
		{Key: diag.DetailKeyField, Value: fieldName},
	}
}

// pathRelation returns the details that name a relation by its declared name
// and by the field instance data holds it under.
func pathRelation(relationName, jsonFieldName string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyRelation, Value: relationName},
		{Key: diag.DetailKeyJSONField, Value: jsonFieldName},
	}
}

// expectedGot returns the details of an expected X, got Y pair.
func expectedGot(expected, got string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyExpected, Value: expected},
		{Key: diag.DetailKeyGot, Value: got},
	}
}
