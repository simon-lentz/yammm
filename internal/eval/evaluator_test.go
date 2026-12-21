package eval_test

import "testing"

// An invariant fails on false and on nil, and any other value is an error.
func TestEvaluateBool_ReadsNilAsFalse(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"true", "true"},
		{"b", "true"},
		{"false", "false"},
		{"nil", "nil"},
		{"_", "nil"},
		{"absentFlag", "nil"},
		{anInteger, "evaluates to an integer, and an invariant evaluates to a boolean"},
		{aList, "evaluates to a list, and an invariant evaluates to a boolean"},
		{aMap, "evaluates to a map, and an invariant evaluates to a boolean"},
	})
}

// && and || skip the right operand when the left decides, and an operand that is no boolean is an error.
func TestEvaluate_AndOr(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"b && i == 7", "true"},
		{"b && i == 8", "false"},
		{"false && absentFlag", "false"},
		{"true || absentFlag", "true"},
		{"false || i == 7", "true"},
		{"false || i == 8", "false"},
		{"absentFlag && true", "&& takes a boolean as its left operand, and it is nil"},
		{"true && absentFlag", "&& takes a boolean as its right operand, and it is nil"},
		{anInteger + " && true", "&& takes a boolean as its left operand, and it is an integer"},
		{"absentFlag || true", "|| takes a boolean as its left operand, and it is nil"},
		{"false || absentFlag", "|| takes a boolean as its right operand, and it is nil"},
		{anError + " > 0 && true", plusNil},
		{anError + " > 0 || true", plusNil},
	})
}

func TestEvaluate_Conditional(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"b ? { i == 7 : false }", "true"},
		{"!b ? { false : s == \"north\" }", "true"},
		{"absentFlag ? { true : false }", "a conditional takes a boolean as its condition, and it is nil"},
		{anInteger + " ? { true : false }", "a conditional takes a boolean as its condition, and it is an integer"},
		{anError + " > 0 ? { true : false }", plusNil},
	})
}

// A name reads a lambda parameter, else a member, and a member the instance does not hold reads nil.
func TestEvaluate_Names(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"i == 7", "true"},
		{"$i == 7", "true"},
		{"absent == nil", "true"},
		{"$absent == nil", "true"},
		{"$0 == nil", "true"},
		{"$self.i == 7", "true"},
	})
}

func TestEvaluate_MemberRead(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"LINES[0].qty == 5", "true"},
		{aMap + ".qty == 7", "true"},
		{aMap + ".QTY == nil", "true"},
		{aMap + ".Len == nil", "true"},
		{"LINES[0].note == nil", "true"},
		{"$self.absent == nil", "true"},
		{"MAIN.qty == nil", "true"},
		{anInteger + ".qty == nil", "\"qty\" is read from an integer, which has no members"},
		{aList + ".qty == nil", "\"qty\" is read from a list, which has no members"},
		{"(xs -> Reduce(absentInt) |$a, $x| { $a + $x }).qty == nil", plusNil},
	})
}

// An index out of range reads nil, and a string is indexed by rune.
func TestEvaluate_Index(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"xs[0] == 3", "true"},
		{"xs[9] == nil", "true"},
		{"xs[-1] == nil", "true"},
		{"xs[big] == nil", "true"},
		{"[1, 2, 3][1] == 2", "true"},
		{"[1, 2][5] == nil", "true"},
		{"[1, 2][-1] == nil", "true"},
		{"[1, 2][big] == nil", "true"},
		{"s[1] == \"o\"", "true"},
		{"\"日本語\"[1] == \"本\"", "true"},
		{"\"日本語\"[3] == nil", "true"},
		{"s[99] == nil", "true"},
		{"s[-1] == nil", "true"},
		{"s[big] == nil", "true"},
		{"absentList[0] == nil", "true"},
		{"absentList[absentInt] == nil", "true"},
		{"xs[absentInt] == nil", "indexing takes an integer as its index, and it is nil"},
		{anInteger + "[0] == nil", "an integer cannot be indexed"},
		{aMap + "[0] == nil", "a map cannot be indexed"},
		{"(xs -> Reduce(absentInt) |$a, $x| { $a + $x })[0] == nil", plusNil},
		{"xs[" + anError + "] == nil", plusNil},
	})
}

func TestEvaluate_ListLiteral(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"[1, i] == [1, 7]", "true"},
		{"[] == []", "true"},
		{"[" + anError + "] == []", plusNil},
	})
}

