package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/review"
)

// Taking a requirement in through a dialogue with Claude: for the people of
// a project, on the website, and for the users of another website, through
// the widget that website shows in a frame.
//
// The widget trusts nothing a browser brings but a session. The other
// website's server holds the project's key and asks for a session per person;
// the key never reaches a browser. A session holds for a short while, says
// who the person is, and ends when the key is renewed or the widget closed.

const (
	// How long a session of the widget holds.
	widgetSessionLasts = 2 * time.Hour
	// How much one person asks Claude and adds through the widget, and how
	// much comes through a project's widget in a day, whoever asks. Claude is
	// paid for with the server's key, and the backlog is read by people.
	widgetAsksEach       = 40
	widgetAsksEachPer    = 10 * time.Minute
	widgetAsksEachADay   = 150
	widgetAsksADay       = 600
	widgetTicketsEach    = 10
	widgetTicketsPer     = time.Hour
	widgetTicketsEachDay = 20
	widgetTicketsADay    = 100
	// A session is asked for each time someone opens the page it is on.
	widgetSessionsEach   = 60
	widgetSessionsAnHour = 3000
)

// limiter counts what is done under a name, so there is an end to it.
type limiter struct {
	mu   sync.Mutex
	seen map[string][]time.Time
}

// allow reports whether one more is within the most there may be in a span
// of time, and counts it when it is.
func (l *limiter) allow(key string, most int, per time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.seen == nil {
		l.seen = map[string][]time.Time{}
	}
	// Now and then, what is long past is let go of.
	if len(l.seen) > 5000 {
		for k, times := range l.seen {
			if now.Sub(times[len(times)-1]) > 24*time.Hour {
				delete(l.seen, k)
			}
		}
	}
	times := l.seen[key]
	for len(times) > 0 && now.Sub(times[0]) > per {
		times = times[1:]
	}
	if len(times) >= most {
		l.seen[key] = times
		return false
	}
	l.seen[key] = append(times, now)
	return true
}

// widgetSession is what a session of the widget says, signed by the server.
type widgetSession struct {
	Project string `json:"p"`
	Print   string `json:"k"` // the key it was made with
	User    string `json:"u,omitempty"`
	Name    string `json:"n,omitempty"`
	Contact string `json:"c,omitempty"`
	Until   int64  `json:"e"`
}

type intake struct {
	store  *model.Store
	secret []byte
	limits limiter
}

func (in *intake) sign(s widgetSession) string {
	enc := base64.RawURLEncoding
	data, _ := json.Marshal(s)
	note := enc.EncodeToString(data)
	mac := hmac.New(sha256.New, in.secret)
	mac.Write([]byte(note))
	return note + "." + enc.EncodeToString(mac.Sum(nil))
}

// session returns the session a request of the widget carries, when the
// server made it, it still holds, and the widget it is for is still open
// with the same key.
func (in *intake) session(r *http.Request) (widgetSession, model.WidgetAccess, bool) {
	var s widgetSession
	token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	note, sig, cut := strings.Cut(token, ".")
	if !found || !cut {
		return s, model.WidgetAccess{}, false
	}
	enc := base64.RawURLEncoding
	mac := hmac.New(sha256.New, in.secret)
	mac.Write([]byte(note))
	given, err := enc.DecodeString(sig)
	if err != nil || !hmac.Equal(given, mac.Sum(nil)) {
		return s, model.WidgetAccess{}, false
	}
	data, err := enc.DecodeString(note)
	if err != nil || json.Unmarshal(data, &s) != nil || time.Now().Unix() > s.Until {
		return s, model.WidgetAccess{}, false
	}
	// A session is of the project's own widget, or of the portal's key.
	access, open := in.store.WidgetOf(s.Project)
	if model.IsPortalPrint(s.Print) {
		access, open = in.store.PortalWidgetOf(s.Project)
	}
	if !open || !hmac.Equal([]byte(access.Print), []byte(s.Print)) {
		return s, model.WidgetAccess{}, false
	}
	return s, access, true
}

