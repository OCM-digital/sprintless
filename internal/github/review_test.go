package github

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// An AI review reads a change as a diff and what was asked for as an issue.
func TestWhatAReviewReads(t *testing.T) {
	diff := func(text string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Accept") != "application/vnd.github.diff" {
				fmt.Fprint(w, `{"not": "a diff"}`)
				return
			}
			fmt.Fprint(w, text)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/webshop/compare/{range}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("range") != "main...wishlist" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		diff("diff of the branch")(w, r)
	})
	mux.HandleFunc("GET /repos/acme/webshop/commits/bbb222", diff("diff of the commit"))
	mux.HandleFunc("GET /repos/acme/webshop/issues/12", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"number": 12, "title": "Wishlist", "body": "Customers can save products."}`)
	})
	mux.HandleFunc("GET /repos/acme/webshop/git/ref/heads/wishlist", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object": {"sha": "ccc333"}}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	c := New("acme", "token")
	c.API = server.URL

	if got, err := c.BranchDiff("webshop", "wishlist"); err != nil || got != "diff of the branch" {
		t.Errorf("BranchDiff = %q, %v", got, err)
	}
	if got, err := c.CommitDiff("webshop", "bbb222"); err != nil || got != "diff of the commit" {
		t.Errorf("CommitDiff = %q, %v", got, err)
	}
	if got, err := c.BranchHead("webshop", "wishlist"); err != nil || got != "ccc333" {
		t.Errorf("BranchHead = %q, %v", got, err)
	}
	if title, body, err := c.IssueText("webshop", 12); err != nil || title != "Wishlist" || body != "Customers can save products." {
		t.Errorf("IssueText = %q, %q, %v", title, body, err)
	}
	if _, err := c.BranchDiff("webshop", "gone"); !missing(err) {
		t.Errorf("a branch that is not there: %v, want not found", err)
	}
}
