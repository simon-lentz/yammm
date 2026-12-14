package expr

import "slices"

// BuiltinResult states how a pipeline builtin types its result, relative to its receiver. The schema layer's
// static checker reads it; the evaluator does not.
type BuiltinResult uint8

const (
	// ResultNumber is a number the static checker does not know to be a float (Len, Count, Compare, Sum).
	ResultNumber BuiltinResult = iota
	// ResultReceiverNumber is a number, a float when the receiver is one (Abs, Floor, Ceil, Round).
	ResultReceiverNumber
	// ResultReceiver is the receiver's type, and the empty list for a receiver that is always nil (Unique,
	// Sort, Reverse).
	ResultReceiver
	// ResultFiltered is a list of the receiver's elements, empty under a body that is always false (Filter).
	ResultFiltered
	// ResultCompacted is a list of the receiver's elements, empty when they are always nil (Compact).
	ResultCompacted
	// ResultElement is one element of the receiver, and nil for a receiver that holds none (First, Last).
	ResultElement
	// ResultBodyList is a list of the body's type, empty for a receiver that holds no element (Map).
	ResultBodyList
	// ResultBody is the body's type (With).
	ResultBody
	// ResultPresentBody is the body's type over a receiver that holds a value, and nil over an absent one
	// (Then).
	ResultPresentBody
	// ResultFlattened is the receiver with one level of nesting removed (Flatten). A list whose elements are
	// not lists is unchanged.
	ResultFlattened
	// ResultList is a list of scalars (Split, Match).
	ResultList
	// ResultElementOrArg is one element of a list receiver when the call has no argument, and the receiver or
	// the argument when it has one (Min, Max). The order ranks nil lowest, so Min with an argument is the
	// lower-ranked of the two, and Max is either.
	ResultElementOrArg
	// ResultReceiverOrArg is the receiver's type when the receiver holds a value, and the first non-nil
	// argument's when it is nil (Default, Coalesce). The static checker refuses alternatives of disjoint
	// kinds and joins the rest.
	ResultReceiverOrArg
	// ResultReduced is the seed over a receiver that holds no element, and no claim otherwise (Reduce).
	ResultReduced
	// ResultReceiverOrBody is the receiver's type when the receiver holds a value and the body's when it is
	// nil (Lest). The static checker refuses and joins the two as it does for [ResultReceiverOrArg].
	ResultReceiverOrBody
	// ResultString is a string (Upper, Lower, Trim, TrimPrefix, TrimSuffix, Join, Replace, Substring,
	// TypeOf).
	ResultString
	// ResultBoolean is a boolean (All, Any, AllOrNone, Contains, StartsWith, EndsWith, IsNil).
	ResultBoolean
)

// ParamBinding states what a builtin binds its lambda parameters to.
type ParamBinding uint8

const (
	// BindNone binds no parameter. Lest takes a body under it, and evaluates that body in the caller's scope.
	BindNone ParamBinding = iota
	// BindElement binds the single parameter (or $0) to one element of the receiver.
	BindElement
	// BindReceiver binds the single parameter (or $0) to the receiver, nil included (With).
	BindReceiver
	// BindPresentReceiver binds the single parameter (or $0) to the receiver, which is never nil: the builtin
	// runs no body on a nil receiver (Then).
	BindPresentReceiver
	// BindAccumulatorElement binds the first parameter (or $0) to the accumulator and the second (or $1) to
	// one element of the receiver.
	BindAccumulatorElement
)

// ReceiverKind states what a builtin accepts as its receiver. The static checker refuses the rest at load.
// The kinds that name the total order are narrower than the evaluator, which ranks a list above every scalar
// whatever the list holds.
type ReceiverKind uint8

const (
	// RecvAny is any value, nil included.
	RecvAny ReceiverKind = iota
	// RecvList is a list.
	RecvList
	// RecvSeededList is a list. Nil and a list known to be empty need an argument, the seed: without one the
	// builtin errors on them (Reduce).
	RecvSeededList
	// RecvOrdered is any value the total order ranks: a scalar, an association key, or a list of such values
	// (Compare). An instance is refused at any depth.
	RecvOrdered
	// RecvOrderedList is a list of values the total order ranks (Sort). An instance is refused at any depth.
	RecvOrderedList
	// RecvString is a string.
	RecvString
	// RecvNumeric is a number.
	RecvNumeric
	// RecvSized is a string, a list or a map, an instance among them; nil yields zero.
	RecvSized
	// RecvListOrArg is a list of values the total order ranks when the call has no argument, and a scalar
	// when it has one (Min, Max). Without an argument, nil and a list known to be empty are refused.
	RecvListOrArg
	// RecvStringList is a list of strings.
	RecvStringList
	// RecvNumericList is a list of numbers.
	RecvNumericList
)

