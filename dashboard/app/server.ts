import "server-only";
import { cookies } from "next/headers";
export const origin = process.env.CONSOLE_ORIGIN || "http://localhost:3000";
export const cookie = "nexus_session";
export async function call(path: string, method = "GET", body?: string) {
  const token = (await cookies()).get(cookie)?.value;
  if (!token && path !== "auth/login")
    return Response.json(
      { error: { message: "Sign in again" } },
      { status: 401 },
    );
  return fetch(
    (process.env.ADMIN_API || "http://127.0.0.1:9091") + "/admin/v1/" + path,
    {
      method,
      body,
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(10000),
      headers: {
        Authorization: "Bearer " + (token || ""),
        Origin: origin,
        "X-Nexus-CSRF": "1",
        "Content-Type": "application/json",
      },
    },
  );
}
