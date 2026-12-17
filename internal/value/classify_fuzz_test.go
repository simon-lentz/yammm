package value_test

import (
	"encoding/json"
	"testing"

	"github.com/simon-lentz/yammm/internal/value"
)

func FuzzClassify_IntReflexivity(f *testing.F) {
	f.Add(int64(0))
	f.Add(int64(1))
	f.Add(int64(-1))
	f.Add(int64(42))
	f.Add(int64(9007199254740993)) // 2^53 + 1 (beyond float64 precision)
	f.Add(int64(-9007199254740993))
	f.Add(int64(1<<62 - 1))
	f.Add(int64(-1 << 62))

	f.Fuzz(func(t *testing.T, n int64) {
		kind1, _ := value.Classify(n)
		kind2, _ := value.Classify(n)

		if kind1 != kind2 {
			t.Errorf("Classify(%d) not reflexive: %v != %v", n, kind1, kind2)
		}

		if kind1 != value.IntKind {
			t.Errorf("Classify(%d) = %v, want IntKind", n, kind1)
		}
	})
}

func FuzzClassify_FloatReflexivity(f *testing.F) {
	f.Add(0.0)
	f.Add(1.0)
	f.Add(-1.0)
	f.Add(3.14159265358979)
	f.Add(1e308)
	f.Add(1e-308)

	f.Fuzz(func(t *testing.T, n float64) {
		kind1, _ := value.Classify(n)
		kind2, _ := value.Classify(n)

		if kind1 != kind2 {
			t.Errorf("Classify(%f) not reflexive: %v != %v", n, kind1, kind2)
		}

		if kind1 != value.FloatKind {
			t.Errorf("Classify(%f) = %v, want FloatKind", n, kind1)
		}
	})
}

func FuzzClassify_StringReflexivity(f *testing.F) {
	f.Add("")
	f.Add("hello")
	f.Add("日本語")
	f.Add("hello\x00world")
	f.Add("line1\nline2")
	f.Add("emoji: 😀🔥")
	f.Add("a" + string(rune(0x10FFFF)))

	f.Fuzz(func(t *testing.T, s string) {
		kind1, _ := value.Classify(s)
		kind2, _ := value.Classify(s)

		if kind1 != kind2 {
			t.Errorf("Classify(%q) not reflexive: %v != %v", s, kind1, kind2)
		}

		if kind1 != value.StringKind {
			t.Errorf("Classify(%q) = %v, want StringKind", s, kind1)
		}
	})
}

func FuzzClassify_JSONNumber(f *testing.F) {
	f.Add("0")
	f.Add("42")
	f.Add("-42")
	f.Add("3.14")
	f.Add("-3.14")
	f.Add("1e10")
	f.Add("1.5e10")
	f.Add("9007199254740993") // 2^53 + 1

	f.Fuzz(func(t *testing.T, s string) {
		jn := json.Number(s)
		kind1, norm1 := value.Classify(jn)
		kind2, norm2 := value.Classify(jn)

		if kind1 != kind2 {
			t.Errorf("Classify(json.Number(%q)) not reflexive: %v != %v", s, kind1, kind2)
		}

		if norm1 != norm2 {
			t.Errorf("Classify(json.Number(%q)) normalized values differ: %v != %v", s, norm1, norm2)
		}

		switch kind1 {
		case value.IntKind:
			if _, err := jn.Int64(); err != nil {
				t.Errorf("IntKind json.Number(%q) not parseable as int64: %v", s, err)
			}
		case value.FloatKind:
			if _, err := jn.Float64(); err != nil {
				t.Errorf("FloatKind json.Number(%q) not parseable as float64: %v", s, err)
			}
		case value.UnspecifiedKind:
		default:
			t.Errorf("Unexpected kind for json.Number(%q): %v", s, kind1)
		}
	})
}
