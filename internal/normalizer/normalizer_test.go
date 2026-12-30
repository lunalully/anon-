package normalizer

import (
	"reflect"
	"testing"
)

func TestNormalizeUsername(t *testing.T) {
	good := map[string]string{
		"  @Luna_Dev  ": "luna_dev",
		"user.name-1":   "user.name-1",
		"a":             "a",
	}
	for in, want := range good {
		got, err := NormalizeUsername(in)
		if err != nil || got != want {
			t.Errorf("NormalizeUsername(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "@", "bad user", "bad!", "_underscore_start", "-dash", "..", "josé"} {
		if got, err := NormalizeUsername(in); err == nil {
			t.Errorf("NormalizeUsername(%q) = %q, want error", in, got)
		}
	}
	if _, err := NormalizeUsername("a" + string(make([]byte, 65))); err == nil {
		t.Error("expected error for overlong username")
	}
}

func TestUsernameVariations(t *testing.T) {
	got := UsernameVariations("Luna_Example", 8)
	want := []string{"luna_example", "lunaexample", "luna.example", "luna-example"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UsernameVariations = %#v, want %#v", got, want)
	}
	got = UsernameVariations("luna", 8)
	if !reflect.DeepEqual(got, []string{"luna"}) {
		t.Fatalf("single token variations = %#v", got)
	}
	if got := UsernameVariations("luna.example.dev", 3); len(got) != 3 {
		t.Fatalf("limit not respected: %#v", got)
	}
}

func TestParseAlso(t *testing.T) {
	got, err := ParseAlso([]string{"Luna_Dev, lunax", "@luna_dev"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"luna_dev", "lunax"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseAlso = %#v, want %#v", got, want)
	}
	if _, err := ParseAlso([]string{"bad name"}); err == nil {
		t.Fatal("expected error for invalid alternate username")
	}
}

func TestNormalizeEmail(t *testing.T) {
	cases := []struct {
		in, local, domain, norm string
	}{
		{"User@Example.COM", "user", "example.com", "user@example.com"},
		{"first.last+tag@sub.example.co.uk", "first.last+tag", "sub.example.co.uk", "first.last+tag@sub.example.co.uk"},
		{"user@bücher.de", "user", "xn--bcher-kva.de", "user@xn--bcher-kva.de"},
		{"user@example.com.", "user", "example.com", "user@example.com"},
	}
	for _, c := range cases {
		p, err := NormalizeEmail(c.in)
		if err != nil {
			t.Errorf("NormalizeEmail(%q) error: %v", c.in, err)
			continue
		}
		if p.Local != c.local || p.Domain != c.domain || p.Normalized != c.norm {
			t.Errorf("NormalizeEmail(%q) = %+v", c.in, p)
		}
	}
	for _, in := range []string{"", "plain", "a@b", "a@b..com", "a..b@example.com", ".a@example.com", "Name <a@example.com>", "a b@example.com", "a@example.com extra"} {
		if p, err := NormalizeEmail(in); err == nil {
			t.Errorf("NormalizeEmail(%q) = %+v, want error", in, p)
		}
	}
}

func TestNameFunctions(t *testing.T) {
	if got := NormalizeName("  José   da Silva "); got != "jose da silva" {
		t.Errorf("NormalizeName = %q", got)
	}
	if got := CleanPersonName(` "Luna   Example" `); got != "Luna Example" {
		t.Errorf("CleanPersonName = %q", got)
	}

	variants := NameVariations("Dr. Luna Example", false)
	values := map[string]bool{}
	for _, v := range variants {
		values[v.Value] = true
	}
	if !values["Luna Example"] {
		t.Errorf("expected honorific-stripped variant, got %#v", variants)
	}
	if len(variants) > 4 {
		t.Errorf("non-deep variants exceed limit: %#v", variants)
	}

	deep := NameVariations("Luna Maria Example", true)
	if len(deep) == 0 || len(deep) > 8 {
		t.Fatalf("deep variants out of range: %#v", deep)
	}
	deepValues := map[string]bool{}
	for _, v := range deep {
		deepValues[v.Value] = true
	}
	for _, want := range []string{"Luna Example", "Example Luna", "L. Example", "Luna E."} {
		if !deepValues[want] {
			t.Errorf("deep variants missing %q: %#v", want, deep)
		}
	}

	if got := NameVariations("Last, First", false); len(got) == 0 || got[0].Value != "First Last" {
		t.Errorf("comma-reordered name missing: %#v", got)
	}
}

func TestDeriveHandles(t *testing.T) {
	got := DeriveHandles("Luna Example", false)
	wantSome := []string{"lunaexample", "luna.example", "luna_example", "luna-example", "lexample", "lunae"}
	set := map[string]bool{}
	for _, h := range got {
		set[h] = true
	}
	for _, w := range wantSome {
		if !set[w] {
			t.Errorf("DeriveHandles missing %q in %#v", w, got)
		}
	}
	if len(got) > 8 {
		t.Errorf("non-deep handles exceed 8: %#v", got)
	}
	deep := DeriveHandles("Luna Maria Example", true)
	if len(deep) == 0 || len(deep) > 14 {
		t.Fatalf("deep handles out of range: %#v", deep)
	}
	deepSet := map[string]bool{}
	for _, h := range deep {
		deepSet[h] = true
	}
	if !deepSet["lunamariaexample"] {
		t.Errorf("deep handles missing middle-name combination: %#v", deep)
	}
	if got := DeriveHandles("Dr. Luna de Example", false); len(got) == 0 || got[0] != "lunaexample" {
		t.Errorf("particle/honorific handling failed: %#v", got)
	}
	if got := DeriveHandles("Luna", false); !reflect.DeepEqual(got, []string{"luna"}) {
		t.Errorf("single-name handle = %#v", got)
	}
}

func TestRegistrableDomain(t *testing.T) {
	cases := map[string]string{
		"sub.example.co.uk": "example.co.uk",
		"www.github.com":    "github.com",
		"a.b.example.com":   "example.com",
		"localhost":         "localhost",
		"127.0.0.1":         "127.0.0.1",
		"::1":               "::1",
		"":                  "",
	}
	for in, want := range cases {
		if got := RegistrableDomain(in); got != want {
			t.Errorf("RegistrableDomain(%q) = %q, want %q", in, got, want)
		}
	}
}
