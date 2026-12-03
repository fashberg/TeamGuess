// Running server version (read at runtime) – clients compare it with their built-in version.
export const dynamic = "force-dynamic";

export function GET() {
  return Response.json({ build: process.env.BUILD_ID ?? "dev" }, { headers: { "Cache-Control": "no-store" } });
}
