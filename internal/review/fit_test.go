package review

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/OCM-digital/sprintless/internal/model"
)

// The requirements of a project with a purpose are held against it by
// Claude, once, and what Claude says is what the project shows.
func TestScoperHoldsRequirementsAgainstThePurpose(t *testing.T) {
	store := model.NewDemoStore()
	if _, err := store.SetPurposes("webshop", []model.Purpose{{Text: "Customers find what they look for."}}); err != nil {
		t.Fatal(err)
	}
	var sent []string
	claude := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		sent = append(sent, string(data))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":20},"content":[{"type":"text","text":"{\"requirements\":[{\"ref\":\"#207\",\"score\":10,\"why\":\"Search is the purpose.\"},{\"ref\":\"#213\",\"score\":2,\"why\":\"Nobody asked for reminders.\"},{\"ref\":\"#999\",\"score\":5,\"why\":\"Not one of them.\"}]}"}]}`))
	}))
	defer claude.Close()
	s := &Scoper{Store: store, Options: []option.RequestOption{option.WithBaseURL(claude.URL), option.WithMaxRetries(0)}}

	// Without a key there is nobody to ask.
	s.Once(context.Background())
	if len(sent) != 0 {
		t.Fatal("Claude was asked without a key")
	}
	store.SetAnthropicKey("sk-test")
	s.Once(context.Background())
	if len(sent) != 1 || !strings.Contains(sent[0], "Customers find what they look for.") || !strings.Contains(sent[0], "Faster product search") || !strings.Contains(sent[0], "json_schema") {
		t.Fatalf("Claude was sent %v", sent)
	}
	if strings.Contains(sent[0], "Buy a gift card") {
		t.Error("a requirement that is done was sent")
	}
	var fits map[string]model.Fit
	for _, p := range store.Projects() {
		if p.ID == "webshop" {
			fits = p.Fits
		}
	}
	if fits["#207"].Score != 10 || fits["#213"].Score != 2 || fits["#213"].Why != "Nobody asked for reminders." || len(fits) != 2 {
		t.Errorf("fits = %+v", fits)
	}
	// What Claude left out is not asked about again right away.
	s.Once(context.Background())
	if len(sent) != 1 {
		t.Errorf("Claude was asked %d times", len(sent))
	}
}
