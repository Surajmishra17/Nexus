import { useState } from "react";
import {
  LineChart,
  Line,
  XAxis,
  YAxis,
  Tooltip,
  CartesianGrid,
  ResponsiveContainer,
} from "recharts";
import { RefreshCw, ArrowUpRight } from "lucide-react";
import { useData, useFilters, useOptions } from "./data";
import { useSession } from "./console";
import { Resources, Notice } from "./resources";
type Sample = [number, string];
type Series = {
  metric: Record<string, string>;
  value?: Sample;
  values?: Sample[];
};
type Metrics = Record<string, Series[]>;
type Summary = { clients: number; saved: number | null };
const fmt = (n: number) =>
  Number.isFinite(n)
    ? n.toLocaleString(undefined, { maximumFractionDigits: 2 })
    : "—";
function number(s?: Series) {
  return Number(s?.value?.[1] ?? s?.values?.at(-1)?.[1]);
}
function state(m?: Metrics, s?: Summary) {
  if (!m?.["Gateway up"]?.length || !s) return "Runtime unavailable";
  if (m["Gateway up"].some((x) => !number(x))) return "Gateway target down";
  if (m["Refresh failed"]?.some((x) => number(x)))
    return "Refresh failed · previous snapshot retained";
  if (
    !m["Last refresh"]?.length ||
    m["Last refresh"].some((x) => !(number(x) > 0)) ||
    m["Last refresh"].length !== m["Gateway up"].length ||
    m["Refresh failed"]?.length !== m["Gateway up"].length ||
    !m["Applied revision"]?.length ||
    m["Applied revision"].length !== m["Gateway up"].length
  )
    return "Refresh status unavailable";
  return m["Applied revision"].some((x) => number(x) < Number(s.saved))
    ? "Saved · pending refresh"
    : "Applied on observed gateways";
}
export function Status() {
  const m = useData<Metrics>("metrics/overview?range=1h", 10000),
    s = useData<Summary>("overview", 10000);
  return (
    <p className="status">
      Configuration　·　{state(m.isError ? undefined : m.data, s.data)}
    </p>
  );
}
function Chart({
  data,
  names,
  label,
}: {
  data: Metrics;
  names: string[];
  label: string;
}) {
  const points = new Map<number, Record<string, number>>();
  for (const n of names)
    for (const [t, v] of data[n]?.[0]?.values || []) {
      if (Number.isFinite(+v)) points.set(t, { ...points.get(t), t, [n]: +v });
    }
  const rows = Array.from(points.values()).sort((a, b) => a.t - b.t);
  return (
    <section>
      <h2>{label}</h2>
      <p>{names.join("　 /　 ")}</p>
      <div className="chart">
        {rows.length ? (
          <ResponsiveContainer
            width="100%"
            height={200}
            minWidth={0}
            initialDimension={{ width: 300, height: 200 }}
          >
            <LineChart data={rows}>
              <CartesianGrid vertical={false} stroke="var(--border)" />
              <XAxis
                dataKey="t"
                tickFormatter={(t) =>
                  new Date(t * 1000).toLocaleTimeString([], {
                    hour: "2-digit",
                    minute: "2-digit",
                  })
                }
                minTickGap={40}
              />
              <YAxis width={44} tickFormatter={fmt} />
              <Tooltip
                labelFormatter={(t) =>
                  new Date(Number(t) * 1000).toLocaleString()
                }
                contentStyle={{
                  background: "var(--panel)",
                  borderColor: "var(--border)",
                }}
              />
              {names.map((n, i) => (
                <Line
                  key={n}
                  dataKey={n}
                  stroke={["var(--accent)", "#a78bfa", "#e79839"][i]}
                  dot={rows.length === 1}
                  isAnimationActive={false}
                  strokeWidth={2}
                />
              ))}
            </LineChart>
          </ResponsiveContainer>
        ) : (
          <p>No samples in this window</p>
        )}
      </div>
    </section>
  );
}
function Breakdown({ m, name }: { m: Metrics; name: string }) {
  return (
    <section>
      <h2>{name}</h2>
      {!m[name]?.length ? (
        <p>Unavailable</p>
      ) : (
        m[name].map((s, i) => (
          <div className="metric" key={i}>
            <span>
              {s.metric.status ||
                s.metric.route ||
                [s.metric.backend, s.metric.instance]
                  .filter(Boolean)
                  .join(" · ") ||
                "Total"}
            </span>
            <code>
              {name === "Last refresh"
                ? number(s)>0 ? new Date(number(s) * 1000).toLocaleString() : "Unavailable"
                : fmt(number(s))}
            </code>
          </div>
        ))
      )}
    </section>
  );
}
function Health({ m }: { m: Metrics }) {
  return (
    <>
      <h2>Observed backends</h2>
      {!m.Healthy?.length ? (
        <section>Backend samples unavailable</section>
      ) : (
        <div className="table">
          <table>
            <thead>
              <tr>
                {[
                  "Route",
                  "Backend",
                  "Gateway",
                  "Health",
                  "Circuit",
                  "Active",
                  "Bulkhead %",
                  "Attempts",
                  "Upstream p95 ms",
                ].map((k) => (
                  <th key={k}>{k}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {m.Healthy.map((s, i) => {
                const { backend, route, instance } = s.metric;
                const get = (k: string) =>
                  number(
                    m[k]?.find(
                      (x) =>
                        x.metric.backend === backend &&
                        (!x.metric.route || x.metric.route === route) &&
                        (!x.metric.instance || x.metric.instance === instance),
                    ),
                  );
                return (
                  <tr key={i}>
                    <td>{route}</td>
                    <td>{backend}</td>
                    <td>{instance}</td>
                    <td className={number(s) ? "good" : ""}>
                      {number(s) ? "Healthy" : "Unhealthy"}
                    </td>
                    <td>
                      {["Closed", "Open", "Half open"][get("Circuit")] || "—"}
                    </td>
                    {[
                      "In flight",
                      "Bulkhead %",
                      "Attempts",
                      "Upstream p95 ms",
                    ].map((k) => (
                      <td key={k}>{fmt(get(k))}</td>
                    ))}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <p>
        Attempts and latency aggregate gateway instances per route and backend.
        Health and concurrency reflect each instance.
      </p>
    </>
  );
}
export function Runtime() {
  const q = useData<Metrics>("metrics/overview?range=1h", 10000);
  return <Health m={q.isError ? {} : q.data || {}} />;
}
export function Monitor({ full, route }: { full?: boolean; route?: string }) {
  const { refresh, grafana } = useSession();
  const { params, set } = useFilters(),
    [live, toggle] = useState(true);
  const routes = useOptions(full ? "routes" : ""),
    backends = useOptions(full ? "backends" : "");
  const range = params.get("range") || "1h",
    p = new URLSearchParams({ range });
  if (route || (full && params.get("route")))
    p.set("route", route || params.get("route")!);
  if (full && params.get("backend")) p.set("backend", params.get("backend")!);
  const interval = live ? (full ? refresh : 10) * 1000 : false;
  const q = useData<Metrics>("metrics/overview?" + p, interval),
    summary = useData<Summary>("overview", interval);
  const m: Metrics = q.isError ? {} : q.data || {};
  const count = (k: string) =>
    m[k]?.length ? m[k].filter((x) => number(x) === 1).length : NaN;
  const stats: Record<string, number> = {
    Requests: number(m.Requests?.[0]),
    RPS: number(m.RPS?.[0]),
    "P95 ms": number(m["P95 ms"]?.[0]),
    "5xx %": number(m["5xx %"]?.[0]),
    "Active clients": summary.data?.clients ?? NaN,
    "Healthy targets": count("Healthy"),
    "Open circuits": count("Circuit"),
    Limited: number(m.Limited?.[0]),
  };
  return (
    <>
      <div className="bar tools">
        <span className="status">{state(m, summary.data)}</span>
        {full && (
          <>
            <select
              aria-label="Route"
              value={params.get("route") || ""}
              onChange={(e) => set("route", e.target.value)}
            >
              <option value="">All routes</option>
              {routes.data?.map((r) => (
                <option key={r.id}>{r.name}</option>
              ))}
            </select>
            <select
              aria-label="Backend"
              value={params.get("backend") || ""}
              onChange={(e) => set("backend", e.target.value)}
            >
              <option value="">All backends</option>
              {Array.from(
                new Set(
                  backends.data?.map((b) => {
                    const u = new URL(String(b.url));
                    return (
                      u.protocol.slice(0, -1) +
                      "-" +
                      (u.hostname === "localhost"
                        ? "local"
                        : u.hostname === "127.0.0.1"
                          ? "v4"
                          : "v6") +
                      "-" +
                      u.port
                    );
                  }),
                ),
              ).map((b) => (
                <option key={b}>{b}</option>
              ))}
            </select>
          </>
        )}
        <select
          aria-label="Time range"
          value={range}
          onChange={(e) => set("range", e.target.value)}
        >
          {["15m", "1h", "6h", "24h", "7d"].map((v) => (
            <option key={v}>{v}</option>
          ))}
        </select>
        <button aria-pressed={live} onClick={() => toggle(!live)}>
          {live ? "Live" : "Paused"}
        </button>
        <button
          aria-label="Refresh metrics"
          onClick={() => {
            q.refetch();
            summary.refetch();
          }}
        >
          <RefreshCw />
        </button>
        <a href={full ? grafana : "/monitoring"}>
          {full ? "Grafana" : "Monitoring"} <ArrowUpRight />
        </a>
      </div>
      {q.dataUpdatedAt > 0 && (
        <p>
          Last sample query {new Date(q.dataUpdatedAt).toLocaleTimeString()}
        </p>
      )}
      {q.error && <Notice error={q.error} retry={q.refetch} />}
      {summary.error && (
        <Notice error={summary.error} retry={summary.refetch} />
      )}
      {q.isLoading && <p className="loading">Reading Prometheus…</p>}
      <div className="stats">
        {Object.entries(stats).map(([k, v]) => (
          <div key={k}>
            <small>{k}</small>
            <strong>{fmt(v)}</strong>
          </div>
        ))}
      </div>
      <div className="grid2">
        <Chart data={m} names={["RPS"]} label="Gateway traffic" />
        <Chart
          data={m}
          names={["P50 ms", "P95 ms", "P99 ms"]}
          label="Request latency"
        />
        <Breakdown m={m} name="Status" />
        <Breakdown m={m} name="By route" />
      </div>
      <Health m={m} />
      {full
        ? Object.entries({
            Reliability: ["Retries", "Recovered", "Timeouts"],
            Security: ["Authentication failures", "Denied", "Limited"],
            Infrastructure: [
              "Pool %",
              "Redis p95 ms",
              "Goroutines",
              "Heap MiB",
              "Last refresh",
              "Gateway up",
            ],
          }).map(([group, keys]) => (
            <div key={group}>
              <h2>{group}</h2>
              <div className="grid2">
                {keys.map((k) => (
                  <Breakdown key={k} name={k} m={m} />
                ))}
              </div>
            </div>
          ))
        : !route && <Resources embedded kind="audit-logs" />}
    </>
  );
}
