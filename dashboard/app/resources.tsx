import { useState, useMemo } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useReactTable, getCoreRowModel } from "@tanstack/react-table";
import { Plus, RefreshCw } from "lucide-react";
import {
  api,
  display,
  title,
  Row,
  List,
  useData,
  useFilters,
  useOptions,
} from "./data";
import { Modal, useSession } from "./console";
import { Editor, noun, Secret } from "./forms";
import { Monitor, Runtime, Status } from "./monitor";
const columns: Record<string, string> = {
  clients: "name id plan active keys created_at",
  routes: "method path_pattern name algorithm backends active permission",
  backends: "route url weight active share",
  plans: "name capacity refill_rate permissions clients",
  "api-keys":
    "name identifier client_id active created_at expires_at revoked_at",
  "audit-logs": "created_at action resource_type resource_id administrator_id",
};
const filters: Record<string, string> = {
  clients: "plan_id active",
  routes: "method active",
  backends: "route_id active",
  "api-keys": "client_id active",
  "audit-logs": "action resource_type administrator_id from to",
};
export function Notice({ error, retry }: { error: Error; retry: () => void }) {
  return (
    <p role="alert">
      {error.message} <button onClick={retry}>Retry</button>
    </p>
  );
}
type Props = { kind: string; id?: string; embedded?: boolean };
export function Resources({ kind, id, embedded }: Props) {
  const { params, set } = useFilters();
  const { admin } = useSession();
  const cache = useQueryClient();
  const [editor, open] = useState<{ kind: string; row?: Row }>(),
    [event, inspect] = useState<Row>(),
    [secret, reveal] = useState(""),
    [message, tell] = useState(""),
    [busy, pending] = useState(false);
  const audit = kind === "audit-logs",
    keys = kind === "api-keys",
    backends = kind === "backends";
  const relation = keys
    ? "clients"
    : backends
      ? "routes"
      : kind === "clients"
        ? "plans"
        : kind === "plans"
          ? "permissions"
          : "";
  const options = useOptions(relation);
  const parent = keys ? "client_id" : "route_id";
  const query = id
    ? new URLSearchParams({
        [parent]: id,
        size: "100",
        page: params.get("page") || "1",
      })
    : embedded
      ? new URLSearchParams({ size: "5" })
      : new URLSearchParams(params);
  const page = Number(query.get("page") || 1);
  const list = useData<List>(kind + "?" + query, audit ? 30000 : false);
  const fields = useMemo(() => columns[kind].split(" "), [kind]);
  const cols = useMemo(
    () => fields.map((accessorKey) => ({ accessorKey })),
    [fields],
  );
  const rows = useMemo(() => list.data?.items ?? [], [list.data]);
  const table = useReactTable({
    data: rows,
    columns: cols,
    getCoreRowModel: getCoreRowModel(),
  });
  function saved(key?: string) {
    open(undefined);
    reveal(key || "");
    tell(
      "Saved to PostgreSQL" +
        (["routes", "backends", "plans"].includes(kind)
          ? " · awaiting refresh"
          : ""),
    );
    for (const k of new Set([
      kind,
      "audit-logs",
      "overview",
      ...((
        {
          clients: ["plans"],
          "api-keys": ["clients"],
          plans: ["clients", "permissions"],
          routes: ["backends"],
          backends: ["routes"],
        } as Record<string, string[]>
      )[kind] || []),
    ]))
      cache.invalidateQueries({ queryKey: [k] });
  }
  async function act(row: Row, action: string) {
    if (
      !confirm(
        title(action) +
          " " +
          String(row.name || row.url) +
          "? " +
          (keys
            ? "The current key stops working immediately."
            : "This affects gateway configuration."),
      )
    )
      return;
    pending(true);
    try {
      const r = await api<{ key?: string } | null>(
        kind + "/" + row.id + (keys ? "/" + action : ""),
        keys ? "POST" : action === "delete" ? "DELETE" : "PATCH",
        {
          version: row.version,
          ...(action === "disable" || action === "enable"
            ? { active: !row.active }
            : {}),
        },
      );
      saved(r?.key);
    } catch (e) {
      tell((e as Error).message);
    } finally {
      pending(false);
    }
  }
  function cell(k: string, row: Row) {
    if (k === "active")
      return (
        <span className={row.active ? "good" : "muted"}>
          {row.active ? "● Active" : "○ Inactive"}
        </span>
      );
    if (k === "share") {
      if (row.algorithm !== "weighted_round_robin")
        return title(String(row.algorithm));
      const pct = row.active
        ? (100 * Number(row.weight)) / Number(row.total_weight)
        : 0;
      return (
        <span title="Configured weight share among enabled instances">
          <meter min={0} max={100} value={pct} /> {pct.toFixed(1)}%
        </span>
      );
    }
    if (k === "permissions" && Array.isArray(row[k]))
      return (
        (row[k] as number[])
          .map((n) => options.data?.find((o) => o.id === n)?.name || n)
          .join(", ") || "None"
      );
    if (k === "name" && ["clients", "routes"].includes(kind))
      return <a href={"/" + kind + "/" + row.id}>{row.name}</a>;
    return (
      <span
        className={
          [
            "url",
            "method",
            "path_pattern",
            "id",
            "identifier",
            "client_id",
          ].includes(k)
            ? "mono"
            : ""
        }
      >
        {display(row[k])}
      </span>
    );
  }
  return (
    <>
      {!embedded && ["routes", "backends", "plans"].includes(kind) && (
        <Status />
      )}
      <div className="bar tools">
        {embedded ? (
          <h2>{audit ? "Recent activity" : title(kind)}</h2>
        ) : (
          <>
            <input
              type="search"
              placeholder="Search…"
              aria-label="Search"
              defaultValue={params.get("q") || ""}
              onChange={(e) => set("q", e.target.value)}
            />
            {filters[kind]?.split(" ").map((k) => {
              const values =
                k === "active"
                  ? ["true", "false"]
                  : k === "method"
                    ? [
                        "GET",
                        "POST",
                        "PUT",
                        "PATCH",
                        "DELETE",
                        "HEAD",
                        "OPTIONS",
                      ]
                    : k.endsWith("_id") && !audit
                      ? options.data?.map((o) => String(o.id)) || []
                      : null;
              return values ? (
                <select
                  key={k}
                  aria-label={k}
                  value={params.get(k) || ""}
                  onChange={(e) => set(k, e.target.value)}
                >
                  <option value="">All · {title(k)}</option>
                  {values.map((v) => (
                    <option key={v} value={v}>
                      {k === "active"
                        ? v === "true"
                          ? "Active"
                          : "Inactive"
                        : options.data?.find((o) => String(o.id) === v)?.name ||
                          v}
                    </option>
                  ))}
                </select>
              ) : (
                <label key={k}>
                  {title(k)}
                  <input
                    type={["from", "to"].includes(k) ? "date" : "text"}
                    defaultValue={params.get(k) || ""}
                    onChange={(e) => set(k, e.target.value)}
                  />
                </label>
              );
            })}
          </>
        )}
        <button aria-label="Refresh list" onClick={() => list.refetch()}>
          <RefreshCw />
        </button>
        {admin && !audit && (
          <>
            {kind === "plans" && (
              <button onClick={() => open({ kind: "permissions" })}>
                Add permission
              </button>
            )}
            <button className="primary" onClick={() => open({ kind })}>
              <Plus />
              {keys ? "Generate key" : "Create " + noun(kind)}
            </button>
          </>
        )}
      </div>
      {message && (
        <p role="status">
          {message} <button onClick={() => location.reload()}>Reload</button>
        </p>
      )}
      {list.error ? (
        <Notice error={list.error} retry={list.refetch} />
      ) : list.isLoading ? (
        <p className="loading">Loading {kind}…</p>
      ) : !list.data?.items.length ? (
        <section>
          No matching {kind}.{" "}
          {page > 1 && (
            <button onClick={() => set("page", "1")}>First page</button>
          )}
        </section>
      ) : (
        <div className="table">
          <table>
            <thead>
              <tr>
                {fields.map((k) => (
                  <th key={k}>
                    {!embedded && ["id", "name"].includes(k) ? (
                      <button
                        onClick={() =>
                          set("sort", params.get("sort") === k ? "" : k)
                        }
                      >
                        {title(k)} ↕
                      </button>
                    ) : (
                      title(k)
                    )}
                  </th>
                ))}
                <th />
              </tr>
            </thead>
            <tbody>
              {table.getRowModel().rows.map(({ original: r }) => (
                <tr key={r.id}>
                  {fields.map((k) => (
                    <td key={k}>{cell(k, r)}</td>
                  ))}
                  <td>
                    {audit ? (
                      <button onClick={() => inspect(r)}>Inspect</button>
                    ) : (
                      admin &&
                      (keys ? (
                        r.active ? (
                          <div className="line">
                            {["rotate", "revoke"].map((a) => (
                              <button
                                disabled={busy}
                                key={a}
                                onClick={() => act(r, a)}
                              >
                                {title(a)}
                              </button>
                            ))}
                          </div>
                        ) : null
                      ) : (
                        <details>
                          <summary>Actions</summary>
                          <div className="line">
                            <button onClick={() => open({ kind, row: r })}>
                              Edit
                            </button>
                            {kind !== "plans" && (
                              <button
                                disabled={busy}
                                onClick={() =>
                                  act(r, r.active ? "disable" : "enable")
                                }
                              >
                                {r.active ? "Disable" : "Enable"}
                              </button>
                            )}
                            {kind !== "clients" && (
                              <button
                                disabled={busy}
                                onClick={() => act(r, "delete")}
                              >
                                Delete
                              </button>
                            )}
                          </div>
                        </details>
                      ))
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {(!embedded || (id && Number(list.data?.total) > 100)) && list.data && (
        <footer>
          {list.data.total} records
          <button
            disabled={page <= 1}
            onClick={() => set("page", String(page - 1))}
          >
            Previous
          </button>
          {page}
          <button
            disabled={page * (id ? 100 : 20) >= list.data.total}
            onClick={() => set("page", String(page + 1))}
          >
            Next
          </button>
        </footer>
      )}
      {editor && (
        <Editor
          {...editor}
          defaults={id ? { [parent]: id } : {}}
          saved={saved}
          close={() => open(undefined)}
        />
      )}
      {secret && <Secret value={secret} dismiss={() => reveal("")} />}
      {event && (
        <Modal
          label={
            event.action +
            " · " +
            event.resource_type +
            " / " +
            event.resource_id
          }
          close={() => inspect(undefined)}
        >
          <p>Request {event.request_id}</p>
          {["old", "new"].map((k) => (
            <div key={k}>
              <h3>{k === "old" ? "Before" : "After"}</h3>
              <pre>
                {event["sanitized_" + k + "_value"] == null
                  ? "No configuration snapshot"
                  : JSON.stringify(event["sanitized_" + k + "_value"], null, 2)}
              </pre>
            </div>
          ))}
        </Modal>
      )}
      {backends && !embedded && <Runtime />}
    </>
  );
}
export function Details({ kind, id }: { kind: string; id: string }) {
  const item = useData<Row>(kind + "/" + id);
  const [edit, set] = useState("");
  const cache = useQueryClient();
  const { admin } = useSession();
  const row = item.data;
  if (item.error) return <Notice error={item.error} retry={item.refetch} />;
  if (!row) return <p>Loading…</p>;
  const route = kind === "routes";
  return (
    <>
      {route && <Status />}
      <section>
        <div className="bar">
          <h2>{row.name}</h2>
          {admin && <button onClick={() => set(kind)}>Edit</button>}
        </div>
        <dl>
          {Object.entries(row).map(([k, v]) => (
            <div key={k}>
              <dt>{title(k)}</dt>
              <dd>{display(v)}</dd>
            </div>
          ))}
        </dl>
      </section>
      {route && admin && (
        <button onClick={() => set("resilience")}>Edit resilience</button>
      )}
      {edit && (
        <Editor
          kind={edit}
          row={row}
          close={() => set("")}
          saved={() => {
            set("");
            cache.invalidateQueries({ queryKey: [kind] });
            cache.invalidateQueries({ queryKey: ["overview"] });
            cache.invalidateQueries({ queryKey: ["audit-logs"] });
          }}
        />
      )}
      <Resources embedded id={id} kind={route ? "backends" : "api-keys"} />
      {route ? (
        <Monitor route={String(row.name)} />
      ) : (
        <a href={"/audit-logs?resource_type=clients&resource_id=" + id}>
          Client activity →
        </a>
      )}
    </>
  );
}
export function Resilience() {
  const routes = useOptions("routes"),
    { params, set } = useFilters();
  const route =
    routes.data?.find((r) => String(r.id) === params.get("route_id")) ||
    routes.data?.[0];
  return (
    <>
      {routes.error && <Notice error={routes.error} retry={routes.refetch} />}
      <label>
        Route
        <select
          value={String(route?.id || "")}
          onChange={(e) => set("route_id", e.target.value)}
        >
          {routes.data?.map((r) => (
            <option value={r.id} key={r.id}>
              {r.name}
            </option>
          ))}
        </select>
      </label>
      {route ? (
        <Details key={route.id} kind="routes" id={String(route.id)} />
      ) : (
        <p>{routes.isLoading ? "Loading…" : "No routes"}</p>
      )}
    </>
  );
}
