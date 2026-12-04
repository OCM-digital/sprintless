import { greeting } from "../../../lib/greeting.ts";

// An example of a backend route: /api/greeting?name=Anna
export function GET(request: Request) {
  const name = new URL(request.url).searchParams.get("name");
  return Response.json({ message: greeting(name) });
}
