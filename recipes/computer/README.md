# Computer

The computer service gives each person one Linux desktop with a browser. The
bots of a person work on that desktop. The person can watch the screen in
OpenNeko and can take over.

Each desktop is a container of its own. A manager starts and stops the
containers. OpenNeko reaches the manager by URL. The manager and the
desktops hold no secret of OpenNeko and no model key.

## Run

A Docker install of OpenNeko starts this service itself. `openneko start
--no-computer` turns it off (see INSTALL.md, "A computer for the bots").

Beside a native install, run the recipe with the release tag of the install:

```sh
export OPENNEKO_VERSION=v7.2.0
export OPENNEKO_COMPUTER_KEY=$(openssl rand -hex 32)
docker compose -f recipes/computer/compose.yml up -d
```

Then give OpenNeko the address and the same key, and start it again:

```sh
export OPENNEKO_COMPUTER_URL=http://127.0.0.1:8092
export OPENNEKO_COMPUTER_KEY=...
```

With no `OPENNEKO_COMPUTER_URL`, no bot of a native install has a computer.

To build both images from source, name them and add `--build`:

```sh
export OPENNEKO_COMPUTER_IMAGE=openneko-computer
export OPENNEKO_COMPUTER_DESKTOP_IMAGE=openneko-computer-desktop
docker compose -f recipes/computer/compose.yml up -d --build
```

## What a person gets

- One container, named `openneko-desktop-<id>`, that runs as a user with no
  capability and no root. Its file system is read-only apart from the home.
- One home volume with the same name: the sign-ins of the browser and the
  folder `workspace` with the files of the bots. The volume stays when the
  desktop sleeps.
- A limit of `OPENNEKO_COMPUTER_MEMORY` (default `1g`) and
  `OPENNEKO_COMPUTER_CPUS` (default `1`). One desktop uses 250 to 450 MB.
- A desktop that sleeps after `OPENNEKO_COMPUTER_IDLE` (default `15m`) with
  no use. The next use wakes it. At most `OPENNEKO_COMPUTER_MAX_AWAKE`
  (default `4`) desktops are awake at one time; the desktop that waited
  longest sleeps first.

A file read or write on a desktop that sleeps runs in a short container with
the home volume and no network.

## The manager and the Docker socket

The manager needs the Docker socket to start the desktops. The socket gives
full control of Docker on the host, so the manager stays small: it opens no
web page, and it runs with no capability on a read-only file system. No
desktop gets the socket.

To run a second install on one host, give each manager its own
`OPENNEKO_COMPUTER_NAME` (default `openneko-desktop`) and port. A Docker
install names its desktops after its compose project, so two instances on
one host stay apart.

## Network

A desktop reaches public sites only. Before the browser starts, the manager
sets a firewall rule in the network of the desktop. The rule rejects each
private address and the addresses of the Docker host and its gateway. The
desktop holds no `NET_ADMIN`, so it cannot change the rule. A desktop does
not start when the manager cannot set the rule.

The desktops share one Docker network that lets no desktop reach another.
Keep the database, the sandbox and OpenNeko off that network.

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
