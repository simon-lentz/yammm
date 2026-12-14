package schema_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// The member that does not parse may be the key its author wrote.
func TestLoad_ATypeThatLostAMemberIsNotBlamedForItsKey(t *testing.T) {
	t.Parallel()
	for _, member := range []string{
		"id String required primary", "id String Primary", "id String primary\n\tx", "id String[1, primary",
		"id String primary @index(1,\n\t\tb c)", "id String @index primary",
	} {
		t.Run(member, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\ntype T {\n\t" + member + "\n}\n\ntype Keyless {\n\tname String\n}\n"
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
			})
			counts := codeCounts(res)
			if counts[diag.E_SYNTAX] == 0 {
				t.Fatalf("precondition: the member is a syntax error; got %v", res)
			}
			if n := counts[diag.E_NO_PRIMARY_KEY]; n != 1 {
				t.Errorf("want E_NO_PRIMARY_KEY for Keyless alone; got %d: %v", n, res)
			}
			for is := range res.Issues() {
				if is.Code() == diag.E_NO_PRIMARY_KEY && !strings.Contains(is.Message(), `"Keyless"`) {
					t.Errorf("E_NO_PRIMARY_KEY names the type that lost a member: %s", is.Message())
				}
			}
		})
	}
}

func TestLoad_ATypeCutOffAtEndOfInputIsNotBlamedForItsKey(t *testing.T) {
	t.Parallel()
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), "schema \"s\"\ntype T {\n\tname String\n", "s.yammm", schema.WithWarnings(warn))
	})
	if counts := codeCounts(res); counts[diag.E_SYNTAX] != 1 || counts[diag.E_NO_PRIMARY_KEY] != 0 {
		t.Errorf("want one E_SYNTAX and no E_NO_PRIMARY_KEY; got %v", res)
	}
}

func TestLoad_ATypeWhoseSupertypeLostAMemberIsNotBlamedForItsKey(t *testing.T) {
	t.Parallel()
	for _, member := range []string{`id Pattern["a", "b"] primary`, "id Integer[1, 2, 3] primary", "id String Primary"} {
		t.Run(member, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\nabstract type B {\n\t" + member + "\n}\n\ntype C extends B {\n}\n"
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
			})
			if counts := codeCounts(res); counts[diag.E_SYNTAX] == 0 || counts[diag.E_NO_PRIMARY_KEY] != 0 {
				t.Errorf("want the member's E_SYNTAX and no E_NO_PRIMARY_KEY; got %v", res)
			}
		})
	}
}

// Skipped text that holds no token able to begin a member loses none.
func TestLoad_ASkipThatHoldsNoMemberLeavesTheKeyJudged(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"name String @index()", "name String\n\t@@index()", "name String @index // c\n\t()",
		"name String\n\t)", "name String @index(foo bar)",
		"name String @index(1 /* c */ 2)", "name String @index(1 @@ 2)", "name String @index(1 ! 2)",
		"name String @index(1 --> 2)",
		"name String @index /* c */ (1 2)", "name String @index(1 2) /* c */", "name String\n\t/* c */",
		"name String @index(1 2) @index(3 4)",
	} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\ntype T {\n\t" + body + "\n}\n"
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
			})
			if counts := codeCounts(res); counts[diag.E_SYNTAX] == 0 || counts[diag.E_NO_PRIMARY_KEY] != 1 {
				t.Errorf("want the E_SYNTAX and one E_NO_PRIMARY_KEY; got %v", res)
			}
		})
	}
}

// The parenthesis may have swallowed a member its author wrote.
func TestLoad_AMemberSwallowedByAnOpenParenthesisIsNotBlamedForTheKey(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"name String @index(1 id String primary", "name String @index(1 id Strin\n\tage Integer",
	} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\ntype T {\n\t" + body + "\n}\n"
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
			})
			if counts := codeCounts(res); counts[diag.E_SYNTAX] == 0 || counts[diag.E_NO_PRIMARY_KEY] != 0 {
				t.Errorf("want the E_SYNTAX and no E_NO_PRIMARY_KEY; got %v", res)
			}
		})
	}
}

// The grammar reads an annotation's name past spaces and comments.
func TestLoad_AnAnnotationNameApartFromItsAtSignLosesNoMember(t *testing.T) {
	t.Parallel()
	for stray, lost := range map[string]bool{
		"@ unique": false, "@\n\tunique": false, "@ // c\n\tunique": false, "@ unique(1 2)": false,
		"@\tunique(1)": false, "@ Primary": false, "@ unique ( name String )": false, "@unique": false,
		"@/* d */unique": false, "@-->": true,
	} {
		t.Run(stray, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\ntype B {\n\tid String primary\n}\n\ntype T {\n\tname String\n\t--> R (one) B\n\t" +
				stray + "\n}\n"
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
			})
			counts := codeCounts(res)
			if counts[diag.E_SYNTAX] == 0 {
				t.Fatalf("precondition: the stray text is a syntax error; got %v", res)
			}
			if want := map[bool]int{false: 1, true: 0}[lost]; counts[diag.E_NO_PRIMARY_KEY] != want {
				t.Errorf("want %d E_NO_PRIMARY_KEY; got %v", want, res)
			}
		})
	}
}

// The parentheses that hold the member start close, though an outer one stays open where the body ends.
func TestLoad_AMemberInsideClosedParenthesesWithinAnOpenOneIsNoMember(t *testing.T) {
	t.Parallel()
	for body, lost := range map[string]bool{
		"name String @index(1 id Strin\n\tage Integer\n\t)": false,
		"name String @index( ( name2 )":                     false, "name String @index( ( name2 ) id String primary": true,
		"name String @index( id String primary ( name2 )": true,
	} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\ntype T {\n\t" + body + "\n}\n"
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
			})
			counts := codeCounts(res)
			if counts[diag.E_SYNTAX] == 0 {
				t.Fatalf("precondition: the text is a syntax error; got %v", res)
			}
			if want := map[bool]int{false: 1, true: 0}[lost]; counts[diag.E_NO_PRIMARY_KEY] != want {
				t.Errorf("want %d E_NO_PRIMARY_KEY; got %v", want, res)
			}
		})
	}
}
