import { NextRequest, NextResponse } from "next/server";
import { call, origin, cookie } from "../../server";
const paths: Record<string, RegExp> = {
  GET: /^(auth\/me|overview|metrics\/overview|(?:clients|routes|backends|plans|permissions|api-keys|audit-logs)(?:\/[a-zA-Z0-9_-]+)?)$/,
  POST: /^(auth\/(login|logout|change-password)|clients|routes|backends|plans|permissions|api-keys(?:\/\d+\/(rotate|revoke))?)$/,
  PATCH: /^(clients\/[\w-]+|(?:routes|backends|plans)\/\d+)$/,
  DELETE: /^(routes|backends|plans)\/\d+$/,
};
async function handle(
  req: NextRequest,
  { params }: { params: Promise<{ path: string[] }> },
) {
  const path = (await params).path.join("/"),
    method = req.method;
  const fail = (status: number, message: string) =>
    NextResponse.json(
      { error: { message } },
      { status, headers: { "Cache-Control": "no-store" } },
    );
  if (!paths[method]?.test(path)) return fail(404, "Unknown operation");
  let body;
  if (method !== "GET") {
    if (
      req.headers.get("origin") !== origin ||
      req.headers.get("x-nexus-csrf") !== "1" ||
      req.headers.get("content-type") !== "application/json"
    )
      return fail(403, "Check console origin");
    const reader = req.body?.getReader(),
      decoder = new TextDecoder();
    body = "";
    let bytes = 0;
    if (reader)
      while (true) {
        const chunk = await reader.read();
        if (chunk.done) break;
        bytes += chunk.value.length;
        if (bytes > 32768) {
          await reader.cancel();
          return fail(413, "Request too large");
        }
        body += decoder.decode(chunk.value, { stream: true });
      }
    body += decoder.decode();
  }
  try {
    const res = await call(
      path + (method === "GET" ? req.nextUrl.search : ""),
      method,
      body,
    );
    const payload = await res.json();
    const login = path === "auth/login";
    const out = NextResponse.json(login && res.ok ? { data: true } : payload, {
      status: res.status,
      headers: { "Cache-Control": "no-store" },
    });
    if (login && res.ok)
      out.cookies.set(cookie, payload.data.token, {
        httpOnly: true,
        sameSite: "strict",
        secure: process.env.NODE_ENV === "production",
        path: "/",
        maxAge: 28800,
      });
    else if (
      res.status === 401 ||
      (res.ok && ["auth/logout", "auth/change-password"].includes(path))
    )
      out.cookies.delete(cookie);
    return out;
  } catch {
    return fail(503, "Management API unavailable");
  }
}
export { handle as GET, handle as POST, handle as PATCH, handle as DELETE };
