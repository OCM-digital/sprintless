// Taking a requirement in through a dialogue with Claude. The same dialogue
// is shown to the people of a project, on the Sprintless website, and to the
// users of another website, in the widget that website frames. It ends in a
// ticket the person reads, changes if they want, and adds themselves.
//
// It builds what it shows from text only and sets no styles of its own, so
// it runs under the strict rules the widget's page is served with.
(() => {
  const WORDS = {
    en: {
      hello: "What have you found, or what would you like to be different? Say it in your own words: a bug, a wish, a change, or just something you noticed.",
      helloNamed: (name) => `Hi ${name}. What have you found, or what would you like to be different? Say it in your own words: a bug, a wish, a change, or just something you noticed.`,
      placeholder: "Describe it here…",
      placeholderMore: "Answer, or say what to change…",
      send: "Send",
      thinking: "Claude is reading",
      ticket: "Ticket",
      kinds: { bug: "Bug", feature: "Feature", change: "Change", question: "Question" },
      title: "Title",
      text: "Description",
      type: "Type",
      none: "None",
      known: "Already in the backlog",
      done: "done",
      hint: "Read it through. Change it here, or tell Claude what to change.",
      add: "Add to the backlog",
      addOutside: "Send it",
      adding: "Adding…",
      added: (ref) => (ref ? `It is in the backlog as ${ref}.` : "It is in the backlog."),
      addedOutside: (ref) => (ref ? `Thank you. It has been sent on, as ${ref}.` : "Thank you. It has been sent on."),
      another: "Add another",
      close: "Close",
      you: "You",
      failed: "That did not go through.",
    },
    da: {
      hello: "Hvad har du fundet, eller hvad kunne du tænke dig var anderledes? Skriv det med dine egne ord: en fejl, et ønske, en ændring eller bare noget, du har lagt mærke til.",
      helloNamed: (name) => `Hej ${name}. Hvad har du fundet, eller hvad kunne du tænke dig var anderledes? Skriv det med dine egne ord: en fejl, et ønske, en ændring eller bare noget, du har lagt mærke til.`,
      placeholder: "Beskriv det her…",
      placeholderMore: "Svar, eller skriv hvad der skal ændres…",
      send: "Send",
      thinking: "Claude læser",
      ticket: "Sag",
      kinds: { bug: "Fejl", feature: "Ønske", change: "Ændring", question: "Spørgsmål" },
      title: "Titel",
      text: "Beskrivelse",
      type: "Type",
      none: "Ingen",
      known: "Findes allerede i backloggen",
      done: "færdig",
      hint: "Læs den igennem. Ret den her, eller skriv til Claude, hvad der skal ændres.",
      add: "Føj til backloggen",
      addOutside: "Send den",
      adding: "Sender…",
      added: (ref) => (ref ? `Den ligger i backloggen som ${ref}.` : "Den ligger i backloggen."),
      addedOutside: (ref) => (ref ? `Tak. Den er sendt videre som ${ref}.` : "Tak. Den er sendt videre."),
      another: "Opret en til",
      close: "Luk",
      you: "Dig",
      failed: "Det gik ikke igennem.",
    },
  };

  // el builds an element: el("div", {class: "x", onclick: fn}, child, …).
  function el(tag, attrs, ...children) {
    const node = document.createElement(tag);
    for (const [key, value] of Object.entries(attrs || {})) {
      if (value == null || value === false) continue;
      if (key.startsWith("on")) node.addEventListener(key.slice(2), value);
      else node.setAttribute(key, value === true ? "" : value);
    }
    for (const child of children.flat(Infinity)) {
      if (child == null || child === false) continue;
      node.append(child);
    }
    return node;
  }

  // sprintlessIntake returns the dialogue, ready to be put on a page.
  //
  //   ask(turns, edited)   asks Claude to go on; resolves to { turn, known, type }
  //   create(ticket)       adds the ticket; resolves to { ref }
  //   types                the types a ticket can be given, when it can be given one
  //   outside              the person is not of the project
  //   name                 what to call the person
  //   lang                 "en" or "da", for the words that are not Claude's
  //   onClose              when given, a way out is offered once it is added
  window.sprintlessIntake = function ({ ask, create, types = [], outside = false, name = "", lang = "en", onClose } = {}) {
    const t = WORDS[lang] || WORDS.en;
    let turns = []; // what has been said, as the server is told
    let ticket = null; // the ticket Claude last gave, as it gave it
    let card = null; // the ticket as it is shown, to be changed
    let busy = false;

    const log = el("div", { class: "intake-log", role: "log", "aria-live": "polite" });
    const input = el("textarea", { class: "intake-input", rows: "2", maxlength: "4000", placeholder: t.placeholder, "aria-label": t.placeholder });
    const send = el("button", { type: "submit", class: "intake-send" }, t.send);
    const form = el("form", { class: "intake-form" }, input, send);
    const root = el("div", { class: "intake" }, log, form);

    const bottom = () => (log.scrollTop = log.scrollHeight);
    const say = (who, text) => {
      const msg = el("div", { class: `intake-msg ${who}` }, el("span", { class: "intake-who" }, who === "claude" ? "Claude" : t.you), el("p", {}, text));
      log.append(msg);
      bottom();
      return msg;
    };
    const fail = (message) => {
      log.querySelector(".intake-error")?.remove();
      log.append(el("p", { class: "intake-error", role: "alert" }, message || t.failed));
      bottom();
    };

    // What the person has made of the ticket, when it is not as Claude gave it.
    const edited = () => {
      if (!card || !ticket) return null;
      const now = { title: card.title.value.trim(), body: card.body.value.trim(), kind: ticket.kind };
      return now.title === ticket.title && now.body === ticket.body ? null : now;
    };

    // A text field that is as tall as what is written in it.
    const fit = (area, least) => area.setAttribute("rows", String(Math.min(14, Math.max(least, area.value.split("\n").length + 1))));

    function showTicket(given, known, type) {
      card?.box.remove();
      ticket = given;
      const title = el("input", { class: "intake-title", value: given.title, maxlength: "200", "aria-label": t.title, autocomplete: "off" });
      const body = el("textarea", { class: "intake-body", maxlength: "8000", "aria-label": t.text }, given.body);
      body.addEventListener("input", () => fit(body, 6));
      fit(body, 6);
      const pick =
        types.length > 0 &&
        el("label", { class: "intake-type" }, el("span", {}, t.type), el("select", {}, el("option", { value: "" }, t.none), types.map((name) => el("option", { value: name, selected: name === type }, name))));
      const error = el("p", { class: "intake-error", role: "alert", hidden: true });
      const add = el("button", { type: "button", class: "intake-add" }, outside ? t.addOutside : t.add);
      add.addEventListener("click", async () => {
        if (!title.value.trim()) return title.focus();
        add.disabled = true;
        add.textContent = t.adding;
        error.hidden = true;
        try {
          const made = await create({ title: title.value.trim(), body: body.value.trim(), kind: given.kind, type: pick ? pick.querySelector("select").value : "" });
          showAdded(made?.ref);
        } catch (err) {
          error.textContent = err.message || t.failed;
          error.hidden = false;
          add.disabled = false;
          add.textContent = outside ? t.addOutside : t.add;
        }
      });
      const box = el(
        "section",
        { class: "intake-ticket", "aria-label": t.ticket },
        el("div", { class: "intake-ticket-head" }, el("span", { class: "intake-ticket-mark" }, t.ticket), el("span", { class: `intake-kind ${given.kind}` }, t.kinds[given.kind] || given.kind)),
        title,
        body,
        pick,
        known?.length > 0 &&
          el(
            "div",
            { class: "intake-known" },
            el("b", {}, t.known),
            el("ul", {}, known.map((k) => el("li", {}, el("span", { class: "intake-ref" }, k.ref), " ", k.title, k.status === "done" && el("span", { class: "intake-done" }, ` · ${t.done}`))))
          ),
        error,
        el("div", { class: "intake-ticket-foot" }, el("span", { class: "intake-hint" }, t.hint), add)
      );
      card = { box, title, body };
      log.append(box);
      input.setAttribute("placeholder", t.placeholderMore);
      bottom();
    }

    function showAdded(ref) {
      card?.box.remove();
      card = ticket = null;
      form.hidden = true;
      const again = el("button", { type: "button", class: "intake-again" }, t.another);
      again.addEventListener("click", start);
      log.append(
        el(
          "div",
          { class: "intake-added", role: "status" },
          el("p", {}, outside ? t.addedOutside(ref) : t.added(ref)),
          el("div", { class: "intake-added-buttons" }, again, onClose && el("button", { type: "button", class: "intake-close", onclick: onClose }, t.close))
        )
      );
      bottom();
    }

    function start() {
      turns = [];
      card = ticket = null;
      log.replaceChildren();
      form.hidden = false;
      input.value = "";
      input.setAttribute("placeholder", t.placeholder);
      say("claude", name ? t.helloNamed(name) : t.hello);
      input.focus();
    }

    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      const text = input.value.trim();
      if (!text || busy) return;
      busy = true;
      send.disabled = true;
      log.querySelector(".intake-error")?.remove();
      const mine = say("user", text);
      input.value = "";
      const wait = el("div", { class: "intake-msg claude waiting" }, el("span", { class: "intake-who" }, "Claude"), el("p", {}, t.thinking, el("span", { class: "intake-dots", "aria-hidden": "true" }, el("i"), el("i"), el("i"))));
      log.append(wait);
      bottom();
      const now = [...turns, { role: "user", text }];
      try {
        const got = await ask(now, edited());
        turns = [...now, got.turn];
        wait.remove();
        if (got.turn.text) say("claude", got.turn.text);
        if (got.turn.ticket) showTicket(got.turn.ticket, got.known, got.type);
      } catch (err) {
        // What was written goes back in the field, to be sent again.
        wait.remove();
        mine.remove();
        input.value = text;
        fail(err.message);
      }
      busy = false;
      send.disabled = false;
      input.focus();
    });
    // Enter sends; Shift and Enter is a new line.
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
        e.preventDefault();
        form.requestSubmit();
      }
    });

    start();
    return root;
  };
})();
