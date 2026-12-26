// The widget: the dialogue with Claude, on a page another website shows in a
// frame. That website's server asked Sprintless for a session for the person
// looking at it, and put the session after the # of this page's address.
(() => {
  const session = location.hash.slice(1);
  const lang = new URLSearchParams(location.search).get("lang") === "da" ? "da" : "en";
  document.documentElement.lang = lang;
  // The session is taken out of the address, so it is not left lying there.
  history.replaceState(null, "", location.pathname + location.search);

  const NOTES = {
    en: { closed: "This is not open right now. Load the page again to go on.", noClaude: "This is not open right now." },
    da: { closed: "Den er ikke åben lige nu. Indlæs siden igen for at fortsætte.", noClaude: "Den er ikke åben lige nu." },
  };
  const note = (text) => {
    const p = document.createElement("p");
    p.className = "widget-note";
    p.textContent = text;
    document.body.replaceChildren(p);
  };
  // The page around the frame is told what happens here, so it can ask for a
  // new session or show that something was added. It is told nothing more.
  const tell = (type, more) => {
    if (window.parent !== window) window.parent.postMessage({ type: `sprintless:${type}`, ...more }, "*");
  };

  async function call(method, path, body) {
    const res = await fetch(path, {
      method,
      headers: { Authorization: `Bearer ${session}`, ...(body ? { "Content-Type": "application/json" } : {}) },
      body: body ? JSON.stringify(body) : undefined,
      cache: "no-store",
      credentials: "omit",
      referrerPolicy: "no-referrer",
    });
    const data = await res.json().catch(() => ({}));
    if (res.status === 401) {
      tell("expired");
      note(NOTES[lang].closed);
    }
    if (!res.ok) throw new Error(data.error || `The server answered ${res.status}`);
    return data;
  }

  (async () => {
    if (!session) return note(NOTES[lang].closed);
    let project;
    try {
      project = await call("GET", "/api/widget/project");
    } catch {
      return note(NOTES[lang].closed);
    }
    if (!project.claude) return note(NOTES[lang].noClaude);
    document.body.append(
      window.sprintlessIntake({
        outside: true,
        lang,
        name: (project.person || "").split(" ")[0],
        ask: (turns, edited) => call("POST", "/api/widget/ask", { turns, edited }),
        create: async (ticket) => {
          const made = await call("POST", "/api/widget/tickets", { title: ticket.title, body: ticket.body, kind: ticket.kind });
          tell("created", { ref: made.ref });
          return made;
        },
      })
    );
    tell("ready");
  })();
})();