// What someone outside the project wrote ends up in an issue on GitHub and,
// from there, in what Claude is given to read. It is written so that it does
// neither any harm.
var (
	// What a reader of the issue would not see, but Claude would.
	hiddenText = regexp.MustCompile(`(?s)<!--.*?(-->|$)`)
	// Other ways of writing @ and #.
	writtenAt   = regexp.MustCompile(`(?i)&(#0*64|#x0*40|commat);`)
	writtenHash = regexp.MustCompile(`(?i)&(#0*35|#x0*23|num);`)
	// The tags Claude is given material in.
	materialTag = regexp.MustCompile(`(?i)<(\s*/?\s*(requirement|purpose|document|ticket_as|change|difference))`)
	issueNumber = regexp.MustCompile(`#(\d)`)
	// What a name is not written with, and Markdown is.
	notInNames  = regexp.MustCompile("[\\[\\]()<>*_`~|\\\\#@!]")
	mailAddress = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$`)
)

// quiet returns text from outside as it is written into an issue: without
// what is hidden, with no @ that tells someone on GitHub, no number that
// ties it to another issue, and no tag that Claude would take for the end of
// what it was given.
func quiet(text string) string {
	text = hiddenText.ReplaceAllString(text, "")
	text = writtenAt.ReplaceAllString(text, "@")
	text = writtenHash.ReplaceAllString(text, "#")
	text = materialTag.ReplaceAllString(text, "&lt;$1")
	text = strings.ReplaceAll(text, "@", "@\u200b")
	return issueNumber.ReplaceAllString(text, "#\u200b$1")
}

// oneLine is a text someone gave about themselves, as one short line.
func oneLine(text string, most int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > most {
		text = strings.ToValidUTF8(text[:most], "")
	}
	return text
}

// mail returns an address when it is one, and nothing otherwise.
func mail(address string) string {
	address = strings.TrimSpace(address)
	if len(address) > 200 || !mailAddress.MatchString(address) {
		return ""
	}
	return address
}

// seal is what shows that the server gave an answer of Claude's to one
// person in one project. The widget's dialogue is kept by the browser, and
// an answer that comes back without it was never Claude's.
func (in *intake) seal(who string, t review.Turn) string {
	data, _ := json.Marshal(struct {
		Who    string
		Text   string
		Ticket *review.Ticket
	}{who, t.Text, t.Ticket})
	mac := hmac.New(sha256.New, in.secret)
	mac.Write([]byte("an answer\n"))
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// isJSON reports whether a request says it carries JSON. A page on another
// website cannot make a browser send that without the server's leave.
func isJSON(r *http.Request) bool {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && kind == "application/json"
}

// answer asks Claude to go on with a dialogue about a project.
func (in *intake) answer(r *http.Request, projectID string, outside bool, turns []review.Turn, edited *review.Ticket) (review.Turn, model.Backlog, error) {
	if err := review.CheckTurns(turns, edited); err != nil {
		return review.Turn{}, model.Backlog{}, err
	}
	key := in.store.AnthropicKey()
	if key == "" {
		return review.Turn{}, model.Backlog{}, fmt.Errorf("No Anthropic key is set, so Claude cannot be asked. An administrator sets one under Administration: %w", model.ErrInvalid)
	}
	backlog, err := in.store.Backlog(projectID)
	if err != nil {
		return review.Turn{}, backlog, err
	}
	turn, err := review.Intake(r.Context(), key, review.IntakeAsk{
		Backlog: backlog, Docs: in.store.Docs(projectID), Outside: outside, Turns: turns, Edited: edited,
	}, claudeOptions...)
	if err != nil {
		return review.Turn{}, backlog, fmt.Errorf("Claude could not be asked: %w", err)
	}
	return turn, backlog, nil
}

// typeOf returns the type a project has for a kind of ticket, if it has one.
func (in *intake) typeOf(projectID, kind string) string {
	options, err := in.store.IssueOptions(projectID)
	if err != nil {
		return ""
	}
	for _, t := range options.Types {
		if strings.EqualFold(t, kind) {
			return t
		}
	}
	return ""
}

func (in *intake) routes(mux *http.ServeMux, login *Login, may func(http.ResponseWriter, *http.Request, ...string) bool) {
	store := in.store

	// Go on with the dialogue a requirement is taken in with. Like writing a
	// requirement, anyone who can see the project can.
	mux.HandleFunc("POST /api/projects/{project}/intake", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Turns  []review.Turn  `json:"turns"`
			Edited *review.Ticket `json:"edited"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		turn, backlog, err := in.answer(r, r.PathValue("project"), false, body.Turns, body.Edited)
		if err != nil {
			writeError(w, err)
			return
		}
		// The requirements Claude found that cover the same, to be shown.
		type known struct {
			ID     string `json:"id"`
			Ref    string `json:"ref"`
			Title  string `json:"title"`
			Status string `json:"status"`
		}
		found := []known{}
		for _, ref := range turn.Known {
			for _, e := range backlog.Entries {
				if e.Ref == ref {
					found = append(found, known{e.ID, e.Ref, e.Title, e.Status})
				}
			}
		}
		out := map[string]any{"turn": turn, "known": found}
		if turn.Ticket != nil {
			out["type"] = in.typeOf(r.PathValue("project"), turn.Ticket.Kind)
		}
		writeJSON(w, http.StatusOK, out)
	})

	// Open or close a project's widget, say which websites may show it, or
	// make a new key. Only an administrator: it lets people in from outside.
	mux.HandleFunc("PUT /api/projects/{project}/widget", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Open    bool     `json:"open"`
			Origins []string `json:"origins"`
			Renew   bool     `json:"renew"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		view, key, err := store.SetWidget(r.PathValue("project"), body.Open, body.Origins, body.Renew)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"project": view, "key": key})
	})

	// What the widget is answered with is for nobody to keep.
	private := func(w http.ResponseWriter) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}
	deny := func(w http.ResponseWriter) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "This is no longer open. Load the page again to go on."})
	}
	tooMuch := func(w http.ResponseWriter, what string) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": what})
	}

	// who is asked for a session for, as the other website's server names
	// them, and the language of the widget's own words: "en" or "da".
	type sessionFor struct {
		User struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"user"`
		Lang string `json:"lang"`
	}
	// begin hands out a session of a project's widget for one person.
	begin := func(w http.ResponseWriter, r *http.Request, access model.WidgetAccess, body sessionFor) {
		person := oneLine(body.User.ID, 120)
		if person != "" && !in.limits.allow("sessions "+access.Project+" "+person, widgetSessionsEach, time.Hour) {
			tooMuch(w, "Too many sessions have been asked for. Try again later.")
			return
		}
		if !in.limits.allow("sessions "+access.Project, widgetSessionsAnHour, time.Hour) {
			tooMuch(w, "Too many sessions have been asked for. Try again later.")
			return
		}
		until := time.Now().Add(widgetSessionLasts)
		session := in.sign(widgetSession{
			Project: access.Project, Print: access.Print, Until: until.Unix(),
			// The name and the address end up in issues, so they are kept to
			// what a name and an address are written with.
			User: person, Name: oneLine(notInNames.ReplaceAllString(body.User.Name, ""), 120), Contact: mail(body.User.Email),
		})
		lang := ""
		if body.Lang == "da" {
			lang = "&lang=da"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"session": session, "expires": until.UTC().Format(time.RFC3339), "project": access.Name,
			// The session rides after the #, which a browser sends to nobody.
			"url": in.base(login, r) + "/widget?project=" + url.QueryEscape(access.Project) + lang + "#" + session,
		})
	}
	readFor := func(w http.ResponseWriter, r *http.Request, body any) bool {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<12)
		if !isJSON(r) || json.NewDecoder(r.Body).Decode(body) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the request body is not valid JSON"})
			return false
		}
		return true
	}

	// The other website's server asks for a session for one of its users,
	// with the project's key. The session is what that user's browser gets.
	mux.HandleFunc("POST /api/widget/sessions", func(w http.ResponseWriter, r *http.Request) {
		private(w)
		key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		access, ok := store.WidgetByKey(key)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "The key is not the key of a widget that is on."})
			return
		}
		var body sessionFor
		if readFor(w, r, &body) {
			begin(w, r, access, body)
		}
	})

	// The portal: one website that works with every project, and names a
	// project by its repository. Its server holds the portal's key.
	portal := func(w http.ResponseWriter, r *http.Request) bool {
		private(w)
		key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !store.IsPortalKey(key) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "The key is not the portal's key."})
			return false
		}
		return true
	}
	noProject := func(w http.ResponseWriter) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "The repository is not a project here."})
	}

	// Whether a repository is a project here, and where the project is.
	mux.HandleFunc("GET /api/portal/project", func(w http.ResponseWriter, r *http.Request) {
		if !portal(w, r) {
			return
		}
		p, ok := store.ProjectOfRepo(r.URL.Query().Get("repo"))
		if !ok {
			noProject(w)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": p.ID, "name": p.Name, "repo": p.Repo, "url": in.base(login, r) + "/" + url.PathEscape(p.ID)})
	})

	// A session of a project's widget for one of the portal's users. The
	// project needs no widget of its own for it.
	mux.HandleFunc("POST /api/portal/sessions", func(w http.ResponseWriter, r *http.Request) {
		if !portal(w, r) {
			return
		}
		var body struct {
			Repo string `json:"repo"`
			sessionFor
		}
		if !readFor(w, r, &body) {
			return
		}
		p, ok := store.ProjectOfRepo(body.Repo)
		if !ok {
			noProject(w)
			return
		}
		access, ok := store.PortalWidgetOf(p.ID)
		if !ok {
			noProject(w)
			return
		}
		begin(w, r, access, body.sessionFor)
	})

	// An administrator gives a website the portal's key, makes a new one, or
	// takes it away. It lets people in from outside, to every project.
	mux.HandleFunc("PUT /api/settings/portal", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Origins []string `json:"origins"`
			Renew   bool     `json:"renew"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		view, key, err := store.SetPortal(body.Origins, body.Renew)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"portal": view, "key": key})
	})
	mux.HandleFunc("DELETE /api/settings/portal", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"portal": store.ClosePortal()})
	})

	// What the widget shows before anything is said.
	mux.HandleFunc("GET /api/widget/project", func(w http.ResponseWriter, r *http.Request) {
		private(w)
		s, access, ok := in.session(r)
		if !ok {
			deny(w)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": access.Name, "person": s.Name, "claude": store.AnthropicKey() != ""})
	})

	// who is what a session's asking and adding is counted under: the person
	// the other website named, or else the session itself.
	who := func(r *http.Request, s widgetSession) string {
		if s.User != "" {
			return s.Project + " " + s.User
		}
		sum := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		return s.Project + " " + hex.EncodeToString(sum[:8])
	}

	// Go on with the dialogue, for someone who came through the widget.
	mux.HandleFunc("POST /api/widget/ask", func(w http.ResponseWriter, r *http.Request) {
		private(w)
		s, _, ok := in.session(r)
		if !ok {
			deny(w)
			return
		}
		var body struct {
			Turns  []review.Turn  `json:"turns"`
			Edited *review.Ticket `json:"edited"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<17)
		if !isJSON(r) || json.NewDecoder(r.Body).Decode(&body) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the request body is not valid JSON"})
			return
		}
		if err := review.CheckTurns(body.Turns, body.Edited); err != nil {
			writeError(w, err)
			return
		}
		// What is given as Claude's earlier answers has to be just that.
		for _, t := range body.Turns {
			if t.Role == "claude" && !hmac.Equal([]byte(t.Sig), []byte(in.seal(who(r, s), t))) {
				writeError(w, fmt.Errorf("The dialogue cannot be read. Start over: %w", model.ErrInvalid))
				return
			}
		}
		if !in.limits.allow("asks a day "+who(r, s), widgetAsksEachADay, 24*time.Hour) {
			tooMuch(w, "That was a lot for one day. Go on tomorrow.")
			return
		}
		if !in.limits.allow("asks "+who(r, s), widgetAsksEach, widgetAsksEachPer) {
			tooMuch(w, "That was a lot in a short while. Wait a few minutes and go on.")
			return
		}
		if !in.limits.allow("asks "+s.Project, widgetAsksADay, 24*time.Hour) {
			tooMuch(w, "This has been used a lot today and is resting. Try again tomorrow.")
			return
		}
		turn, _, err := in.answer(r, s.Project, true, body.Turns, body.Edited)
		if err != nil {
			// Why Claude could not be asked is for the people of the project.
			log.Printf("%s: the widget could not ask Claude: %v", s.Project, err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "There was no answer just now. Try again in a little while."})
			return
		}
		// Which requirements it resembles is for the people of the project.
		turn.Known = nil
		turn.Sig = in.seal(who(r, s), turn)
		writeJSON(w, http.StatusOK, map[string]any{"turn": turn})
	})

	// Add the ticket to the backlog, as the person read it and left it.
	mux.HandleFunc("POST /api/widget/tickets", func(w http.ResponseWriter, r *http.Request) {
		private(w)
		s, _, ok := in.session(r)
		if !ok {
			deny(w)
			return
		}
		var body review.Ticket
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
		if !isJSON(r) || json.NewDecoder(r.Body).Decode(&body) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the request body is not valid JSON"})
			return
		}
		body.Title, body.Body = oneLine(body.Title, review.MaxTitle), strings.TrimSpace(body.Body)
		if body.Title == "" {
			writeError(w, fmt.Errorf("It needs a title: %w", model.ErrInvalid))
			return
		}
		if len(body.Body) > review.MaxTicketText {
			writeError(w, fmt.Errorf("The text is at most %d characters: %w", review.MaxTicketText, model.ErrInvalid))
			return
		}
		if !slices.Contains(review.TicketKinds, body.Kind) {
			writeError(w, fmt.Errorf("It is a bug, a feature, a change or a question: %w", model.ErrInvalid))
			return
		}
		if !in.limits.allow("tickets a day "+who(r, s), widgetTicketsEachDay, 24*time.Hour) {
			tooMuch(w, "You have added a lot today. Add the next tomorrow.")
			return
		}
		if !in.limits.allow("tickets "+who(r, s), widgetTicketsEach, widgetTicketsPer) {
			tooMuch(w, "You have added a lot in a short while. Wait a little and add the next.")
			return
		}
		if !in.limits.allow("tickets "+s.Project, widgetTicketsADay, 24*time.Hour) {
			tooMuch(w, "A lot has been added today. Try again tomorrow.")
			return
		}
		// The issue says who asked and that it came from outside, in its
		// first line: the server writes that, and nobody else can.
		from := "Asked for through the widget, by someone outside the project."
		switch {
		case s.Name != "" && s.Contact != "":
			from = "Asked for by " + s.Name + " (" + s.Contact + ") through the widget: someone outside the project."
		case s.Name+s.Contact != "":
			from = "Asked for by " + s.Name + s.Contact + " through the widget: someone outside the project."
		}
		view, err := store.CreateIssue(s.Project, model.NewIssue{
			Title: quiet(body.Title),
			Body:  strings.TrimSpace("> " + from + "\n\n" + quiet(body.Body)),
			Type:  in.typeOf(s.Project, body.Kind),
		})
		if err != nil {
			// Why GitHub would not is for the people of the project.
			log.Printf("%s: the widget could not write an issue: %v", s.Project, err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "It could not be added just now. Try again in a little while."})
			return
		}
		// The one that was written is the one with the highest number.
		ref, highest := "", 0
		for _, e := range view.Epics {
			for _, f := range e.Features {
				var n int
				if _, err := fmt.Sscanf(f.Ref, "#%d", &n); err == nil && n > highest {
					ref, highest = f.Ref, n
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"ref": ref})
	})
}

