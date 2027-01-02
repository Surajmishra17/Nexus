"use client";
import Link from "next/link";
import { useEffect, useState, useRef, createContext, useContext } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  LayoutDashboard,
  Route,
  Server,
  Users,
  KeyRound,
  Layers,
  Shield,
  Activity,
  ScrollText,
  Settings,
  PanelLeft,
  Sun,
  Moon,
  Search,
  LogOut,
  Eye,
  EyeOff,
  ArrowRight,
  X,
} from "lucide-react";
import { api, title } from "./data";
import { Resources, Details, Resilience } from "./resources";
import { Monitor, Status } from "./monitor";
import { z } from "zod";
const nav = {
  overview: LayoutDashboard,
  routes: Route,
  backends: Server,
  clients: Users,
  "api-keys": KeyRound,
  plans: Layers,
  resilience: Shield,
  monitoring: Activity,
  "audit-logs": ScrollText,
  settings: Settings,
};
const groups: Record<string, string> = {
  routes: "Traffic",
  clients: "Access",
  resilience: "Reliability",
  "audit-logs": "System",
};
type User = { name: string; email: string; role: string };
type Props = {
  page: string;
  id?: string;
  user: User;
  environment: string;
  grafana: string;
};
export const Session = createContext({
  admin: false,
  refresh: 15,
  grafana: "",
});
export function useSession() {
  return useContext(Session);
}
function Logo() {
  return (
    <strong className="logo">
      <svg width="28" height="28" viewBox="0 0 28 28" fill="currentColor">
        <path d="M2 23V5l5-3 14 15v-7l5-3v16l-5 3L7 11v9zM14 3h12l-6 5zM2 26l6-5 6 5z" />
      </svg>
      Nexus <small>Console</small>
    </strong>
  );
}
export function Modal({
  label,
  close,
  children,
}: {
  label: string;
  close?: () => void;
  children: React.ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    return () => el.close();
  }, []);
  return (
    <dialog
      ref={ref}
      aria-label={label}
      onCancel={(e) => {
        e.preventDefault();
        close?.();
      }}
    >
      <div className="bar">
        <h2>{label}</h2>
        {close && (
          <button aria-label="Close" onClick={close}>
            <X />
          </button>
        )}
      </div>
      {children}
    </dialog>
  );
}
function Credentials({ login = false }: { login?: boolean }) {
  const [pending, busy] = useState(false),
    [message, error] = useState(""),
    [visible, show] = useState(false);
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault();
        const data = Object.fromEntries(new FormData(e.currentTarget));
        if (login && !z.email().safeParse(data.email).success)
          return error("Enter a valid email");
        busy(true);
        error("");
        try {
          await api(
            "auth/" + (login ? "login" : "change-password"),
            "POST",
            data,
          );
          location.replace(login ? "/" : "/login");
        } catch (e) {
          error((e as Error).message);
          busy(false);
        }
      }}
    >
      {login ? (
        <label>
          Email
          <input
            name="email"
            required
            autoComplete="username"
            placeholder="you@company.com"
          />
        </label>
      ) : (
        <label>
          Current password
          <input
            required
            type="password"
            name="current"
            autoComplete="current-password"
          />
        </label>
      )}
      <label>
        {login ? "Password" : "New password · 12–72 bytes"}
        <span className="line">
          <input
            name="password"
            required
            minLength={login ? 1 : 12}
            autoComplete={login ? "current-password" : "new-password"}
            type={visible ? "text" : "password"}
          />
          <button
            type="button"
            aria-label="Toggle password"
            onClick={() => show(!visible)}
          >
            {visible ? <EyeOff /> : <Eye />}
          </button>
        </span>
      </label>
      {message && <p role="alert">{message}</p>}
      <button className="primary" disabled={pending}>
        {pending
          ? "Checking…"
          : login
            ? "Sign in"
            : "Change password and sign out"}
        <ArrowRight />
      </button>
    </form>
  );
}
export default function Console({
  page,
  id,
  user,
  environment,
  grafana,
}: Props) {
  const [client] = useState(() => new QueryClient()),
    [light, theme] = useState(false),
    [mini, collapse] = useState(false),
    [menu, toggle] = useState(false),
    [palette, open] = useState(false),
    [term, search] = useState(""),
    [refresh, setRefresh] = useState(15);
  useEffect(() => {
    function restore(e: PageTransitionEvent) {
      if (e.persisted) location.reload();
    }
    window.addEventListener("pageshow", restore);
    function key(e: KeyboardEvent) {
      if (e.key === "k" && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        open(true);
      }
      if (e.key === "Escape") toggle(false);
    }
    window.addEventListener("keydown", key);
    const timer = setTimeout(() => {
      theme(localStorage.theme === "light");
      collapse(localStorage.mini === "1");
      setRefresh(Number(localStorage.refresh) || 15);
    }, 0);
    return () => {
      clearTimeout(timer);
      window.removeEventListener("pageshow", restore);
      window.removeEventListener("keydown", key);
    };
  }, []);
  function switchTheme() {
    localStorage.theme = light ? "dark" : "light";
    theme(!light);
  }
  async function logout() {
    try {
      await api("auth/logout", "POST", {});
      client.clear();
      location.replace("/login");
    } catch {
      alert("Sign out failed. Retry when connected.");
    }
  }
  if (!user)
    return (
      <div className="login" data-light={light}>
        <section>
          <Logo />
          <h1>Sign in to Nexus</h1>
          <p>Use your administrator account to continue.</p>
          <Credentials login />
        </section>
      </div>
    );
  return (
    <QueryClientProvider client={client}>
      <Session.Provider
        value={{ admin: user.role === "admin", refresh, grafana }}
      >
        <div
          data-light={light}
          className={"shell " + (mini ? "mini " : "") + (menu ? "menu" : "")}
        >
          {menu && (
            <button
              aria-label="Close navigation"
              className="shade"
              onClick={() => toggle(false)}
            />
          )}
          <aside>
            <Logo />
            <nav>
              {Object.entries(nav).map(([k, Icon]) => (
                <div key={k}>
                  {groups[k] && <small>{groups[k]}</small>}
                  <a
                    className={page === k ? "selected" : ""}
                    href={k === "overview" ? "/" : "/" + k}
                    title={title(k)}
                  >
                    <Icon />
                    <span>{title(k)}</span>
                  </a>
                </div>
              ))}
            </nav>
            <Link href="/settings" className="profile" title={user.email}>
              <b>{user.name.slice(0, 1)}</b>
              <span>
                {user.name}
                <small>{user.role}</small>
              </span>
            </Link>
          </aside>
          <div className="content">
            <header>
              <button
                aria-label="Toggle navigation"
                onClick={() => {
                  if (matchMedia("(max-width: 850px)").matches) toggle(!menu);
                  else {
                    localStorage.mini = mini ? "0" : "1";
                    collapse(!mini);
                  }
                }}
              >
                <PanelLeft />
              </button>
        <span className="crumb">{environment}　/</span> {title(page)}
              <button className="search" onClick={() => open(true)}>
                <Search />
                <span>Jump to…　 ⌘ K</span>
              </button>
              <button aria-label="Switch theme" onClick={switchTheme}>
                {light ? <Moon /> : <Sun />}
              </button>
              <button title="Sign out" onClick={logout}>
                <LogOut />
              </button>
            </header>
            <main>
              <div className="bar">
                <h1>
                  {title(page)}
                  {id && " / " + id}
                </h1>
                {user.role === "viewer" && <small>Read only</small>}
              </div>
              {page === "settings" ? (
                <div className="grid2">
                  <section>
                    <h2>{user.name}</h2>
                    <p>
                      {user.email} · {user.role}
                    </p>
                    <p>Console v1.0.0 · {environment} · Management API v1</p>
                    <Status />
                    <label>
                      Live monitoring interval
                      <select
                        value={refresh}
                        onChange={(e) => {
                          localStorage.refresh = e.target.value;
                          setRefresh(+e.target.value);
                        }}
                      >
                        {[15, 30, 60].map((n) => (
                          <option key={n} value={n}>
                            {n} seconds
                          </option>
                        ))}
                      </select>
                    </label>
                    <div className="line">
                      <button onClick={switchTheme}>
                        {light ? "Dark" : "Light"} theme
                      </button>
                      <button onClick={logout}>Sign out</button>
                    </div>
                  </section>
                  <section>
                    <h2>Account security</h2>
                    <Credentials />
                  </section>
                </div>
              ) : page === "overview" || page === "monitoring" ? (
                <Monitor full={page === "monitoring"} />
              ) : page === "resilience" ? (
                <Resilience />
              ) : id ? (
                <Details kind={page} id={id} />
              ) : (
                <Resources kind={page} />
              )}
            </main>
          </div>
          {palette && (
            <Modal label="Jump to" close={() => open(false)}>
              <input
                aria-label="Find a page"
                placeholder="Find a page or client"
                onChange={(e) => search(e.target.value)}
                value={term}
              />
              {Object.keys(nav)
                .filter((k) =>
                  title(k).toLowerCase().includes(term.toLowerCase()),
                )
                .map((k) => (
                  <a
                    className="jump"
                    key={k}
                    href={k === "overview" ? "/" : "/" + k}
                  >
                    {title(k)}
                  </a>
                ))}
              {term && (
                <a
                  className="jump"
                  href={"/clients?q=" + encodeURIComponent(term)}
                >
                  Search clients for “{term}”
                </a>
              )}
            </Modal>
          )}
        </div>
      </Session.Provider>
    </QueryClientProvider>
  );
}
