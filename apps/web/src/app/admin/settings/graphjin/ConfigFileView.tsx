import { Disclosure } from "@/components/ui/disclosure";
import { Card } from "@/components/ui/card";

export type GraphjinRunState = {
  state: string;
  reason: string | null;
  since: string | null;
  restarts: number;
};

export type GraphjinConfigFileView = {
  version: string | null;
  yaml: string | null;
  error: string | null;
  state: GraphjinRunState | null;
};

function stateLine(state: GraphjinRunState | null): string {
  if (!state) return "OpenNeko cannot read DeepORG's state.";
  const label =
    state.state === "running"
      ? "DeepORG is running"
      : state.state === "restarting"
        ? "DeepORG is restarting"
        : state.state === "starting"
          ? "DeepORG is starting"
          : state.state === "stopped"
            ? "DeepORG is stopped"
            : `DeepORG state: ${state.state}`;
  return state.reason ? `${label}: ${state.reason}` : `${label}.`;
}

export function ConfigFileView({ view }: { view: GraphjinConfigFileView }) {
  const tone = view.state?.state === "running" ? "text-text2" : "text-danger";

  return (
    <Card as="section" className="settings-card" aria-labelledby="config-file-title">
      <div className="settings-card-head">
        <div className="min-w-0">
          <h2 id="config-file-title" className="settings-card-title">
            Stored config
          </h2>
          <p className="settings-card-copy">
            OpenNeko keeps the DeepORG config in its database. Change it with the Sources section on this page. On the
            server, <code className="font-mono">openneko graphjin get</code> and{" "}
            <code className="font-mono">openneko graphjin put</code> read and replace the whole config.
          </p>
        </div>
      </div>
      <dl className="m-0 grid gap-2 text-ui-body-sm">
        <div className="min-w-0">
          <dt className="text-ui-caption text-text2">Version</dt>
          <dd className="m-0 break-all font-mono text-text">{view.version ?? "None"}</dd>
        </div>
        <div className="min-w-0">
          <dt className="text-ui-caption text-text2">State</dt>
          <dd className={`m-0 break-words ${tone}`}>{stateLine(view.state)}</dd>
        </div>
      </dl>
      {view.error ? (
        <p className="mt-3 text-ui-body-sm text-danger">
          OpenNeko could not show the config: {view.error}.
        </p>
      ) : (
        <Disclosure className="mt-3" title="Show the config" meta="Read-only">
          <p className="m-0 text-ui-caption text-text2">
            OpenNeko hides secrets and comments.
          </p>
          <pre
            aria-label="DeepORG config, secrets hidden"
            className="mt-2 max-h-[480px] overflow-auto rounded-inner border border-border bg-bg px-3 py-3 font-mono text-xs leading-[1.6] text-text"
          >
            {view.yaml}
          </pre>
        </Disclosure>
      )}
    </Card>
  );
}
