// The backend answers here. Sprintless and Coolify ask this to see that the
// website is up after a deploy.
export function GET() {
  return Response.json({ status: "ok" });
}
