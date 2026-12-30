package parser

import (
	"reflect"
	"testing"
)

func TestStripHTMLAndTitle(t *testing.T) {
	body := []byte(`<html><head><title>  Alice &amp; Bob — Profile  </title><style>.x{color:red}</style><script>alert("x")</script></head><body><h1>Hello</h1><p>World &lt;3</p></body></html>`)
	if got := ExtractTitle(body); got != "Alice & Bob — Profile" {
		t.Errorf("ExtractTitle = %q", got)
	}
	if got := StripHTML(`<b>Hello</b> &amp; <i>world</i><script>evil()</script>`); got != "Hello & world" {
		t.Errorf("StripHTML = %q", got)
	}
	if got := ExtractTitle([]byte("<html>no title</html>")); got != "" {
		t.Errorf("ExtractTitle without title = %q", got)
	}
}

func TestExtractURLs(t *testing.T) {
	text := `See https://example.com/a, http://example.org/b?x=1. and (https://example.net/c). Duplicate https://example.com/a`
	got := ExtractURLs(text)
	want := []string{"https://example.com/a", "http://example.org/b?x=1", "https://example.net/c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractURLs = %#v, want %#v", got, want)
	}
}