// ArgKind states what a builtin accepts at one argument position, what its body yields ([BuiltinSpec.Body]),
// and what an operator accepts as an operand. The static checker refuses every other value that is not nil at
// load. ArgOrdered is narrower than the evaluator, which ranks a list above every scalar whatever the list
// holds.
type ArgKind uint8

const (
	// ArgAny is any value, nil included (Contains, Default, Reduce's seed).
	ArgAny ArgKind = iota
	// ArgString is a string (TrimPrefix, Split, Join's separator, Replace's two).
	ArgString
	// ArgNumber is an integer or a float (the arithmetic operators but `%`).
	ArgNumber
	// ArgInteger is an integer (Substring's indices, an index, `%`). A number the checker knows to be a float
	// is refused, whole or not.
	ArgInteger
	// ArgBoolean is a boolean (`!`, `&&`, `||`, a conditional's condition, a predicate's body).
	ArgBoolean
	// ArgPattern is a pattern literal, as written (Match).
	ArgPattern
	// ArgOrdered is any value the total order ranks: a scalar, an association key, nil, or a list of such
	// values (Compare, the ordering operators). An instance is refused at any depth.
	ArgOrdered
	// ArgOrderedScalar is a value the total order ranks that is no list: a scalar, nil, or the key of an
	// association to a type keyed on one property (Min and Max with an argument).
	ArgOrderedScalar
)

// String names the kind as a diagnostic reads it.
func (k ArgKind) String() string {
	switch k {
	case ArgString:
		return "a string"
	case ArgNumber:
		return "a number"
	case ArgInteger:
		return "an integer"
	case ArgBoolean:
		return "a boolean"
	case ArgPattern:
		return "a pattern literal"
	case ArgOrdered:
		return "a value the total order ranks"
	case ArgOrderedScalar:
		return "a scalar the total order ranks"
	case ArgAny:
	}
	return "any value"
}

// BuiltinSpec describes one pipeline builtin as the language defines it. Args has one entry per position up
// to MaxArgs; for an unbounded builtin the last entry repeats. Body is the kind each evaluation of the body
// yields.
type BuiltinSpec struct {
	Name       string
	MinArgs    int
	MaxArgs    int // -1 is unbounded
	MaxParams  int
	AcceptBody bool
	Receiver   ReceiverKind
	Result     BuiltinResult
	Params     ParamBinding
	Args       []ArgKind
	Body       ArgKind
}

// ArgAt returns the kind the builtin accepts at 0-based argument position i, where the last entry repeats
// past the end. It reports false for a negative i and for a builtin that takes no argument.
func (s BuiltinSpec) ArgAt(i int) (ArgKind, bool) {
	if len(s.Args) == 0 || i < 0 {
		return ArgAny, false
	}
	if i >= len(s.Args) {
		return s.Args[len(s.Args)-1], true
	}
	return s.Args[i], true
}

var builtinSpecs = map[string]BuiltinSpec{}

func spec(name string, minArgs, maxArgs, maxParams int, acceptBody bool, recv ReceiverKind, result BuiltinResult, params ParamBinding, args ...ArgKind) {
	builtinSpecs[name] = BuiltinSpec{
		Name: name, MinArgs: minArgs, MaxArgs: maxArgs, MaxParams: maxParams,
		AcceptBody: acceptBody, Receiver: recv, Result: result, Params: params, Args: args,
	}
}

// predicate registers a builtin whose body yields a boolean for each element of its list receiver.
func predicate(name string, result BuiltinResult) {
	spec(name, 0, 0, 1, true, RecvList, result, BindElement)
	s := builtinSpecs[name]
	s.Body = ArgBoolean
	builtinSpecs[name] = s
}

