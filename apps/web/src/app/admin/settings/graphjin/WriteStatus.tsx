import type { WriteState } from "./configWrite";

export function WriteStatus({ state }: { state: WriteState }) {
  if (state.kind === "idle") return null;
  if (state.kind === "saving") {
    return (
      <p role="status" className="m-0 text-ui-body-sm text-text2">
        Saving. GraphJin loads the new configuration; a large source list can take some minutes.
      </p>
    );
  }
  if (state.kind === "loaded") {
    return (
      <p role="status" className="m-0 text-ui-body-sm text-success-ink">
        {state.message}
      </p>
    );
  }
  return (
    <p role="alert" className="m-0 break-words text-ui-body-sm text-danger">
      {state.restored ? "GraphJin did not load the change. The old configuration is back. " : "Not saved. "}
      {state.message}
    </p>
  );
}
