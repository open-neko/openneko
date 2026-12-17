"use client";

import { useEffect, useState } from "react";
import { ChevronDown, ChevronRight, CreditCard, ExternalLink, KeyRound, Plus, Shield } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Button, ButtonLink } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Field, Input } from "@/components/ui/field";
import { MenuItem } from "@/components/ui/overflow-menu";
import { Row, RowList } from "@/components/ui/row-list";
import { SearchInput } from "@/components/ui/search-input";
import { Section } from "@/components/ui/section";
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "@/components/ui/sheet";
import { Segment, SegmentedControl } from "@/components/ui/tabs";
import { confirmDialog } from "@/components/ConfirmModal";
import { vaultKind, vaultLabel, vaultMatches, type VaultItem, type VaultKind } from "@/lib/vault";

type Draft = { label: string; value: string; secret: boolean };
type View =
  | { mode: "item"; item: VaultItem; editing: boolean }
  | { mode: "new"; kind: VaultKind }
  | null;

const KIND_ICON = { login: KeyRound, card: CreditCard, other: Shield };
const KIND_TABS: { kind: VaultKind | "all"; label: string }[] = [
  { kind: "all", label: "All" },
  { kind: "login", label: "Logins" },
  { kind: "card", label: "Cards" },
  { kind: "other", label: "Other" },
];
const CARD_FIELDS: Draft[] = [
  { label: "Name on card", value: "", secret: false },
  { label: "Card number", value: "", secret: true },
  { label: "Expiry", value: "", secret: false },
  { label: "Security code", value: "", secret: true },
];
const MASK = "••••••••";

async function readError(res: Response, fallback: string): Promise<string> {
  const body = (await res.json().catch(() => null)) as { error?: string } | null;
  return body?.error ?? `${fallback} (${res.status})`;
}

function Facts({ rows }: { rows: { label: string; value: React.ReactNode }[] }) {
  return (
    <dl className="m-0 overflow-hidden rounded-card border border-border bg-card">
      {rows.map((row) => (
        <div key={row.label} className="flex min-h-[var(--control-touch)] items-center gap-3 border-border px-4 py-2.5 [&+&]:border-t">
          <dt className="w-24 shrink-0 text-ui-body-sm text-text2">{row.label}</dt>
          <dd className="m-0 flex min-w-0 flex-1 items-center gap-2 [overflow-wrap:anywhere]">{row.value}</dd>
        </div>
      ))}
    </dl>
  );
}

/**
 * The vault: the logins, cards and other secrets that a person gives to
 * their bots. The server types a value into the bot's browser; no screen
 * shows a secret value.
 */
