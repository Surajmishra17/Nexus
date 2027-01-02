import Link from "next/link";
import { redirect, notFound } from "next/navigation";
import { call } from "../server";
import Console from "../console";
import { Suspense } from "react";
export default async function Page({
  params,
}: {
  params: Promise<{ page?: string[] }>;
}) {
  const [page = "overview", id, ...more] = (await params).page || [];
  if (
    ![
      "overview",
      "login",
      "clients",
      "plans",
      "routes",
      "api-keys",
      "backends",
      "settings",
      "resilience",
      "audit-logs",
      "monitoring",
    ].includes(page) ||
    more.length ||
    (id && (!["clients", "routes"].includes(page) || !/^[\w-]+$/.test(id)))
  )
    notFound();
  const res = await call("auth/me").catch(() => null);
  if (res?.status === 401 && page !== "login") redirect("/login");
  if (res?.ok && page === "login") redirect("/");
  if (!res?.ok && res?.status !== 401)
    return (
      <main>
        Management API unavailable. <Link href="/">Retry</Link>
      </main>
    );
  return (
    <Suspense fallback="Connecting…">
      <Console
        page={page}
        id={id}
        user={res.ok ? (await res.json()).data : null}
        environment={process.env.CONSOLE_ENV || "Local"}
        grafana={
          process.env.GRAFANA_URL || "http://127.0.0.1:3001/d/nexus-overview"
        }
      />
    </Suspense>
  );
}
