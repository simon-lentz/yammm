package format

import "testing"

// TestSource_FoldsTheEnumTheTreePlaces pins that folding a multiline Enum
// slices its prefix at the Enum type the parse tree places, so an "Enum[" in a
// value is data, on a property, an edge property or a data type.
func TestSource_FoldsTheEnumTheTreePlaces(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, src, want string }{
		{
			"a value that spells Enum[",
			typeHead + "\tid String primary\n\tstatus Enum[\n\t\t\"Enum[z\",\n\t\t\"a\",\n\t] required\n}\n",
			typeHead + "\tid     String primary\n\tstatus Enum[\"Enum[z\", \"a\"] required\n}\n",
		},
		{
			"an edge property",
			typeHead + "\tid String primary\n\t--> R (one) T {\n\t\tkind Enum[\n\t\t\t\"Enum[\",\n\t\t\t\"b\",\n\t\t]\n\t}\n}\n",
			typeHead + "\tid String primary\n\t--> R (one) T {\n\t\tkind Enum[\"Enum[\", \"b\"]\n\t}\n}\n",
		},
		{
			"a data type",
			fileHead + "type Kind = Enum[\n\t\"Enum[\",\n\t\"b\",\n]\n",
			fileHead + "type Kind = Enum[\"Enum[\", \"b\"]\n",
		},
	} {
		got, err := formatText(tt.src)
		if err != nil {
			t.Fatalf("%s: Source: %v", tt.name, err)
		}
		if got != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
	}
}