export function Vault() {
  const [items, setItems] = useState<VaultItem[] | null>(null);
  const [tab, setTab] = useState<VaultKind | "all">("all");
  const [query, setQuery] = useState("");
  const [view, setView] = useState<View>(null);
  const [site, setSite] = useState("");
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [drafts, setDrafts] = useState<Draft[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      const res = await fetch("/api/v1/my/vault", { cache: "no-store" });
      if (cancelled) return;
      setItems(res.ok ? ((await res.json()) as { items: VaultItem[] }).items : []);
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const all = items ?? [];
  const count = (kind: VaultKind | "all") => (kind === "all" ? all.length : all.filter((it) => vaultKind(it) === kind).length);
  const shown = all.filter((it) => (tab === "all" || vaultKind(it) === tab) && vaultMatches(it, query));

  function open(next: View) {
    setError(null);
    setPassword("");
    if (next?.mode === "new") {
      setSite("");
      setName("");
      setDrafts(next.kind === "card" ? CARD_FIELDS : next.kind === "other" ? [{ label: "", value: "", secret: true }] : []);
    } else if (next?.mode === "item") {
      setSite(next.item.site);
      setName(next.item.login);
      setDrafts((next.item.fields ?? []).map((field) => ({ label: vaultLabel(field.label), value: "", secret: field.secret })));
    }
    setView(next);
  }

  function keep(item: VaultItem) {
    setItems((current) =>
      [...(current ?? []).filter((it) => it.id !== item.id), item].sort((a, b) => a.site.localeCompare(b.site) || a.login.localeCompare(b.login)),
    );
  }

  async function send(method: "POST" | "PATCH", url: string, body: unknown): Promise<VaultItem | null> {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(url, { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
      if (!res.ok) throw new Error(await readError(res, "could not save the item"));
      const { item } = (await res.json()) as { item: VaultItem };
      keep(item);
      return item;
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      return null;
    } finally {
      setBusy(false);
    }
  }

  async function save() {
    if (!view) return;
    const fields = drafts.map((draft) => ({ label: draft.label.trim(), value: draft.value, secret: draft.secret }));
    let item: VaultItem | null;
    if (view.mode === "item" && vaultKind(view.item) === "login") {
      item = await send("PATCH", `/api/v1/my/vault/${view.item.id}`, { login: name.trim(), ...(password ? { password } : {}) });
    } else if (view.mode === "item" || view.kind !== "login") {
      item = await send("POST", "/api/v1/my/vault", { site: site.trim(), name: name.trim(), fields });
    } else {
      item = await send("POST", "/api/v1/my/vault", { site: site.trim(), login: name.trim(), password });
    }
    if (item) setView(view.mode === "item" ? { mode: "item", item, editing: false } : null);
  }

  async function remove(item: VaultItem) {
    const ok = await confirmDialog({
      title: `Remove ${item.login} for ${item.site}?`,
      description: "Your bots can no longer use it. You cannot undo this.",
      confirmLabel: "Remove item",
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(`/api/v1/my/vault/${item.id}`, { method: "DELETE" });
      if (!res.ok) throw new Error(await readError(res, "could not remove the item"));
      setItems((current) => (current ?? []).filter((it) => it.id !== item.id));
      setView(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  const kind = view?.mode === "item" ? vaultKind(view.item) : view?.mode === "new" ? view.kind : "login";
  const editing = view?.mode === "new" || (view?.mode === "item" && view.editing);
  const isNew = view?.mode === "new";
  const ready =
    name.trim() !== "" &&
    site.trim() !== "" &&
    (kind === "login"
      ? isNew
        ? password !== ""
        : true
      : drafts.length > 0 && drafts.every((draft) => draft.label.trim() !== "" && draft.value !== ""));
  const nameLabel = kind === "login" ? "Login name" : "Name";
  const title = isNew ? (kind === "login" ? "New login" : kind === "card" ? "New card" : "New secret") : view?.mode === "item" ? view.item.site : "";

  return (
    <Section
      title="Vault"
      description="The logins, cards and other secrets that your bots can use for you. OpenNeko types a value into the browser of your bot. No screen shows a secret, and your bots do not read it."
      action={
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="secondary" size="sm">
              <Plus aria-hidden="true" strokeWidth={1.9} />
              Add item
              <ChevronDown aria-hidden="true" strokeWidth={1.9} />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-44 border border-border bg-card p-1.5 shadow-lift">
            <MenuItem onSelect={() => open({ mode: "new", kind: "login" })}>
              <KeyRound aria-hidden="true" strokeWidth={1.9} />
              New login
            </MenuItem>
            <MenuItem onSelect={() => open({ mode: "new", kind: "card" })}>
              <CreditCard aria-hidden="true" strokeWidth={1.9} />
              New card
            </MenuItem>
            <MenuItem onSelect={() => open({ mode: "new", kind: "other" })}>
              <Shield aria-hidden="true" strokeWidth={1.9} />
              New secret
            </MenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      }
      data-testid="vault"
    >
      {all.length > 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <SegmentedControl aria-label="Kind of item">
            {KIND_TABS.map((entry) => (
              <Segment key={entry.kind} selected={tab === entry.kind} onClick={() => setTab(entry.kind)}>
                {entry.label} <span className="ml-1 text-text3">{count(entry.kind)}</span>
              </Segment>
            ))}
          </SegmentedControl>
          <SearchInput
            label="Search the vault"
            placeholder="Search the vault"
            className="w-full sm:w-56"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
        </div>
      ) : null}

      {items === null ? null : all.length === 0 ? (
        <p className="m-0 text-ui-body-sm text-text2">Nothing yet. Add a login, or let your bot ask you for one in the chat.</p>
      ) : shown.length === 0 ? (
        <p className="mt-3 text-ui-body-sm text-text2">No item matches.</p>
      ) : (
        <RowList framed className="mt-3">
          {shown.map((item) => {
            const Icon = KIND_ICON[vaultKind(item)];
            return (
              <Row
                key={item.id}
                title={item.site}
                meta={item.login}
                leading={<Icon aria-hidden="true" className="size-4 text-text2" strokeWidth={1.9} />}
                trailing={<ChevronRight aria-hidden="true" className="size-4" strokeWidth={1.9} />}
                onSelect={() => open({ mode: "item", item, editing: false })}
              />
            );
          })}
        </RowList>
      )}

      <Sheet open={view !== null} onOpenChange={(next) => (next ? undefined : setView(null))}>
        <SheetContent side="right" className="gap-0 overflow-y-auto p-5 data-[side=right]:w-[92vw] data-[side=right]:sm:w-3/4">
          <SheetTitle className="pr-8 font-display text-ui-subsection font-bold [overflow-wrap:anywhere]">{title}</SheetTitle>
          <SheetDescription className="mt-1 text-ui-body-sm text-text2">
            {editing
              ? kind === "login"
                ? "OpenNeko types this login only on a page of this site, over HTTPS."
                : "OpenNeko types these values only on a page of this site, over HTTPS."
              : "Your bots can use this item. No screen shows a secret value."}
          </SheetDescription>

          {error ? (
            <Alert variant="destructive" className="mt-3">
              {error}
            </Alert>
          ) : null}

          {view?.mode === "item" && !editing ? (
            <>
              <div className="mt-4">
                <Facts
                  rows={[
                    {
                      label: "Website",
                      value: (
                        <>
                          <span className="min-w-0 flex-1">{view.item.site}</span>
                          <ButtonLink
                            href={`https://${view.item.site}`}
                            target="_blank"
                            rel="noreferrer"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={`Open ${view.item.site}`}
                          >
                            <ExternalLink aria-hidden="true" strokeWidth={1.9} />
                          </ButtonLink>
                        </>
                      ),
                    },
                    { label: nameLabel, value: view.item.login },
                    ...(kind === "login"
                      ? [{ label: "Password", value: MASK }]
                      : (view.item.fields ?? []).map((field) => ({ label: vaultLabel(field.label), value: field.secret ? MASK : "Saved" }))),
                  ]}
                />
              </div>
              <div className="mt-4 flex items-center justify-between gap-2">
                <Button variant="ghost" className="text-danger" disabled={busy} onClick={() => void remove(view.item)}>
                  Remove
                </Button>
                <span className="flex gap-2">
                  <Button variant="secondary" disabled={busy} onClick={() => open({ ...view, editing: true })}>
                    Edit
                  </Button>
                  <Button variant="primary" onClick={() => setView(null)}>
                    Done
                  </Button>
                </span>
              </div>
            </>
          ) : view ? (
            <form
              className="mt-4 grid gap-3"
              autoComplete="off"
              onSubmit={(event) => {
                event.preventDefault();
                if (ready && !busy) void save();
              }}
            >
              <Field label="Website" htmlFor="vault-site">
                <Input
                  id="vault-site"
                  value={site}
                  maxLength={253}
                  disabled={busy || !isNew}
                  placeholder="supplier.example"
                  onChange={(event) => setSite(event.target.value)}
                />
              </Field>
              <Field label={nameLabel} htmlFor="vault-name">
                <Input
                  id="vault-name"
                  value={name}
                  maxLength={200}
                  disabled={busy || (!isNew && kind !== "login")}
                  autoComplete="off"
                  placeholder={kind === "card" ? "Company card" : undefined}
                  onChange={(event) => setName(event.target.value)}
                />
              </Field>
              {kind === "login" ? (
                <Field
                  label={isNew ? "Password" : "New password"}
                  htmlFor="vault-password"
                  hint={isNew ? undefined : "Leave this empty to keep the password."}
                >
                  <Input
                    id="vault-password"
                    type="password"
                    value={password}
                    maxLength={1000}
                    disabled={busy}
                    autoComplete="new-password"
                    onChange={(event) => setPassword(event.target.value)}
                  />
                </Field>
              ) : (
                <>
                  {!isNew ? <p className="m-0 text-ui-body-sm text-text2">Enter each value again.</p> : null}
                  {drafts.map((draft, index) => {
                    const set = (change: Partial<Draft>) =>
                      setDrafts((current) => current.map((it, at) => (at === index ? { ...it, ...change } : it)));
                    const fixed = kind === "card" || !isNew;
                    return (
                      <div key={index} className="grid gap-2">
                        {fixed ? null : (
                          <Field label="Field name" htmlFor={`vault-label-${index}`}>
                            <Input
                              id={`vault-label-${index}`}
                              value={draft.label}
                              maxLength={60}
                              disabled={busy}
                              placeholder="API key"
                              onChange={(event) => set({ label: event.target.value })}
                            />
                          </Field>
                        )}
                        <Field label={fixed ? draft.label : "Value"} htmlFor={`vault-value-${index}`}>
                          <Input
                            id={`vault-value-${index}`}
                            type={draft.secret ? "password" : "text"}
                            value={draft.value}
                            maxLength={1000}
                            disabled={busy}
                            autoComplete={draft.secret ? "new-password" : "off"}
                            onChange={(event) => set({ value: event.target.value })}
                          />
                        </Field>
                        {fixed ? null : (
                          <Checkbox
                            label="Hide this value on each screen"
                            checked={draft.secret}
                            disabled={busy}
                            onCheckedChange={(checked) => set({ secret: checked === true })}
                          />
                        )}
                      </div>
                    );
                  })}
                  {kind === "other" && isNew && drafts.length < 8 ? (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="justify-self-start"
                      disabled={busy}
                      onClick={() => setDrafts((current) => [...current, { label: "", value: "", secret: true }])}
                    >
                      <Plus aria-hidden="true" strokeWidth={1.9} />
                      Add a field
                    </Button>
                  ) : null}
                </>
              )}
              <div className="mt-1 flex justify-end gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => (view.mode === "item" ? open({ ...view, editing: false }) : setView(null))}
                >
                  Cancel
                </Button>
                <Button type="submit" variant="primary" disabled={busy || !ready}>
                  {busy ? "Working…" : "Save"}
                </Button>
              </div>
            </form>
          ) : null}
        </SheetContent>
      </Sheet>
    </Section>
  );
}
