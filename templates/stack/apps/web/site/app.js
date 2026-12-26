// The front page: adds a note and lists the ones there are. Everything is
// asked of the API at api/ beside this page, so the page works wherever the
// project is served.
const notes = document.getElementById("notes");
const form = document.getElementById("add");
const problem = document.getElementById("problem");

function show(list) {
  notes.replaceChildren(
    ...list.map((note) => {
      const item = document.createElement("li");
      const count = document.createElement("span");
      // The worker counts the words a moment after the note is added.
      count.textContent = note.words === null ? "counting…" : note.words === 1 ? "1 word" : `${note.words} words`;
      item.append(note.text, count);
      return item;
    }),
  );
}

async function load() {
  const answer = await fetch("api/notes");
  if (answer.ok) show(await answer.json());
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  const answer = await fetch("api/notes", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text: form.text.value }),
  });
  problem.hidden = answer.ok;
  if (answer.ok) form.reset();
  else problem.textContent = (await answer.json()).error;
  await load();
});

await load();
// Again every second, so the worker's count shows by itself.
setInterval(load, 1000);