// base is the address people reach the server at.
func (in *intake) base(login *Login, r *http.Request) string {
	if login != nil {
		if base := strings.TrimRight(login.URL, "/"); base != "" {
			return base
		}
	}
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

// widgetPage serves the page another website shows in a frame. Only the
// websites the project names may frame it, and the page may fetch and run
// nothing but what this server gives it.
func (in *intake) widgetPage(files fs.FS, dev bool) http.HandlerFunc {
	render := func() []byte {
		page, _ := fs.ReadFile(files, "widget.html")
		sum := sha256.New()
		names := []string{"intake.js", "widget.js", "intake.css", "style.css"}
		for _, name := range names {
			data, _ := fs.ReadFile(files, name)
			sum.Write(data)
		}
		build := hex.EncodeToString(sum.Sum(nil))[:12]
		for _, name := range names {
			page = bytes.ReplaceAll(page, []byte(`"/`+name+`"`), []byte(`"/`+name+`?v=`+build+`"`))
		}
		return page
	}
	page := render()
	return func(w http.ResponseWriter, r *http.Request) {
		// The websites the project names, and the portal's.
		var origins []string
		if access, ok := in.store.WidgetOf(r.URL.Query().Get("project")); ok {
			origins = access.Origins
		}
		if access, ok := in.store.PortalWidgetOf(r.URL.Query().Get("project")); ok {
			for _, o := range access.Origins {
				if !slices.Contains(origins, o) {
					origins = append(origins, o)
				}
			}
		}
		ancestors := "'none'"
		if len(origins) > 0 {
			ancestors = strings.Join(origins, " ")
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors "+ancestors)
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/html; charset=utf-8")
		if dev {
			w.Write(render())
			return
		}
		w.Write(page)
	}
}

// newIntake makes what takes requirements in. Sessions of the widget are
// signed with a secret of their own: one that follows from the server's, so
// they hold across a restart, or one made now on a server nobody signs in to.
func newIntake(store *model.Store, login *Login) *intake {
	in := &intake{store: store}
	if login != nil && len(login.Secret) > 0 {
		mac := hmac.New(sha256.New, login.Secret)
		mac.Write([]byte("sessions of the widget"))
		in.secret = mac.Sum(nil)
	} else {
		in.secret = make([]byte, 32)
		rand.Read(in.secret)
	}
	return in
}
