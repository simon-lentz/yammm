package mapping

// CheckConfig returns call's error for a cypher.Config whose Edition or
// TypeConstraints is none of its constants. schema/cypher sets it, and config
// is any, because that package imports this one.
var CheckConfig func(call string, config any) error
