// The contract: every shape that goes between the API and those who call
// it is written here, and nowhere else. The API reads what it is sent with
// these and answers with these; the app and the admin show what they get.
// When a shape is wrong or missing, this is the file to change.

// How long a note may be.
export const MAX_NOTE = 280;

// What is wrong with something that was sent. The API answers it as a 400.
export class Refused extends Error {}

// newNote reads what is sent to add a note: { text }.
export function newNote(sent) {
  if (typeof sent !== "object" || sent === null || typeof sent.text !== "string") {
    throw new Refused("A note is sent as { text }.");
  }
  const text = sent.text.trim();
  if (text === "") throw new Refused("A note needs some words.");
  if (text.length > MAX_NOTE) throw new Refused(`A note is at most ${MAX_NOTE} characters.`);
  return { text };
}

// note is a note as the API answers it, made from its row in the database.
// words is null until the worker has counted them.
export function note(row) {
  return { id: row.id, text: row.text, words: row.words, createdAt: new Date(row.created_at).toISOString() };
}

// countWords is the worker's part: how many words a text has.
export function countWords(text) {
  return text.split(/\s+/).filter(Boolean).length;
}