func init() {
	// Collection
	spec("Reduce", 0, 1, 2, true, RecvSeededList, ResultReduced, BindAccumulatorElement, ArgAny)
	spec("Map", 0, 0, 1, true, RecvList, ResultBodyList, BindElement)
	predicate("Filter", ResultFiltered)
	predicate("Count", ResultNumber)
	predicate("All", ResultBoolean)
	predicate("Any", ResultBoolean)
	predicate("AllOrNone", ResultBoolean)
	spec("Compact", 0, 0, 0, false, RecvList, ResultCompacted, BindNone)
	spec("Unique", 0, 0, 0, false, RecvList, ResultReceiver, BindNone)
	spec("Len", 0, 0, 0, false, RecvSized, ResultNumber, BindNone)
	spec("Sum", 0, 0, 0, false, RecvNumericList, ResultNumber, BindNone)
	spec("First", 0, 0, 0, false, RecvList, ResultElement, BindNone)
	spec("Last", 0, 0, 0, false, RecvList, ResultElement, BindNone)
	spec("Sort", 0, 0, 0, false, RecvOrderedList, ResultReceiver, BindNone)
	spec("Reverse", 0, 0, 0, false, RecvList, ResultReceiver, BindNone)
	spec("Flatten", 0, 0, 0, false, RecvList, ResultFlattened, BindNone)
	spec("Contains", 1, 1, 0, false, RecvList, ResultBoolean, BindNone, ArgAny)

	// Control flow
	spec("Then", 0, 0, 1, true, RecvAny, ResultPresentBody, BindPresentReceiver)
	spec("Lest", 0, 0, 0, true, RecvAny, ResultReceiverOrBody, BindNone)
	spec("With", 0, 0, 1, true, RecvAny, ResultBody, BindReceiver)

	// Numeric
	spec("Abs", 0, 0, 0, false, RecvNumeric, ResultReceiverNumber, BindNone)
	spec("Floor", 0, 0, 0, false, RecvNumeric, ResultReceiverNumber, BindNone)
	spec("Ceil", 0, 0, 0, false, RecvNumeric, ResultReceiverNumber, BindNone)
	spec("Round", 0, 0, 0, false, RecvNumeric, ResultReceiverNumber, BindNone)
	spec("Min", 0, 1, 0, false, RecvListOrArg, ResultElementOrArg, BindNone, ArgOrderedScalar)
	spec("Max", 0, 1, 0, false, RecvListOrArg, ResultElementOrArg, BindNone, ArgOrderedScalar)
	spec("Compare", 1, 1, 0, false, RecvOrdered, ResultNumber, BindNone, ArgOrdered)

	// String
	spec("Upper", 0, 0, 0, false, RecvString, ResultString, BindNone)
	spec("Lower", 0, 0, 0, false, RecvString, ResultString, BindNone)
	spec("Trim", 0, 0, 0, false, RecvString, ResultString, BindNone)
	spec("TrimPrefix", 1, 1, 0, false, RecvString, ResultString, BindNone, ArgString)
	spec("TrimSuffix", 1, 1, 0, false, RecvString, ResultString, BindNone, ArgString)
	spec("Split", 1, 1, 0, false, RecvString, ResultList, BindNone, ArgString)
	spec("Join", 1, 1, 0, false, RecvStringList, ResultString, BindNone, ArgString)
	spec("StartsWith", 1, 1, 0, false, RecvString, ResultBoolean, BindNone, ArgString)
	spec("EndsWith", 1, 1, 0, false, RecvString, ResultBoolean, BindNone, ArgString)
	spec("Replace", 2, 2, 0, false, RecvString, ResultString, BindNone, ArgString, ArgString)
	spec("Substring", 1, 2, 0, false, RecvString, ResultString, BindNone, ArgInteger, ArgInteger)

	// Pattern matching
	spec("Match", 1, 1, 0, false, RecvString, ResultList, BindNone, ArgPattern)

	// Utility
	spec("TypeOf", 0, 0, 0, false, RecvAny, ResultString, BindNone)
	spec("IsNil", 0, 0, 0, false, RecvAny, ResultBoolean, BindNone)
	spec("Default", 1, 1, 0, false, RecvAny, ResultReceiverOrArg, BindNone, ArgAny)
	spec("Coalesce", 1, -1, 0, false, RecvAny, ResultReceiverOrArg, BindNone, ArgAny)
}

// LookupBuiltin returns the spec for the builtin of exactly this name. The spec is the caller's own copy.
func LookupBuiltin(name string) (BuiltinSpec, bool) {
	s, ok := builtinSpecs[name]
	s.Args = slices.Clone(s.Args)
	return s, ok
}
