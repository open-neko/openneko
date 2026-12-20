"use client";

import { useCallback, useEffect, useState, type FormEvent } from "react";
import { toast } from "sonner";
import { confirmDialog } from "@/components/ConfirmModal";
import { Alert, AlertAction, AlertDescription } from "@/components/ui/alert";
import { ActionGroup } from "@/components/ui/action-group";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Disclosure } from "@/components/ui/disclosure";
import { Field, Input } from "@/components/ui/field";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { RowList } from "@/components/ui/row-list";
import { Section } from "@/components/ui/section";

export type Right = "runWorkflows" | "postMessages" | "actForPeople" | "sendEvents";
export type Person = { id: string; name: string; email: string };
type Key = {
  id: string;
  name: string;
  rights: Right[];
  people: string[];
  expiresAt: string | null;
  createdAt: string;
  rotatedAt: string | null;
  lastUsedAt: string | null;
};
type Access = {
  service: { label: string; rights: Right[]; events: string[] } | null;
  keys: Key[];
  people: Person[];
  endpoint?: string;
  eventsEndpoint?: string;
};
type Issued = { key: Key; token: string; signingSecret?: string; endpoint: string; eventsEndpoint?: string };

const RIGHT_WORDS: Record<Right, string> = {
  runWorkflows: "Run the workflows of this pack",
  postMessages: "Post messages into the chats of chosen people",
  actForPeople: "Ask the agent for chosen people, with their access",
  sendEvents: "Send events that start the workflows of this pack",
};

async function packApi<T>(path: string, body?: unknown): Promise<T> {
  const response = await fetch(path, body === undefined ? { cache: "no-store" } : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const result = await response.json().catch(() => null);
  if (!response.ok || result === null) {
    throw new Error(response.status < 500 && result?.error ? result.error : "OpenNeko did not answer. Try again in a moment.");
  }
  return result as T;
}

const needsPeople = (rights: Right[]) => rights.includes("postMessages") || rights.includes("actForPeople");

function PeopleChoice({ people, chosen, onChange, idPrefix }: {
  people: Person[];
  chosen: string[];
  onChange: (next: string[]) => void;
  idPrefix: string;
}) {
  if (people.length === 0) {
    return <p className="text-ui-body-sm text-text2">No person can be chosen. The service cannot act for an administrator.</p>;
  }
  return <div className="grid gap-2" role="group" aria-label="People this service may act for">
    {people.map(person => <Checkbox
      key={person.id}
      id={`${idPrefix}-${person.id}`}
      label={person.email && person.email !== person.name ? `${person.name} (${person.email})` : person.name}
      checked={chosen.includes(person.id)}
      onCheckedChange={checked => onChange(checked === true ? [...chosen, person.id] : chosen.filter(id => id !== person.id))}
    />)}
  </div>;
}

export type NewKey = { name: string; rights: Right[]; people: string[]; expiresAt?: string };

export function CreateAccessKeyForm({ packId, offered, people, busy, creating, onCreate }: {
  packId: string;
  offered: Right[];
  people: Person[];
  busy: boolean;
  creating: boolean;
  onCreate: (key: NewKey) => Promise<boolean>;
}) {
  const [name, setName] = useState("");
  const [rights, setRights] = useState<Right[]>([]);
  const [expires, setExpires] = useState("");
  const [chosenPeople, setChosenPeople] = useState<string[]>([]);
  const hintId = `access-rights-hint-${packId}`;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (rights.length === 0) return;
    const created = await onCreate({
      name,
      rights,
      people: needsPeople(rights) ? chosenPeople : [],
      ...(expires ? { expiresAt: expires } : {}),
    });
    if (created) {
      setName("");
      setRights([]);
      setExpires("");
      setChosenPeople([]);
    }
  }

  return <form onSubmit={submit} className="grid gap-4">
    <fieldset disabled={busy} className="grid gap-4">
      <legend className="mb-3 font-display text-ui-subsection font-bold">Create access key</legend>
      <Field label="Key name" htmlFor={`access-name-${packId}`} hint="A name that tells you where the key is used.">
        <Input id={`access-name-${packId}`} value={name} maxLength={80} onChange={event => setName(event.target.value)} />
      </Field>
      <div className="grid gap-2" role="group" aria-label="What the service may do">
        <p className="text-ui-body-sm font-medium">What the service may do</p>
        {offered.map(right => <Checkbox
          key={right}
          id={`access-right-${packId}-${right}`}
          label={RIGHT_WORDS[right]}
          checked={rights.includes(right)}
          onCheckedChange={checked => setRights(current => checked === true ? [...current, right] : current.filter(r => r !== right))}
        />)}
        {rights.length === 0 ? <p id={hintId} className="text-ui-body-sm text-text2">Choose at least one thing that the service may do.</p> : null}
      </div>
      {needsPeople(rights) ? <div className="grid gap-2">
        <p className="text-ui-body-sm font-medium">People this service may act for</p>
        <PeopleChoice people={people} chosen={chosenPeople} idPrefix={`access-person-${packId}`} onChange={setChosenPeople} />
      </div> : null}
      <Field label="End date" htmlFor={`access-expires-${packId}`} hint="Optional. The key stops on this date.">
        <Input id={`access-expires-${packId}`} type="date" value={expires} onChange={event => setExpires(event.target.value)} />
      </Field>
    </fieldset>
    <ActionGroup align="start">
      <Button type="submit" variant="primary" disabled={busy || rights.length === 0} aria-describedby={rights.length === 0 ? hintId : undefined}>{creating ? "Creating…" : "Create access key"}</Button>
    </ActionGroup>
  </form>;
}

