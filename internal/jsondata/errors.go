package jsondata

import "github.com/simon-lentz/yammm/diagnostic"

var (
	// E_DATA_PARSE reports an instance document that [Parse] cannot read.
	E_DATA_PARSE = diagnostic.NewCode("E_DATA_PARSE")

	// E_INVALID_TYPE_TAG reports a document's top-level key that is no type name.
	E_INVALID_TYPE_TAG = diagnostic.NewCode("E_INVALID_TYPE_TAG")
)
