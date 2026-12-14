package expr

import "slices"

// BuiltinResult states how a pipeline builtin types its result, relative to
// its receiver. The static checker in the schema layer uses it to follow a
// type through a pipeline; the evaluator does not consult it.
type BuiltinResult uint8

const (
	// ResultNumber is a number the static checker does not know to be a float
	// (Len, Count and Compare, which yield an integer, and Sum, which yields an
	// integer or a float). The checker types each result by its subkind, as it
	// types a receiver and an argument by theirs, so the stage after the call
	// is judged: a number into a string builtin is refused at load.
	ResultNumber BuiltinResult = iota
	// ResultReceiverNumber is a number, a float when the receiver is one (Abs,
	// Floor, Ceil, Round).
	ResultReceiverNumber
	// ResultReceiver is a list of the receiver's elements: the receiver's type,
	// and the empty list for a receiver that is always nil (Unique, Sort,
	// Reverse).
	ResultReceiver
	// ResultFiltered is a list of the receiver's elements the body answers true
	// for, so it is empty under a body that is always false (Filter).
	ResultFiltered
	// ResultCompacted is a list of the receiver's elements that are not nil, so
	// it is empty over elements that are always nil (Compact).
	ResultCompacted
	// ResultElement is one element of the receiver, and nil for a receiver that
	// holds none (First, Last).
	ResultElement
	// ResultBodyList is a list whose element is the body's type, and the empty
	// list for a receiver that holds none (Map).
	ResultBodyList
	// ResultBody is the body's type (With).
	ResultBody
	// ResultPresentBody is the body's type over a receiver that holds a value,
	// and nil over an absent one, where the builtin runs no body (Then).
	ResultPresentBody
	// ResultFlattened is the receiver with one level of nesting removed; a
	// list whose elements are not lists is unchanged, and one whose elements
	// are always the empty list is empty (Flatten).
	ResultFlattened
	// ResultList is a list of scalars (Split, Match).
	ResultList
	// ResultElementOrArg is one element of a list receiver when the call has no
	// argument, and the receiver or the argument when it has one (Min, Max).
	// The order ranks nil lowest, so Min with an argument is the lower-ranked
	// of the two, and Max is either: the lower when the higher is absent.
	ResultElementOrArg
	// ResultReceiverOrArg is the receiver's type when the receiver holds a
	// value and the first non-nil argument's when it is nil (Default,
	// Coalesce). The static checker refuses two alternatives of disjoint kinds
	// and types the result as the join of those the call can yield, so the
	// stage after the call is typed by a value it predicted.
	ResultReceiverOrArg
	// ResultReduced is the seed over a receiver that holds no element, and no
	// claim otherwise (Reduce).
	ResultReduced
	// ResultReceiverOrBody is the receiver's type when the receiver holds a
	// value and the body's when it is nil (Lest), typed by the rule
	// [ResultReceiverOrArg] states.
	ResultReceiverOrBody
	// ResultString is a string (Upper, Lower, Trim, TrimPrefix, TrimSuffix,
	// Join, Replace, Substring, TypeOf).
	ResultString
	// ResultBoolean is a boolean (All, Any, AllOrNone, Contains, StartsWith,
	// EndsWith, IsNil).
	ResultBoolean
)

// ParamBinding states what a builtin binds its lambda parameters to.
type ParamBinding uint8

const (
	// BindNone: the builtin binds no parameter. Lest evaluates its body in
	// the caller's scope and so binds none although it takes a body.
	BindNone ParamBinding = iota
	// BindElement: the single parameter (or $0) is one element of the receiver.
	BindElement
	// BindReceiver: the single parameter (or $0) is the receiver itself, nil
	// when the receiver is nil (With).
	BindReceiver
	// BindPresentReceiver: the single parameter (or $0) is the receiver, which
	// is never nil: the builtin runs no body on a nil receiver (Then).
	BindPresentReceiver
	// BindAccumulatorElement: the first parameter (or $0) is the accumulator,
	// the second (or $1) is one element of the receiver.
	BindAccumulatorElement
)

// ReceiverKind states what a builtin accepts as its receiver. The evaluator
// refuses the rest, so the static checker refuses it at load. A kind is as
// narrow as the implementation: a string builtin takes a string, not any
// scalar, because a number reaching it is an error. The three kinds that name
// the total order are narrower than the evaluator, which ranks a list above
// every scalar whatever the list holds.
type ReceiverKind uint8

