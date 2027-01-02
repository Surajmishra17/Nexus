import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "next/navigation";
export type Row = Record<
  string,
  string | number | boolean | null | number[] | string[]
> & { id: string | number };
export type List = { items: Row[]; total: number };
export class Failure extends Error {
  constructor(
    message: string,
    public code: string,
  ) {
    super(message);
  }
}
export async function api<T>(
  path: string,
  method = "GET",
  body?: unknown,
): Promise<T> {
  const res = await fetch("/api/" + path, {
    method,
    cache: "no-store",
    headers: { "X-Nexus-CSRF": "1", "Content-Type": "application/json" },
    body: JSON.stringify(body),
  }).catch(() => {
    throw new Error("Connection lost. Check activity before retrying.");
  });
  if (res.status === 401 && path !== "auth/login") location.replace("/login");
  const json = await res.json();
  if (!res.ok) throw new Failure(json.error.message, json.error.code);
  return json.data;
}
export function useData<T>(path: string, interval: number | false = false) {
  return useQuery({
    queryKey: [path.split(/[/?]/)[0], path],
    queryFn: () => api<T>(path),
    refetchInterval: interval,
    enabled: !!path,
    staleTime: 5000,
    retry: false,
  });
}
export function useFilters() {
  const params = useSearchParams();
  function set(key: string, value: string) {
    const p = new URLSearchParams(location.search);
    if (key !== "page") p.delete("page");
    if (value) p.set(key, value);
    else p.delete(key);
    history.replaceState(null, "", "?" + p);
  }
  return { params, set };
}
export const title = (s: string) =>
  s
    .replaceAll(/[-_]/g, " ")
    .replace(/\b\w/g, (c) => c.toUpperCase())
    .replace("Api ", "API ")
    .replace(/\bId\b/g, "ID")
    .replace("Url", "URL")
    .replace(" Ms", " (ms)");
export const display = (v: unknown) =>
  v == null
    ? "—"
    : Array.isArray(v)
      ? v.join(", ") || "None"
      : typeof v === "string" && /^\d{4}-\d\d-\d\dT/.test(v)
        ? new Date(v).toLocaleString()
        : String(v);
export function useOptions(kind: string) {
  return useQuery({
    queryKey: [kind, "options"],
    enabled: !!kind,
    staleTime: 60000,
    queryFn: async () => {
      const rows: Row[] = [];
      for (let page = 1; ; page++) {
        const r = await api<List>(kind + "?size=100&page=" + page);
        rows.push(...r.items);
        if (rows.length >= r.total || !r.items.length) return rows;
      }
    },
  });
}
