// The admin's page: lists every note and takes one away when asked. The
// admin is under /admin, so the API is at ../api from here.
const notes = document.getElementById("notes");
const none = document.getElementById("none");

async function load() {
  const answer = await fetch("../api/notes");
  if (!answer.ok) return;
  const list = await answer.json();
  none.hidden = list.length > 0;
  notes.replaceChildren(
    ...list.map((note) => {
      const item = document.createElement("li");
      const remove = document.createElement("button");
      remove.textContent = "Remove";
      remove.setAttribute("aria-label", `Remove "${note.text}"`);
      remove.addEventListener("click", async () => {
        await fetch(`../api/notes/${note.id}`, { method: "DELETE" });
        await load();
      });
      item.append(note.text, remove);
      return item;
    }),
  );
}

await load();
