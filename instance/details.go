package instance

import "github.com/simon-lentz/yammm/diag"

func typeProp(typeName, propName string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyType, Value: typeName},
		{Key: diag.DetailKeyProperty, Value: propName},
	}
}

func relationField(relationName, fieldName string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyRelation, Value: relationName},
		{Key: diag.DetailKeyField, Value: fieldName},
	}
}

func typeField(typeName, fieldName string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyType, Value: typeName},
		{Key: diag.DetailKeyField, Value: fieldName},
	}
}

// pathRelation returns the details that name a relation by its declared name and by its field name.
func pathRelation(relationName, jsonFieldName string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyRelation, Value: relationName},
		{Key: diag.DetailKeyJSONField, Value: jsonFieldName},
	}
}

func expectedGot(expected, got string) []diag.Detail {
	return []diag.Detail{
		{Key: diag.DetailKeyExpected, Value: expected},
		{Key: diag.DetailKeyGot, Value: got},
	}
}
