"use client";

import { useState } from "react";

// The front page asks the backend for a greeting, so one page shows that the
// website and its backend both work.
export default function Page() {
  const [name, setName] = useState("");
  const [message, setMessage] = useState("");

  async function greet() {
    const response = await fetch(`/api/greeting?name=${encodeURIComponent(name)}`);
    setMessage((await response.json()).message);
  }

  return (
    <main>
      <h1>Website</h1>
      <p>
        <label>
          Your name <input value={name} onChange={(e) => setName(e.target.value)} />
        </label>{" "}
        <button onClick={greet}>Greet me</button>
      </p>
      <p role="status">{message}</p>
    </main>
  );
}
