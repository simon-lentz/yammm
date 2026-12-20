package format_test

import "testing"

func TestSource_AlignsColumns(t *testing.T) {
	t.Parallel()
	checkLayouts(t, []layout{
		{
			"the types of a run of properties",
			typeHead + "\tname String required\n\tage Integer\n\tscore Float[0.0, 100.0]\n}\n",
			typeHead + "\tname  String required\n\tage   Integer\n\tscore Float[0.0, 100.0]\n}\n",
		},
		{
			"the trailing comments of a run",
			typeHead + "\tname String required // the name\n\tage Integer // age\n}\n",
			typeHead + "\tname String required // the name\n\tage  Integer         // age\n}\n",
		},
		{
			"the first annotations of a run, with the modifiers unaligned",
			typeHead + "\tid String primary\n\tstate String @index\n\tname String required @fulltext @writeOnce // n\n\tv Vector[8] @vector(cosine)\n}\n",
			typeHead + "\tid    String primary\n\tstate String          @index\n\tname  String required @fulltext @writeOnce // n\n\tv     Vector[8]       @vector(cosine)\n}\n",
		},
		{
			"a property without an annotation, which sets no annotation column",
			typeHead + "\tstate String @index\n\tkind Enum[\"first\", \"second\"] required\n\tseen Date @writeOnce\n}\n",
			typeHead + "\tstate String @index\n\tkind  Enum[\"first\", \"second\"] required\n\tseen  Date   @writeOnce\n}\n",
		},
		{
			"an at sign in a literal and in a comment, which are no annotation",
			typeHead + "\temail Pattern[\"^a@b$\"] @index\n\tid String // see @index\n\tn String @index // @b\n}\n",
			typeHead + "\temail Pattern[\"^a@b$\"] @index\n\tid    String                  // see @index\n\tn     String           @index // @b\n}\n",
		},
		kept("a comment line ends a run of annotations", typeHead+"\tstate String @index\n\t// c\n\tseen Timestamp @writeOnce\n}\n"),
		{
			"associations and compositions in one run",
			typeHead + "\t--> REL (_:many) Target\n\t--> REL2 (_:one) Target\n\t*-> REL3 (one:many) Target\n}\n",
			typeHead + "\t--> REL  (_:many) Target\n\t--> REL2 (_:one) Target\n\t*-> REL3 (one:many) Target\n}\n",
		},
		{
			"a relation with no multiplicity",
			typeHead + "\t--> REL Target\n\t--> REL2 (one) Target\n}\n",
			typeHead + "\t--> REL  Target\n\t--> REL2 (one) Target\n}\n",
		},
		{
			"data types",
			fileHead + "type Email = Pattern[\"^.+@.+$\"]\ntype Country = String[2, 2]\n",
			fileHead + "type Email   = Pattern[\"^.+@.+$\"]\ntype Country = String[2, 2]\n",
		},
		{
			"a change of kind ends a run",
			typeHead + "\tname String\n\tage Integer\n\t--> REL (one) Target\n\t--> REL2 (many) Target\n}\n",
			typeHead + "\tname String\n\tage  Integer\n\t--> REL  (one) Target\n\t--> REL2 (many) Target\n}\n",
		},
		kept("names and types on lines of their own", fileHead+"type\nA = String\ntype B = String\n\ntype T {\n\tname\n\tString\n\tid String\n\t-->\n\tREL T\n\t--> R T\n}\n"),
		{
			"a relation whose target is on the next line",
			typeHead + "\t--> LONG T\n\t--> REL // c\n\tT\n}\n",
			typeHead + "\t--> LONG T\n\t--> REL    // c\n\tT\n}\n",
		},
		kept("an invariant the parser leaves out of the tree", typeHead+"\tname String ! \"\\xff\" x == 1\n\tlonger_name String\n}\n"),
		kept("a blank line ends a run", typeHead+"\tname String\n\n\tage Integer\n}\n"),
		kept("a comment line ends a run", typeHead+"\tname String\n\t// standalone comment\n\tage Integer\n}\n"),
		kept("an Enum over several lines ends a run", typeHead+"\tname String\n\tstatus Enum[\n\t\t\"a\", // c\n\t\t\"b\"\n\t]\n\tage Integer\n}\n"),
		kept("a property alone", typeHead+"\tname String required\n}\n"),
		kept("a doc comment whose second line reads as a property", typeHead+"\t/* The state code followed by the county code. \"06037\"\n\t   is Los Angeles County, California. */\n\tgeoid String primary\n}\n"),
		kept("a doc comment whose word is longer than each name", typeHead+"\tid String primary\n\t/* A note on the code. The value\n\t   identifies Something specific. */\n\tcode String\n}\n"),
		{
			"a lower-case alias between two properties",
			fileHead + "import \"./o\" as o\n\ntype T {\n\ta String\n\tbb o.Money\n\tccc Integer\n}\n",
			fileHead + "import \"./o\" as o\n\ntype T {\n\ta   String\n\tbb  o.Money\n\tccc Integer\n}\n",
		},
		{
			"a lower-case alias with a modifier and a comment",
			fileHead + "import \"./common\" as common\n\ntype T {\n\tcolor common.Color required // c\n\tn Integer // n\n}\n",
			fileHead + "import \"./common\" as common\n\ntype T {\n\tcolor common.Color required // c\n\tn     Integer               // n\n}\n",
		},
		{
			"an alias with a digit, an underscore and an upper-case letter",
			fileHead + "import \"./o\" as geo_v2Lib\n\ntype T {\n\ta String\n\tbb geo_v2Lib.Money\n}\n",
			fileHead + "import \"./o\" as geo_v2Lib\n\ntype T {\n\ta  String\n\tbb geo_v2Lib.Money\n}\n",
		},
		{
			"an upper-case alias",
			fileHead + "import \"./o\" as O\n\ntype T {\n\ta String\n\tbb O.Money\n}\n",
			fileHead + "import \"./o\" as O\n\ntype T {\n\ta  String\n\tbb O.Money\n}\n",
		},
		kept("a multi-line extends clause with two qualified parents a line", fileHead+"abstract type P {\n}\ntype C extends // head\n\taa.P, b.Q,\n\tc.R, d.S,\n{\n\tx String\n}\n"),
		kept("a multi-line extends clause after an alias", fileHead+"abstract type P {\n}\ntype X = String\ntype C extends // head\n\tP,\n{\n\tx String\n}\n"),
		{
			"a multi-line invariant whose continuation lines start with a word",
			typeHead + "\ta Integer\n\tbb Integer\n\t! \"m\" a > 0 &&\n\t\tbb > 1 &&\n\t\ta < 9\n}\n",
			typeHead + "\ta  Integer\n\tbb Integer\n\t! \"m\" a > 0 &&\n\t\tbb > 1 &&\n\t\ta < 9\n}\n",
		},
		{
			"a property named type whose literal holds an equals sign",
			typeHead + "\tid String primary\n\ttype Pattern[\" = \"]\n\tccc Integer\n}\n",
			typeHead + "\tid   String primary\n\ttype Pattern[\" = \"]\n\tccc  Integer\n}\n",
		},
		{
			"an edge property",
			fileHead + "import \"./o\" as o\n\ntype T {\n\t--> R (one) T {\n\t\tw o.Weight\n\t\tscore Integer\n\t}\n}\n",
			fileHead + "import \"./o\" as o\n\ntype T {\n\t--> R (one) T {\n\t\tw     o.Weight\n\t\tscore Integer\n\t}\n}\n",
		},
	})
}