export default function PackServiceAccess({ packId }: { packId: string }) {
  const path = `/api/v1/admin/packs/${encodeURIComponent(packId)}/access`;
  const [access, setAccess] = useState<Access | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [issued, setIssued] = useState<Issued | null>(null);
  const [edits, setEdits] = useState<Record<string, string[]>>({});

  const load = useCallback(async () => {
    try {
      const next = await packApi<Access>(path);
      setAccess(next);
      setLoadError(null);
    } catch (error) {
      setLoadError(error instanceof Error ? error.message : String(error));
    }
  }, [path]);

  useEffect(() => {
    const timer = window.setTimeout(() => void load(), 0);
    return () => window.clearTimeout(timer);
  }, [load]);

  if (!access) {
    return <Section level={3} title="Access for this pack's service">
      {loadError
        ? <Alert variant="destructive">
            <AlertDescription>OpenNeko could not read the access keys. {loadError}</AlertDescription>
            <AlertAction><Button type="button" size="sm" variant="secondary" onClick={() => void load()}>Try again</Button></AlertAction>
          </Alert>
        : <p className="text-ui-body-sm text-text2" role="status">Reading the access keys…</p>}
    </Section>;
  }
  const service = access.service;
  if (!service) return null;

  async function act<T>(label: string, body: Record<string, unknown>): Promise<T | null> {
    setBusy(label);
    try {
      const result = await packApi<T>(path, body);
      await load();
      return result;
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
      return null;
    } finally {
      setBusy(null);
    }
  }

  async function create(key: NewKey): Promise<boolean> {
    const result = await act<Issued>("create", { op: "create", ...key });
    if (result) setIssued(result);
    return result !== null;
  }

  async function rotate(key: Key) {
    if (!await confirmDialog({
      title: `Replace the key "${key.name}"?`,
      description: `The current key stops at once. Give the new key to the ${service!.label} service.`,
      confirmLabel: "Replace key",
    })) return;
    const result = await act<Issued>(`rotate-${key.id}`, { op: "rotate", keyId: key.id });
    if (result) setIssued(result);
  }

  async function revoke(key: Key) {
    if (!await confirmDialog({
      title: `Stop the key "${key.name}"?`,
      description: `The ${service!.label} service can no longer reach OpenNeko with this key.`,
      confirmLabel: "Stop key",
      destructive: true,
    })) return;
    if (await act(`revoke-${key.id}`, { op: "revoke", keyId: key.id })) toast.success("The key no longer works.");
  }

  async function savePeople(key: Key) {
    if (await act(`people-${key.id}`, { op: "people", keyId: key.id, people: edits[key.id] ?? key.people })) {
      setEdits(current => Object.fromEntries(Object.entries(current).filter(([id]) => id !== key.id)));
      toast.success("The list of people is saved.");
    }
  }

  async function copy(text: string, what: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast.success(`The ${what} is copied.`);
    } catch {
      toast.error(`OpenNeko could not copy the ${what}. Select it and copy it yourself.`);
    }
  }

  return <Section
    level={3}
    title={`Access for the ${service.label} service`}
    description={`The ${service.label} service runs outside OpenNeko. It reaches OpenNeko with an access key. Each key holds only the rights that you choose, and OpenNeko records each use.`}
  >
    <div className="grid gap-4">
      {issued ? <Card variant="inset" className="grid gap-3" role="status">
        <p className="text-ui-body-sm font-medium">Copy this key now. OpenNeko does not show it again.</p>
        <code className="break-all text-ui-caption">{issued.token}</code>
        <ActionGroup align="start">
          <Button type="button" variant="secondary" onClick={() => void copy(issued.token, "key")}>Copy key</Button>
          {issued.signingSecret ? <Button type="button" variant="secondary" onClick={() => void copy(issued.signingSecret!, "signing secret")}>Copy signing secret</Button> : null}
          <Button type="button" variant="ghost" onClick={() => setIssued(null)}>Done</Button>
        </ActionGroup>
        <Disclosure title="Connection details">
          <div className="grid gap-2 text-ui-body-sm">
            <p>Give these details to the person who sets up the {service.label} service.</p>
            <p>Address: <code className="break-all text-ui-caption">{issued.endpoint}</code></p>
            {issued.signingSecret ? <>
              <p>Event address: <code className="break-all text-ui-caption">{issued.eventsEndpoint}</code></p>
              <p>Signing secret: <code className="break-all text-ui-caption">{issued.signingSecret}</code></p>
            </> : null}
          </div>
        </Disclosure>
      </Card> : null}

      {access.keys.length ? <RowList framed aria-label="Access keys">
        {access.keys.map(key => {
          const chosen = edits[key.id] ?? key.people;
          return <li key={key.id} className="grid gap-3 px-4 py-3">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="grid min-w-0 flex-1 basis-64 gap-0.5">
                <p className="font-medium [overflow-wrap:anywhere]">{key.name}</p>
                <p className="text-ui-body-sm text-text2">
                  {key.rights.map(right => RIGHT_WORDS[right]).join(" · ")}
                  <br />
                  Created <LocalDateTime value={key.createdAt} />
                  {key.lastUsedAt ? <> · Last used <LocalDateTime value={key.lastUsedAt} /></> : " · Not used yet"}
                  {key.expiresAt ? <> · Ends <LocalDateTime value={key.expiresAt} /></> : null}
                </p>
              </div>
              <ActionGroup align="start">
                <Button type="button" size="sm" variant="secondary" disabled={busy !== null} onClick={() => void rotate(key)}>Replace key</Button>
                <Button type="button" size="sm" variant="danger" disabled={busy !== null} onClick={() => void revoke(key)}>Stop key</Button>
              </ActionGroup>
            </div>
            {needsPeople(key.rights) ? <Disclosure title="People this service may act for" meta={`${key.people.length} chosen`}>
              <div className="grid gap-3">
                <PeopleChoice people={access.people} chosen={chosen} idPrefix={`key-${key.id}`} onChange={next => setEdits(current => ({ ...current, [key.id]: next }))} />
                <ActionGroup align="start">
                  <Button type="button" variant="secondary" disabled={busy !== null || edits[key.id] === undefined} onClick={() => void savePeople(key)}>{busy === `people-${key.id}` ? "Saving…" : "Save people"}</Button>
                </ActionGroup>
              </div>
            </Disclosure> : null}
          </li>;
        })}
      </RowList> : <p className="text-ui-body-sm text-text2">No access keys yet. Create a key below and give it to the {service.label} service.</p>}

      <CreateAccessKeyForm
        packId={packId}
        offered={service.rights}
        people={access.people}
        busy={busy !== null}
        creating={busy === "create"}
        onCreate={create}
      />
    </div>
  </Section>;
}
