// Package immutable holds Go values immutably for the public API of the YAMMM library.
//
// [Value] holds one value, [Properties] a string-keyed map, [Slice] a list, and [Key] the components of a
// primary or foreign key. [Wrap] takes any Go value. [WrapProperties], [WrapSlice] and [WrapKey] take a
// map[string]any or a []any and return the container itself:
//
//	props := immutable.WrapProperties(data)
//	if v, ok := props.Get("userName"); ok {
//	    fmt.Println(v.Any())
//	}
//
//	key := immutable.WrapKey([]any{"us", int64(12345)})
//	fmt.Println(key.String()) // ["us",12345]
//
// Each As method of [Value] reads one stored form. A [Properties] or a [Key] is read with a type assertion on
// [Value.Any].
//
// # Copies
//
// Every constructor copies what it is given, by these rules:
//
//   - A map whose key kind is string becomes a [Properties], and its values are copied by the same rules.
//   - A slice of any element type becomes a [Slice], and its elements are copied by the same rules.
//   - A map with another key type becomes a deep copy of its own type. A [Value] or a container inside it
//     contributes its content as Go data where the element type holds that data, and is kept as itself where
//     it does not, as in a map[int]Value, whose values a [Key]'s string renders as empty
//     objects.
//   - A [Value] contributes its content, and a [Properties], a [Slice] or a [Key] is stored as itself.
//   - Any other value, a scalar, a struct, a pointer and an array among them, is stored as given. What it
//     refers to stays shared with the caller.
//
// An array is a scalar's carrier and not a list: uuid.UUID is [16]byte.
//
// # Cyclic values
//
// A constructor panics on a map or a slice that refers to itself. A value stored as given is not walked, so a
// cycle through one is stored with it. [WrapKey] then panics on a cycle encoding/json follows, and
// [Value.String] exhausts the stack on a cycle fmt follows.
//
// # Nil
//
// [Wrap] stores literal nil as nil, a nil string-keyed map as a nil [Properties] and a nil slice as a nil
// [Slice]. [IsNilContainer] tells a nil container from an empty one, and a Clone of a nil container is a
// typed nil.
//
// # Concurrency
//
// All types in this package are safe for concurrent read access.
package immutable
