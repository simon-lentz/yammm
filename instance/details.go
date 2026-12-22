package instance

import "github.com/simon-lentz/yammm/diagnostic"

func typeProp(typeName, propName string) []diagnostic.Detail {
	return []diagnostic.Detail{
		{Key: diagnostic.DetailKeyType, Value: typeName},
		{Key: diagnostic.DetailKeyProperty, Value: propName},
	}
}

func relationField(relationName, fieldName string) []diagnostic.Detail {
	return []diagnostic.Detail{
		{Key: diagnostic.DetailKeyRelation, Value: relationName},
		{Key: diagnostic.DetailKeyField, Value: fieldName},
	}
}

func typeField(typeName, fieldName string) []diagnostic.Detail {
	return []diagnostic.Detail{
		{Key: diagnostic.DetailKeyType, Value: typeName},
		{Key: diagnostic.DetailKeyField, Value: fieldName},
	}
}

// pathRelation returns the details that name a relation by its declared name and by its field name.
func pathRelation(relationName, jsonFieldName string) []diagnostic.Detail {
	return []diagnostic.Detail{
		{Key: diagnostic.DetailKeyRelation, Value: relationName},
		{Key: diagnostic.DetailKeyJSONField, Value: jsonFieldName},
	}
}

func expectedGot(expected, got string) []diagnostic.Detail {
	return []diagnostic.Detail{
		{Key: diagnostic.DetailKeyExpected, Value: expected},
		{Key: diagnostic.DetailKeyGot, Value: got},
	}
}
