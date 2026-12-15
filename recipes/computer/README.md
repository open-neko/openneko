# Computer

The computer service gives each person one Linux desktop with a browser. The
bots of a person work on that desktop. The person can watch the screen in
OpenNeko and can take over.

OpenNeko reaches the service by URL. The service holds no secret of OpenNeko
and no model key.

## Run

```sh
export OPENNEKO_COMPUTER_KEY=$(openssl rand -hex 32)
docker compose -f recipes/computer/compose.yml up -d --build
```

Then give OpenNeko the address and the same key, and start it again:

```sh
export OPENNEKO_COMPUTER_URL=http://127.0.0.1:8092
export OPENNEKO_COMPUTER_KEY=...
```

With no `OPENNEKO_COMPUTER_URL`, no bot has a computer.

## What a person gets

- One Linux user, one display and one browser profile. Another person cannot
  read the home, the display or the session bus.
- A home that stays on the volume `openneko-computer-homes`: the sign-ins of
  the browser and the folder `workspace` with the files of the bots.
- A desktop that sleeps after `OPENNEKO_COMPUTER_IDLE` (default `15m`) with
  no use. The next use wakes it. At most `OPENNEKO_COMPUTER_MAX_AWAKE`
  (default `4`) desktops are awake at one time; the desktop that waited
  longest sleeps first. One desktop uses 250 to 450 MB of memory.

## Network

A desktop reaches public sites only. A firewall rule for the desktop users
rejects each private address, the loopback address, and the addresses of the
Docker host and its gateway. The service sets the rule at start, and it does
not start when it cannot set the rule. The container needs `NET_ADMIN` for
that.

The compose file puts the service on a network of its own. Keep the database,
the sandbox and OpenNeko off that network.

## Parts

- `agent-desktop` (Apache-2.0, vercel-labs) reads and uses the accessibility
  tree of the browser. The image pins one release by checksum.
- `page-text` reads the text and the address of the page from the same tree.
- `xdotool` and `scrot` serve the person who watches or takes over.
- The browser is Firefox ESR. `image/policies.json` turns off the first-run
  pages and the browser's own password store: a login comes from the vault
  of OpenNeko.

## Limits

- Paragraph text comes from `page-text`. An element gets a ref only when the
  accessibility tree marks it as usable.
- The browser's own sandbox runs in a weaker mode in a container with the
  default seccomp profile, which blocks user namespaces.
- The image holds Latin and Noto fonts, with no Chinese, Japanese or Korean
  font. Add `fonts-noto-cjk` to the image for those pages.