// Integer arithmetic is exact within int64, an integer and a float give a float, and float division follows
// IEEE 754.
func TestEvaluate_Arithmetic(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"i + 1 == 8", "true"},
		{"i + f == 9.5", "true"},
		{"f + i == 9.5", "true"},
		{"f + f == 5.0", "true"},
		{"(i + f) -> TypeOf == \"float\"", "true"},
		{"s + \"x\" == \"northx\"", "true"},
		{"xs + [4] == [3, 1, 2, 4]", "true"},
		{"i - 2 == 5", "true"},
		{"f - 1 == 1.5", "true"},
		{"i * 2 == 14", "true"},
		{"f * 2 == 5.0", "true"},
		{"i / 2 == 3", "true"},
		{"-i / 2 == -3", "true"},
		{"f / 2 == 1.25", "true"},
		{"f / 0 > 1.7976931348623157e308", "true"},
		{"-f / 0 < -1.7976931348623157e308", "true"},
		{"(big + 1.0) -> TypeOf == \"float\"", "true"},
		{"i % 2 == 1", "true"},
		{"-i % 2 == -1", "true"},
		{"-i == -7", "true"},
		{"-f == -2.5", "true"},
		{"big - 1 + 1 == big", "true"},
		{"big + 1 == 0", "integer overflow in +"},
		{"small - 1 == 0", "integer overflow in -"},
		{"big * 2 == 0", "integer overflow in *"},
		{"small / -1 == 0", "integer overflow in /"},
		{"-small == 0", "integer overflow in unary -"},
		{"i / 0 == 0", "integer division by zero"},
		{"i % (i - i) == 0", "modulo by zero"},
		{"absentInt + 1 == 1", plusNil},
		{"1 + absentInt == 1", "+ takes two numbers, two strings or two lists, and its operands are an integer and nil"},
		{"absentList + [1] == [1]", "+ takes two numbers, two strings or two lists, and its operands are nil and a list"},
		{anInteger + " + \"a\" == \"a\"", "+ takes two numbers, two strings or two lists, and its operands are an integer and a string"},
		{aBoolean + " + " + aBoolean + " == 0", "+ takes two numbers, two strings or two lists, and its operands are a boolean and a boolean"},
		{"absentInt - 1 == 0", "- takes two numbers, and its operands are nil and an integer"},
		{"absentInt * 2 == 0", "* takes two numbers, and its operands are nil and an integer"},
		{aString + " / 2 == 0", "/ takes two numbers, and its operands are a string and an integer"},
		{"absentInt % 2 == 0", "% takes two integers, and its operands are nil and an integer"},
		{aFloat + " % 2 == 0", "% takes two integers, and its operands are a float and an integer"},
		{"-absentInt == 0", "unary - takes a number as its operand, and it is nil"},
		{"-" + aString + " == 0", "unary - takes a number as its operand, and it is a string"},
		{anError + " - 1 == 0", plusNil},
	})
}

// == and != never err: equality is structural, and values of different kinds are unequal.
func TestEvaluate_Equality(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"i == 7", "true"},
		{"i != 7", "false"},
		{"1 == 1.0", "true"},
		{"\"1\" == 1", "false"},
		{"[1, 2] == [1, 2.0]", "true"},
		{"LINES[0] == LINES[0]", "true"},
		{"LINES[0] == LINES[1]", "false"},
		{"absent == nil", "true"},
		{"absent != nil", "false"},
		{aMap + " != nil", "true"},
		{"nil == " + aMap, "false"},
	})
}

// The total order ranks nil below booleans, numbers, strings and lists, and ranks no instance.
func TestEvaluate_Order(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"i < 8", "true"},
		{"i < 7", "false"},
		{"i <= 7", "true"},
		{"i > 6", "true"},
		{"i >= 8", "false"},
		{"absent < false", "true"},
		{"false < true", "true"},
		{"true < 0", "true"},
		{"1 < \"a\"", "true"},
		{"\"a\" < [0]", "true"},
		{"f > i", "false"},
		{aMap + " < 1", "< cannot rank a map against an integer"},
		{aMap + " <= 1", "<= cannot rank a map against an integer"},
		{aMap + " > 1", "> cannot rank a map against an integer"},
		{aMap + " >= 1", ">= cannot rank a map against an integer"},
	})
}

// A pattern matches any part of the string, and a left operand that is no string is an error.
func TestEvaluate_Match(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"s =~ /or/", "true"},
		{"s =~ /^or/", "false"},
		{"s !~ /^or/", "true"},
		{"s !~ /or/", "false"},
		{"absent =~ /x/", "=~ takes a string as its left operand, and it is nil"},
		{"absent !~ /x/", "!~ takes a string as its left operand, and it is nil"},
		{anInteger + " =~ /x/", "=~ takes a string as its left operand, and it is an integer"},
	})
}

// A nil right operand is an empty list.
func TestEvaluate_In(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"i in [7, 8]", "true"},
		{"i in [8]", "false"},
		{"\"b\" in ss", "true"},
		{"1 in [1.0]", "true"},
		{"1 in absentList", "false"},
		{"1 in " + anInteger, "in takes a list as its right operand, and it is an integer"},
	})
}

func TestEvaluate_Not(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"!b == false", "true"},
		{"!!b", "true"},
		{"!absentFlag", "! takes a boolean as its operand, and it is nil"},
		{"!" + anInteger, "! takes a boolean as its operand, and it is an integer"},
	})
}