const (
	// RecvAny: any value, nil included.
	RecvAny ReceiverKind = iota
	// RecvList: a list. A scalar, an instance or an association key is refused.
	RecvList
	// RecvSeededList: a list, and nil or a list known to be empty only when
	// the call has an argument, the seed: with none the builtin errors on a
	// list of no element. Reduce alone takes it.
	RecvSeededList
	// RecvOrdered: any value the total order ranks — a scalar, an association
	// key, a list of such values. An instance is refused, and a list that holds
	// one. Compare alone takes it.
	RecvOrdered
	// RecvOrderedList: a list of values the total order ranks. A scalar is
	// refused, and a list that holds an instance at any depth, because the
	// elements are ordered. Sort alone takes it.
	RecvOrderedList
	// RecvString: a string. A number, a boolean, a list or an instance is
	// refused.
	RecvString
	// RecvNumeric: a number. A string, a boolean, a list or an instance is
	// refused.
	RecvNumeric
	// RecvSized: a string, a list or a map (an instance among them); nil
	// yields zero. A number or a boolean is refused.
	RecvSized
	// RecvListOrArg: a list of values the total order ranks when the call has
	// no argument, when the builtin ranks the list's elements and errors on a
	// list of no element, so nil and a list known to be empty are refused; a
	// scalar when it has one, when the builtin ranks receiver against argument.
	// An instance is refused either way, a list with an argument. What the call
	// RESULTS in is [ResultElementOrArg]'s question, not this one's.
	RecvListOrArg
	// RecvStringList: a list of strings. A list of numbers or instances is
	// refused.
	RecvStringList
	// RecvNumericList: a list of numbers. A list of strings or instances is
	// refused.
	RecvNumericList
)

// ArgKind states what a builtin accepts at one argument position, what its
// body yields ([BuiltinSpec.Body]), and what an operator accepts as an operand. As with [ReceiverKind], the evaluator refuses
// every other value that is not nil where it reads the position, so the static
// checker refuses one at load, whether or not an evaluation reads it. ArgOrdered
// is the one kind the checker holds narrower than the evaluator, which ranks a
// list above every scalar whatever the list holds.
type ArgKind uint8

const (
	// ArgAny: any value, nil included (Contains, Default, Reduce's seed).
	ArgAny ArgKind = iota
	// ArgString: a string. A number, a boolean, a list or an instance is
	// refused (TrimPrefix, Split, Join's separator, Replace's two).
	ArgString
	// ArgNumber: an integer or a float (the arithmetic operators but `%`).
	ArgNumber
	// ArgInteger: an integer. A number the checker knows to be a float is
	// refused, whole or not (Substring's indices, an index, `%`).
	ArgInteger
	// ArgBoolean: a boolean (`!`, `&&`, `||`, a conditional's condition, a
	// predicate's body).
	ArgBoolean
	// ArgPattern: a pattern literal, as written (Match). The right of `=~` and
	// `!~` takes one by the checker's own rule, with its own message.
	ArgPattern
	// ArgOrdered: any value the total order ranks — a scalar, an association
	// key, a list of such values, nil. An instance is refused, and a list that
	// holds one (Compare, the ordering operators).
	ArgOrdered
	// ArgOrderedScalar: a value the total order ranks that is no list — a
	// scalar, the key of an association to a type keyed on one property, nil
	// (Min and Max with an argument, which rank a scalar against a scalar).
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

// BuiltinSpec describes one pipeline builtin as the language defines it. The
// evaluator enforces the arity fields; the static checker uses all of them.
// Both read this one table, so neither can drift from the other.
//
// Args states the kind at each argument position, one entry per position up
// to MaxArgs; for an unbounded builtin the last entry repeats. It is empty
// exactly when the builtin takes no argument. Body states the kind each
// evaluation of the body yields: a boolean for a predicate, any value for
// every other builtin that takes a body.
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

// ArgAt returns the kind the builtin accepts at 0-based argument position i:
// the entry at i, or the last entry when the builtin's arguments repeat. It
// reports false for a builtin that takes no argument.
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

// predicate registers a builtin whose body is a predicate over each element
// of its list receiver: every evaluation of the body yields a boolean.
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

// LookupBuiltin returns the spec for the builtin of exactly this name.
func LookupBuiltin(name string) (BuiltinSpec, bool) {
	s, ok := builtinSpecs[name]
	// Args is the value type's only reference-typed field; unaliased, a caller
	// writing through it cannot corrupt the catalogue.
	s.Args = slices.Clone(s.Args)
	return s, ok
}
