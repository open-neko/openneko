// One Ax turn as a stream of harness event lines, run by `openneko serve`
// over its socket. Serve protocol: apps/ax-harness/serve/serve.go.

export function serveSocket(): string | undefined {
  return process.env.OPENNEKO_SERVE_SOCKET || undefined;
}
