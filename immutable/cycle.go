package immutable

import "reflect"

// startDetectingCyclesAfter is encoding/json's threshold: an ordinary wrap nests less deeply, so it pays a
// depth counter and nothing else.
const startDetectingCyclesAfter = 1000

// cyclePtr identifies one map or slice by the memory it holds. Two slices can share a backing array, so the
// length is part of the identity.
type cyclePtr struct {
	ptr uintptr
	len int
}

// enterCycle records rv on the walk's path and returns the path to pass down. It panics when rv is already on
// it, since no caller can recover from an exhausted stack.
func enterCycle(rv reflect.Value, depth int, seen map[cyclePtr]struct{}) map[cyclePtr]struct{} {
	if depth < startDetectingCyclesAfter {
		return seen
	}
	p := cyclePtr{ptr: rv.Pointer(), len: rv.Len()}
	if _, ok := seen[p]; ok {
		panic("immutable: cycle detected: a value refers to itself")
	}
	if seen == nil {
		seen = make(map[cyclePtr]struct{}, 1)
	}
	seen[p] = struct{}{}
	return seen
}

// leaveCycle takes rv off the walk's path, so a value reached twice without a cycle is wrapped rather than
// refused.
func leaveCycle(rv reflect.Value, depth int, seen map[cyclePtr]struct{}) {
	if depth < startDetectingCyclesAfter || seen == nil {
		return
	}
	delete(seen, cyclePtr{ptr: rv.Pointer(), len: rv.Len()})
}
