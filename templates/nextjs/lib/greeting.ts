// The logic lives here, apart from the pages and the backend routes, so it
// can be tested on its own.

export function greeting(name: string | null): string {
  const who = name?.trim();
  return who ? `Hello, ${who}.` : "Hello.";
}
