import { Fragment, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { z } from "zod";
import { api, Failure, title, Row, useOptions } from "./data";
import { Modal } from "./console";
const hints: Record<string, string> = {
  max_retries: "Additional attempts for eligible requests",
  retry_base_delay_ms: "Initial backoff",
  retry_max_delay_ms: "Upper backoff bound",
  attempt_timeout_ms: "Time allowed for one attempt",
  total_timeout_ms: "Entire request including retries",
  failure_threshold: "Failures before opening the circuit",
  success_threshold: "Successful probes needed for recovery",
  open_timeout_ms: "Wait before probing again",
  max_concurrent_requests: "In-flight limit per backend",
  path_pattern: "Example /api/users/{id}",
  strip_prefix: "Remove this prefix before proxying",
  url: "Loopback HTTP(S) origin with approved port",
  capacity: "Maximum tokens per client bucket",
  refill_rate: "Tokens restored per second",
};
const definitions: Record<string, string> = {
  clients: "name plan_id active",
  plans: "name capacity refill_rate permissions",
  permissions: "name",
  routes:
    "name method path_pattern strip_prefix permission_id algorithm active",
  backends: "route_id url weight active",
  "api-keys": "name client_id expires_at",
  resilience: Object.keys(hints).slice(0, 9).join(" "),
};
const choices: Record<string, string[]> = {
  method: ["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"],
  algorithm: ["round_robin", "weighted_round_robin", "direct"],
};
export const noun = (kind: string) =>
  kind === "resilience" ? "resilience policy" : title(kind.slice(0, -1));
export function Editor({
  kind,
  row,
  defaults = {},
  close,
  saved,
}: {
  kind: string;
  row?: Row;
  defaults?: Record<string, string>;
  close: () => void;
  saved: (key?: string) => void;
}) {
  const fields = definitions[kind].split(" ");
  const policy = kind === "resilience";
  const source = policy ? "routes" : kind;
  const foreign = fields.find((k) => k.endsWith("_id"));
  const options = useOptions(
    foreign
      ? foreign.slice(0, -3) + "s"
      : kind === "plans"
        ? "permissions"
        : "",
  );
  const {
    control,
    register,
    handleSubmit,
    reset,
    formState: { isDirty, isSubmitting },
  } = useForm<Record<string, unknown>>({
    defaultValues: Object.fromEntries(
      fields.map((k) => [
        k,
        row?.[k] ??
          defaults[k] ??
          choices[k]?.[0] ??
          (k === "active"
            ? true
            : k === "weight"
              ? 1
              : k === "permissions"
                ? []
                : ""),
      ]),
    ),
  });
  const [weight, routeId, active] = useWatch({
    control,
    name: ["weight", "route_id", "active"],
  });
  const total =
    Number(row?.total_weight) -
    (row?.active ? Number(row.weight) : 0) +
    Number(weight);
  const share = active && total > 0 ? (100 * Number(weight)) / total : 0;
  const [error, set] = useState<Error>();
  const submit = handleSubmit(async (values) => {
    try {
      const body: Record<string, unknown> = { version: row?.version };
      for (const k of fields) {
        const value = values[k];
        if (k === "permissions") {
          body[k] = (Array.isArray(value) ? value : [value])
            .filter(Boolean)
            .map(Number);
        } else if (k === "expires_at")
          body[k] = value ? new Date(String(value)).toISOString() : null;
        else if (k === "active") body[k] = value;
        else if (
          [
            "name",
            "path_pattern",
            "strip_prefix",
            "method",
            "algorithm",
            "url",
            "client_id",
          ].includes(k)
        ) {
          const s = String(value ?? "").trim();
          if (
            !z
              .string()
              .min(k === "strip_prefix" ? 0 : 1)
              .max(256)
              .safeParse(s).success ||
            (k === "path_pattern" && !s.startsWith("/")) ||
            (k === "name" && kind === "routes" && !/^[\w-]+$/.test(s))
          )
            throw Error("Check " + title(k));
          body[k] = s;
        } else {
          const n = Number(value);
          if (
            value === "" ||
            !z
              .number()
              .min(k === "max_retries" ? 0 : k === "refill_rate" ? 0.000001 : 1)
              .safeParse(n) ||
            (k !== "refill_rate" && !Number.isInteger(n))
          )
            throw Error("Check " + title(k));
          body[k] = n;
        }
      }
      if (
        policy &&
        (Number(body.retry_base_delay_ms) > Number(body.retry_max_delay_ms) ||
          Number(body.attempt_timeout_ms) > Number(body.total_timeout_ms))
      )
        throw Error(
          "Initial delay and attempt timeout must fit their respective budgets.",
        );
      if (
        row &&
        !confirm(
          "Save changes to " + noun(kind) + "? This can affect live traffic.",
        )
      )
        return;
      const result = await api<{ key?: string }>(
        source + (row ? "/" + row.id : ""),
        row ? "PATCH" : "POST",
        body,
      );
      saved(result.key);
    } catch (e) {
      set(e as Error);
    }
  });
  if (options.isLoading)
    return (
      <Modal label="Loading options…" close={close}>
        <p>Loading…</p>
      </Modal>
    );
  return (
    <Modal
      label={
        (row ? "Edit " : kind === "api-keys" ? "Generate " : "Create ") +
        noun(kind)
      }
      close={isSubmitting ? undefined : close}
    >
      <form onSubmit={submit}>
        <div className={fields.length > 4 ? "grid2" : ""}>
          {fields.map((k, i) => {
            const numeric =
              policy || ["weight", "capacity", "refill_rate"].includes(k);
            return (
              <Fragment key={k}>
                {policy && [0, 3, 5, 8].includes(i) && (
                  <h3 style={{ gridColumn: "1 / -1" }}>
                    {
                      (
                        {
                          0: "Retry policy",
                          3: "Timeouts",
                          5: "Circuit breaker",
                          8: "Bulkhead",
                        } as Record<number, string>
                      )[i]
                    }
                  </h3>
                )}
                <label>
                  {title(k)}
                  {row && numeric && <small>Saved {row[k]}</small>}
                  {k === "permissions" ? (
                    <select
                      multiple
                      {...register(k)}
                      defaultValue={((row?.permissions as number[]) || []).map(
                        String,
                      )}
                    >
                      {options.data?.map((o) => (
                        <option key={o.id} value={o.id}>
                          {o.name}
                        </option>
                      ))}
                    </select>
                  ) : choices[k] || k === foreign ? (
                    <select
                      required
                      {...register(k)}
                      defaultValue={String(
                        row?.[k] ?? defaults[k] ?? choices[k]?.[0] ?? "",
                      )}
                    >
                      <option value="">Choose…</option>
                      {choices[k]?.map((v) => <option key={v}>{v}</option>) ??
                        options.data?.map((o) => (
                          <option key={o.id} value={o.id}>
                            {o.name} · {o.id}
                          </option>
                        ))}
                    </select>
                  ) : (
                    <input
                      {...register(k)}
                      required={
                        !["active", "expires_at", "strip_prefix"].includes(k)
                      }
                      type={
                        k === "active"
                          ? "checkbox"
                          : numeric
                            ? "number"
                            : k === "expires_at"
                              ? "datetime-local"
                              : "text"
                      }
                      step={k === "refill_rate" ? "any" : undefined}
                    />
                  )}
                  {hints[k] && <small>{hints[k]}</small>}
                </label>
              </Fragment>
            );
          })}
        </div>
        {kind === "backends" &&
          row?.algorithm === "weighted_round_robin" &&
          String(row.route_id) === String(routeId) && (
            <p>
              Configured share <meter value={share} max={100} />{" "}
              {share.toFixed(1)}% of enabled weights
            </p>
          )}
        {options.error && <p role="alert">{options.error.message}</p>}
        {error && (
          <p role="alert">
            {error.message}{" "}
            {error instanceof Failure && error.code === "conflict" && (
              <button type="button" onClick={() => location.reload()}>
                Reload latest
              </button>
            )}
          </p>
        )}
        <div className="bar">
          {isDirty && row ? <small>Unsaved changes</small> : <span />}
          <button type="button" onClick={() => reset()}>
            Reset changes
          </button>
          <button
            className="primary"
            disabled={isSubmitting || !!options.error || options.isLoading}
          >
            {isSubmitting
              ? "Saving…"
              : row
                ? "Save changes"
                : kind === "api-keys"
                  ? "Generate key"
                  : "Create"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
export function Secret({
  value,
  dismiss,
}: {
  value: string;
  dismiss: () => void;
}) {
  const [message, set] = useState("Copy key");
  return (
    <Modal label="Save your API key">
      <p>This credential cannot be viewed again. Copy it before closing.</p>
      <pre>{value}</pre>
      <div className="bar">
        <button
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(value);
              set("Copied");
            } catch {
              set("Select and copy manually");
            }
          }}
        >
          {message}
        </button>
        <button className="primary" onClick={dismiss}>
          I saved my key
        </button>
      </div>
    </Modal>
  );
}
