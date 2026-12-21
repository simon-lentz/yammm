package ident_test

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/ident"
)

// A word IsInitialism accepts is upper-cased whole when it is an initialism.
func TestIsInitialism(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]bool{
		"jwt": true, "JWT": true, "Ünï": true, "ДНК": true, "中x": true,
		"": false, "s3": false, "utf8": false, "a_b": false, "a b": false, "a-b": false, "é\u0301": false,
	} {
		assert.Equal(t, want, ident.IsInitialism(s), "%q", s)
		if want {
			lower := strings.ToLower(s)
			assert.Equal(t, "X"+strings.ToUpper(lower), ident.ToUpperCamelInitialisms("x_"+lower, map[string]bool{lower: true}))
		}
	}
}

func TestToUpperCamelInitialisms_WithNoInitialisms(t *testing.T) {
	t.Parallel()
	for input, want := range map[string]string{
		"":                               "",
		"blah":                           "Blah",
		"http_server":                    "HttpServer",
		"foo_bar_baz":                    "FooBarBaz",
		"ID_number":                      "IDNumber",
		"HTTP_Server":                    "HTTPServer",
		"St(range)___pCamelCase32_33Foo": "StRangePCamelCase32_33Foo",
		"foo 1 2 bar":                    "Foo1_2Bar",
		"foo 0 0 bar":                    "Foo0_0Bar",
		"foo 9 9 bar":                    "Foo9_9Bar",
		"123name":                        "_123Name",
		"123":                            "_123",
		"9_lives":                        "_9Lives",
		"0value":                         "_0Value",
		"42foo":                          "_42Foo",
		"_123foo":                        "_123Foo",
		"foo123":                         "Foo123",
		"åäö":                            "Åäö",
		"日本":                             "日本",
		"ǅa":                             "Ǆa",
		"x日本":                            "X日本",
	} {
		assert.Equal(t, want, ident.ToUpperCamelInitialisms(input, nil), "%q", input)
	}
}

func TestToUpperCamelInitialisms_UpperCasesAnInitialismWhole(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		inits map[string]bool
		rows  map[string]string
	}{
		{map[string]bool{"id": true, "url": true, "http": true, "json": true}, map[string]string{
			"":             "",
			"color":        "Color",
			"first_name":   "FirstName",
			"id":           "ID",
			"user_id":      "UserID",
			"base_url":     "BaseURL",
			"http_server":  "HTTPServer",
			"json_payload": "JSONPayload",
			"api_key":      "ApiKey",
			"name":         "Name",
		}},
		{map[string]bool{"id": true, "server": true}, map[string]string{
			"userId":         "UserID",
			"URLId":          "URLID",
			"someHTTPServer": "SomeHTTPSERVER",
		}},
	} {
		for input, want := range c.rows {
			assert.Equal(t, want, ident.ToUpperCamelInitialisms(input, c.inits), "%q under %v", input, c.inits)
		}
	}
}

func TestToUpperCamelInitialisms_IsIdempotentOnItsOutput(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(99)) //nolint:gosec // deterministic pseudo-randomness is fine in tests
	alphabet := []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_")
	for range 64 {
		var b strings.Builder
		for range r.Intn(8) + 1 {
			b.WriteRune(alphabet[r.Intn(len(alphabet))])
		}
		once := ident.ToUpperCamelInitialisms(b.String(), nil)
		assert.Equal(t, once, ident.ToUpperCamelInitialisms(once, nil), "%q", b.String())
	}
}
