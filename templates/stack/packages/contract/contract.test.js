import assert from "node:assert/strict";
import { test } from "node:test";
import { MAX_NOTE, Refused, countWords, newNote, note } from "./index.js";

test("a note is its words, without the space around them", () => {
  assert.deepEqual(newNote({ text: "  Buy milk \n" }), { text: "Buy milk" });
});

test("what is not a note is refused", () => {
  for (const sent of [null, "Buy milk", {}, { text: 5 }, { text: "   " }, { text: "a".repeat(MAX_NOTE + 1) }]) {
    assert.throws(() => newNote(sent), Refused);
  }
});

test("a note is answered with its time as text, and no words counted yet", () => {
  const answered = note({ id: "1", text: "Buy milk", words: null, created_at: new Date("2026-01-02T03:04:05Z") });
  assert.deepEqual(answered, { id: "1", text: "Buy milk", words: null, createdAt: "2026-01-02T03:04:05.000Z" });
});

test("words are counted whatever is between them", () => {
  assert.equal(countWords("Buy  milk\nand bread"), 4);
  assert.equal(countWords(""), 0);
});
