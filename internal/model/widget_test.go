package model

import (
	"strings"
	"testing"
)

func TestWidgetOrigins(t *testing.T) {
	for address, want := range map[string]string{
		"https://My.Example.com/projects/7?x=1": "https://my.example.com",
		"https://my.example.com:8443":           "https://my.example.com:8443",
		"http://localhost:3898/":                "http://localhost:3898",
		"http://127.0.0.1:3898":                 "http://127.0.0.1:3898",
	} {
		if got, err := origin(address); err != nil || got != want {
			t.Errorf("%s: %q, %v", address, got, err)
		}
	}
	// What a browser would not take as one website, or would send in the clear.
	for _, address := range []string{"my.example.com", "http://my.example.com", "https://*.example.com", "https://a.com https://b.com", "https://user@a.com", "javascript:alert(1)", "*"} {
		if got, err := origin(address); err == nil {
			t.Errorf("%s was taken as %q", address, got)
		}
	}
}

func TestDocs(t *testing.T) {
	for path, want := range map[string]bool{
		"README.md": true, "readme.txt": true, "docs/how.md": true, "Docs/deep/plan.html": true, "doc/api.rst": true,
		"main.go": false, "docs/logo.png": false, "src/docs/x.md": false, "CHANGELOG.md": false, "docs/Makefile": false,
	} {
		if isDoc(path) != want {
			t.Errorf("%s: a document is %v", path, !want)
		}
	}
	got := plainHTML("<html><head><style>p { color: red }</style><script>let a = '<p>';</script></head><body><h1>Plan</h1>\n\n\n<p>Ship &amp; learn</p></body></html>")
	if strings.Contains(got, "color") || strings.Contains(got, "let a") || !strings.Contains(got, "Plan") || !strings.Contains(got, "Ship & learn") {
		t.Errorf("the words of a page: %q", got)
	}
	// A made-up project has its README to go by.
	if docs := NewDemoStore().Docs("webshop"); len(docs) != 1 || docs[0].Path != "README.md" {
		t.Errorf("the documents of a made-up project: %v", docs)
	}
}
