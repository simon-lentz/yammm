package immutable

import "testing"

func wantString(t *testing.T, v Value, want string) {
	t.Helper()
	s, ok := v.AsString()
	if !ok || s != want {
		t.Errorf("AsString() = %q, %v; want %q, true", s, ok, want)
	}
}

func wantInt(t *testing.T, v Value, want int64) {
	t.Helper()
	n, ok := v.AsInt()
	if !ok || n != want {
		t.Errorf("AsInt() = %d, %v; want %d, true", n, ok, want)
	}
}

func wantBool(t *testing.T, v Value, want bool) {
	t.Helper()
	b, ok := v.AsBool()
	if !ok || b != want {
		t.Errorf("AsBool() = %v, %v; want %v, true", b, ok, want)
	}
}

func wantNil(t *testing.T, v Value) {
	t.Helper()
	if v.Any() != nil {
		t.Errorf("Any() = %#v; want nil", v.Any())
	}
}
