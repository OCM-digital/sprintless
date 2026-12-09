package review

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/OCM-digital/sprintless/internal/model"
)

// fakeSource is a repository with one branch and one issue.
type fakeSource struct {
	head  string
	diff  string
	asked []int
}

func (f *fakeSource) BranchHead(name, branch string) (string, error) { return f.head, nil }
func (f *fakeSource) BranchDiff(name, branch string) (string, error) { return f.diff, nil }
func (f *fakeSource) CommitDiff(name, sha string) (string, error)    { return f.diff, nil }
func (f *fakeSource) IssueText(name string, number int) (string, string, error) {
	f.asked = append(f.asked, number)
	return "Gift card balance page", "Show the balance of a gift card when its code is entered.", nil
}

// claude stands in for the Messages API: it answers every request with the
// verdict, streamed, and keeps what it was sent.
func claude(t *testing.T, verdict Verdict, sent *[]map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer sk-test" {
			http.Error(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, http.StatusUnauthorized)
			return
		}
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		json.Unmarshal(data, &body)
		*sent = append(*sent, body)
		answer, _ := json.Marshal(verdict)
		text, _ := json.Marshal(string(answer))
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range [][2]string{
			{"message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`},
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + string(text) + `}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":0}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":20}}`},
			{"message_stop", `{"type":"message_stop"}`},
		} {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event[0], event[1])
		}
	}))
}

// waiting returns a store where the change "Wishlist page" has a pull
// request that waits for the review, and the review as the store tells it.
func waiting(t *testing.T) (*model.Store, model.Review) {
	t.Helper()
	s := model.NewDemoStore()
	v, err := s.AddFromCatalog("webshop", model.CatalogRequirements)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Unassigned[len(v.Unassigned)-1].ID
	if _, err := s.Move("webshop", id, "merge", model.RunnerSprintless); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenPullRequest("webshop", "wishlist", false); err != nil {
		t.Fatal(err)
	}
	return s, review(t, s)
}

func review(t *testing.T, s *model.Store) model.Review {
	t.Helper()
	for _, v := range s.Reviews() {
		if v.Item == "wishlist" {
			return v
		}
	}
	t.Fatal("the change does not wait for the review")
	return model.Review{}
}

func TestReview(t *testing.T) {
	s, _ := waiting(t)
	source := &fakeSource{head: "abc123", diff: "diff --git a/wishlist.tsx b/wishlist.tsx\n+export function Wishlist() {}\n"}
	var sent []map[string]any
	api := claude(t, Verdict{
		Pass: false, Summary: "Saving works, sharing is missing.",
		Requirements: []Finding{{Requirement: "Save a product", Met: "yes", Why: "wishlist.tsx adds it"}, {Requirement: "Share a wishlist", Met: "no", Why: "Nothing in the diff shares anything"}},
	}, &sent)
	defer api.Close()
	r := &Reviewer{Store: s, Source: source, Options: []option.RequestOption{option.WithBaseURL(api.URL), option.WithMaxRetries(0)}}

	// Without a key nothing is sent, and the review says why it waits.
	r.Once(context.Background())
	if got := review(t, s).Result; got.Status != model.StatusWaiting || !strings.Contains(got.Summary, "No Anthropic key") || len(sent) != 0 {
		t.Fatalf("without a key: %+v, %d requests", got, len(sent))
	}

	s.SetAnthropicKey("sk-test")
	r.Once(context.Background())
	got := review(t, s).Result
	if got.Status != model.StatusFailed || got.Summary != "Saving works, sharing is missing." || got.Commit != "abc123" {
		t.Fatalf("result = %+v", got)
	}
	if !strings.Contains(got.Log, "Not met: Share a wishlist") || !strings.Contains(got.Log, "Met: Save a product") {
		t.Errorf("what it found = %q", got.Log)
	}
	if len(sent) != 1 || sent[0]["model"] != Model {
		t.Fatalf("sent = %v", sent)
	}
	data, _ := json.Marshal(sent[0])
	for _, want := range []string{"export function Wishlist", "Customers can save products for later.", "json_schema", `"fallbacks":"default"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the request lacks %q", want)
		}
	}

	// The same commit is not reviewed twice; a new one is.
	r.Once(context.Background())
	if len(sent) != 1 {
		t.Fatalf("%d requests for one commit", len(sent))
	}
	source.head = "def456"
	r.Once(context.Background())
	if got := review(t, s).Result; len(sent) != 2 || got.Commit != "def456" {
		t.Errorf("after a new commit: %d requests, result %+v", len(sent), got)
	}
}

func TestReviewLetsAChangeThrough(t *testing.T) {
	s, v := waiting(t)
	var sent []map[string]any
	api := claude(t, Verdict{Pass: true, Summary: "Does what it says."}, &sent)
	defer api.Close()
	s.SetAnthropicKey("sk-test")
	// The other things the gate asks for are met already.
	for _, p := range s.Projects() {
		for _, it := range p.Items {
			if it.ID != v.Item {
				continue
			}
			for _, c := range it.Checks {
				if c.RequirementID != v.Requirement {
					if _, err := s.Report(p.ID, it.ID, c.RequirementID, model.Result{Status: model.StatusPassed}); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	r := &Reviewer{Store: s, Source: &fakeSource{head: "abc123", diff: "+x\n"}, Options: []option.RequestOption{option.WithBaseURL(api.URL), option.WithMaxRetries(0)}}
	r.Once(context.Background())
	for _, left := range s.Reviews() {
		if left.Item == v.Item {
			t.Errorf("the change still waits for the review: %+v", left.Result)
		}
	}
}

func TestReviewWithABadKey(t *testing.T) {
	s, _ := waiting(t)
	var sent []map[string]any
	api := claude(t, Verdict{Pass: true}, &sent)
	defer api.Close()
	s.SetAnthropicKey("sk-wrong")
	r := &Reviewer{Store: s, Source: &fakeSource{head: "abc123", diff: "+x\n"}, Options: []option.RequestOption{option.WithBaseURL(api.URL), option.WithMaxRetries(0)}}
	r.Once(context.Background())
	got := review(t, s).Result
	if got.Status != model.StatusWaiting || !strings.Contains(got.Summary, "does not accept the key") {
		t.Errorf("result = %+v, want it waiting and saying why", got)
	}
}

func TestAskedReadsTheIssues(t *testing.T) {
	source := &fakeSource{}
	r := &Reviewer{Source: source}
	text, err := r.asked(model.Review{Project: "webshop", Features: []model.Feature{{Title: "Gift card balance page", Ref: "#202"}}})
	if err != nil || len(source.asked) != 1 || source.asked[0] != 202 {
		t.Fatalf("asked for %v, %v", source.asked, err)
	}
	if !strings.Contains(text, `ref="#202"`) || !strings.Contains(text, "Show the balance of a gift card") {
		t.Errorf("text = %q", text)
	}
}
