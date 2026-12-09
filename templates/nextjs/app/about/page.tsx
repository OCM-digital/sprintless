import Link from "next/link";

// A second page, so there is a link to follow from the front page and back.
export default function About() {
  return (
    <main>
      <h1>About</h1>
      <p>This website was started from the Sprintless template for Next.js.</p>
      <p>
        <Link href="/">Back to the front page</Link>
      </p>
    </main>
  );
}
