# Docker and volumes

## The image

Built by `make docker-build` (Node stage for the interface, static Go stage, final stage `debian:trixie-slim` without a `RUN` instruction). `make docker-buildx` produces an OCI archive for `linux/amd64`, `linux/arm64` and `linux/riscv64` without pushing or emulating; `make cross-build` produces the binaries for these three Linux targets and for `windows/amd64`, `windows/arm64`.

| Image setting | Value |
|---|---|
| User | `1000:1000`, non-root |
| Entry point / command | `necromanciarr` / `serve`: any argument replaces `serve` |
| Variables | `CONFIG_DIR=/data`, `NECROMANCIARR_LISTEN=0.0.0.0:8787` |
| Port | `EXPOSE 8787` |
| Working directory and volume | `/data`, owned by `1000:1000` in the image |
| Health probe | `necromanciarr healthcheck` every 30 s, timeout 5 s, start period 20 s, 3 retries |
| Contents | base `debian:trixie-slim` (dated tag), the binary and the TLS certificates; time zones embedded in the binary |

The image listens on all interfaces, so `serve` (the default command) requires `NECROMANCIARR_AUTH_TOKEN`. On first start it generates it in `/data/.env` and shows it once on stderr (`docker logs`); `/data` must therefore be writable by the container user. If `/data` is not writable, the container exits with code 1 and "cannot write .env in /data: …", unless `NECROMANCIARR_SECRET_KEY` and `NECROMANCIARR_AUTH_TOKEN` are already defined. To set your own token: `docker run --rm necromanciarr:dev api-key`, then `-e NECROMANCIARR_AUTH_TOKEN=…`. A database present without `NECROMANCIARR_SECRET_KEY` also blocks startup ([02](02-configuration.md#first-launch-bootstrap)).

Every push to `main` publishes a `linux/amd64` and `linux/arm64` image to `ghcr.io/<owner>/necromanciarr` (tags `snapshot`, the latest `main`, and `sha-<short-sha>`) through `.github/workflows/snapshot.yml`. It is an unversioned snapshot, not to be pinned in production: pin the `sha-…` tag. To use it, replace `image:` in the example compose with `ghcr.io/<owner>/necromanciarr:snapshot`.

## Volumes

| Mount | Mode | Role |
|---|---|---|
| `/data` | read-write, named volume | `.env`, `necromanciarr.db` which holds the whole configuration (relative `--db-path`, resolved from `CONFIG_DIR`) |
| library **and** link directories | read-write, **a single mount** | media files and the `linkDirs` / `dedupe.torrentRoots` folders |
| cross-seed folder | **read-only**, whole folder | `config.js` |

### A single mount for the library and the links

A hardlink or reflink between two distinct mounts fails with `EXDEV`, even when they point to the same host disk: the kernel compares mounts, not disks. Mount the common parent once and place the roots and link directories under it:

```
/srv/storage            (hôte)  ->  /media  (conteneur, un seul montage)
  library/movies                      libraryRoots[0]  = /media/library/movies
  library/tv                          libraryRoots[1]  = /media/library/tv
  links                               linkDirs[0]      = /media/links
```

`doctor` (`link-feasibility`) fails a hardlink or reflink between different volumes and suggests "one bind mount covering both". The mount is writable because the links are created there; that no library file is written comes down to the code's invariants ([03-seed-safety.md](03-seed-safety.md)), not to the mount. A link directory cannot be inside a library root: place it next to it, under the same parent.

The torrent client must read the torrent folder. It sees it under its own path: declare the `pathMappings` rule `{"from": "/media/links", "to": "<path seen by the client>"}`. With `linkType: symlink`, the link's target is an absolute path **of this container** (`/media/library/…`): the client must then see the library at the same path, otherwise the link is broken on its side. With a hardlink, the question does not arise.

Remote link folder (`sftp://<provider>/<absolute path>`): the links are created on the remote host, and the torrent client reads that folder either on that host (seedbox) or through a mount of the same storage. The rule translates the remote location to the client's view: `{"from": "sftp://seedbox/srv/links", "to": "/downloads/links"}`. The `from` side is compared as POSIX and case-sensitively, and only covers locations of the same provider; the `to` side stays the path seen by the client, never an `sftp://` location (refused at load time). With no applicable rule, Seed refuses (`client_path_unmapped`) instead of assuming the same path.

### cross-seed's `config.js`

Mount the **folder** that contains `config.js`, read-only, never the file alone: a single-file mount breaks when an editor replaces the file (new inode, the container keeps the old one). Then `CROSS_SEED_CONFIG=/cross-seed/config.js` (or `--cross-seed-config`).

Each `process.env.NAME` that this `config.js` references must also be provided to the Necromanciarr container (environment variable or line of `/data/.env`): the file is evaluated here, with these values, not with the cross-seed container's environment. The `localhost` in `config.js` designates the cross-seed container: store `crossSeedUrl` in the database (`http://cross-seed:2468`) to reach the daemon; the key imported from `config.js` stays in use unless `crossSeedApiKey` replaces it.

### `/data`

A volume name rather than a host folder: a new named volume takes on the image's `1000:1000` owner. A host folder must belong to the container's user. To put `.env` in it:

```
docker run --rm --user 1000:1000 -v necromanciarr-data:/data -v "$PWD":/src:ro \
  --entrypoint cp necromanciarr:dev /src/.env /data/
```

### Permissions

The container runs as `1000:1000`. For a library owned by another account, override `user: "<uid>:<gid>"` with the one that can read the library, write in the link directories and in `/data`. The torrent client must read the source files through the links: the library's permissions apply to it too (a hardlink keeps the file's owner and permissions). Torrent folders are created as `0755`.

## Example

Ready-to-copy file: [`compose.example.yaml`](../../../compose.example.yaml). `PUID` and `PGID` (in `.env` or the environment) set the container user; `./data` must belong to them, because a fresh named volume keeps the image's `1000:1000` owner. The token is generated on first start; add `CROSS_SEED_CONFIG` and the read-only cross-seed folder mount if needed.

```yaml
# Copier en compose.yaml, puis : docker compose up -d && docker compose logs necromanciarr
# Le jeton d'accès est généré au premier démarrage et affiché une seule fois dans ces logs : il crée le compte au premier écran.
services:
  necromanciarr:
    image: necromanciarr:dev # make docker-build
    container_name: necromanciarr
    restart: unless-stopped
    # Même UID:GID que le propriétaire de la bibliothèque (id -u / id -g sur l'hôte) : PUID=… PGID=… dans .env.
    user: "${PUID:-1000}:${PGID:-1000}"
    ports:
      # Derrière un proxy https : régler publicUrl (voir docs/reference/05-docker-and-volumes.md).
      - "127.0.0.1:8787:8787"
    volumes:
      # Dossier de l'hôte appartenant à PUID:PGID (mkdir data && chown PUID:PGID data) : il porte .env et la base.
      - ./data:/data
      # Bibliothèque ET dossiers de liens sous un seul montage, sinon un hardlink échoue (EXDEV).
      - /srv/storage:/media
```

Matching configuration, written to the database from the container; `radarr`, `sonarr` and `torrentClients` come from `config.js`:

```
docker compose exec necromanciarr necromanciarr config set libraryApi '"https://library.example.com"'
docker compose exec necromanciarr necromanciarr config set libraryRoots '["/media/library/movies", "/media/library/tv"]'
docker compose exec necromanciarr necromanciarr config item set linkDirs /media/links '{"path": "/media/links"}'
docker compose exec necromanciarr necromanciarr config set pathMappings '[{"from": "/media/links", "to": "/downloads/links"}]'
docker compose exec necromanciarr necromanciarr config set crossSeedUrl '"http://cross-seed:2468"'
docker compose exec -T necromanciarr necromanciarr config set crossSeedApiKey --value-stdin < cross-seed-key.json
docker compose restart necromanciarr
```

These writes go through the CLI: they do not reload a `serve` that is already running, hence the `restart`. Saved from the Configuration page, they reload without restarting the container. A `listen` changed from the interface does not follow the container's port publishing, and `healthcheck` probes the stored `listen`: when the reopening fails, the old port is still served while the probe targets the new one, and the container turns `unhealthy`.

`cross-seed-key.json` holds the JSON string `"dummy-api-key"`. `NECROMANCIARR_SECRET_KEY` (which seals `libraryApi`, `libraryToken` and `crossSeedApiKey`) goes in `/data/.env`; the provider token is entered in the `libraryToken` setting (`LIBRARY_PROVIDER_TOKEN` remains possible). The port is only published on the host's loopback: remote access goes through a reverse proxy (see [Behind an HTTPS proxy](#behind-an-https-proxy)) or a tunnel.

## Behind an HTTPS proxy

WebAuthn and `Secure` cookies require https. Put a proxy in front of the port published on `127.0.0.1`, then set `publicUrl` to the public https address and restart:

```
docker compose exec necromanciarr necromanciarr config set publicUrl '"https://necromanciarr.example.com"'
docker compose restart necromanciarr
```

- The application reads no `X-Forwarded-*`: `publicUrl` tells it that it is served over https, so `X-Forwarded-Proto` is unnecessary. Addresses in the logs and in the session list are the proxy's.
- The proxy forwards the path intact (`/api` included) and lets `Origin` and cookies through. In the image, which listens on `0.0.0.0`, no `Host` is checked. On a loopback listener, `Host` must be the listen address or the `publicUrl` host: keeping the original `Host` works.
- Writes coming from the browser carry `Origin: https://necromanciarr.example.com`; any other origin gets 403 `forbidden`.

Example for Caddy, to adapt (Caddy keeps the original `Host` and handles certificates):

```
necromanciarr.example.com {
    reverse_proxy 127.0.0.1:8787
}
```

On first launch, the access token appears in `docker compose logs necromanciarr`; it is used once, to create the account on the first screen, then refused. Access lost (password or key):

```
docker compose exec necromanciarr necromanciarr account reset --yes
```

The `.env` token then reopens the account creation, with no restart.

## Running a command in the container

The entry point is the binary: the argument is the subcommand.

```
docker compose exec necromanciarr necromanciarr verify
docker run --rm --user 1000:1000 -v necromanciarr-data:/data -v /srv/storage:/media \
  necromanciarr:dev doctor --json
```

Only `serve` requires `NECROMANCIARR_AUTH_TOKEN` outside loopback: a one-off command (`config check`, `doctor`, `scan`…) and `healthcheck` run without a token despite the image's `0.0.0.0:8787` listening. A provided token must always be at least 32 characters, whatever the command. Without a token, `doctor` flags the public listening through its `auth` check (`fail`).

A command launched in a second process shares the database and the stage lock with the server: if a stage is already running, it fails with `stage_running` (exit 1) instead of running concurrently. A throwaway `docker run` must mount the same volumes as the service, otherwise it sees an empty database and empty paths.

## rclone mount

A library on an rclone mount is read like a local folder. Notes for the host's mount:

- Mount with `--vfs-links` so that symlinks have a target; without it `doctor` reports "symlinks fail on this mount: restart rclone with --vfs-links". An rclone mount accepts neither hardlinks nor reflinks in practice (`doctor`'s probe decides): the link directories are not on this mount (see [06-limits-and-troubleshooting.md](06-limits-and-troubleshooting.md)).
- If rclone is restarted on the host, the container only sees the new mount if the bind mount propagates mounts (`bind.propagation: rslave` in Compose); otherwise restart the container.
- Start the process that carries the mount with `--rc --rc-addr :5572 --rc-user <utilisateur> --rc-pass <motdepasse>` and declare `fsProviders[].rc` towards `rclone:5572` on a private network: without rc, no fingerprint is available and deduplication rereads the files.
- rclone's VFS cache can make a modification date look like one returned by the storage: `doctor` writes it as advice.

## SFTP provider

An `fsProviders` entry of type `sftp` ([02-configuration.md](02-configuration.md)) needs no mount for the remote storage: only its trust and key files enter the container.

- Mount `known_hosts` and the private key read-only, for example `- /home/u/necromanciarr/ssh:/data/ssh:ro`, and declare `knownHosts: "/data/ssh/known_hosts"`, `identityFile: "/data/ssh/id_ed25519"` (paths as seen by the container). The key must be readable by user `1000:1000` and stay at `0600`.
- Filling `known_hosts` without `ssh-keyscan`: `docker compose run --rm necromanciarr sftp trust seedbox` prints the host key fingerprint without writing anything or authenticating; once compared with the server's one, run it again with `--yes`. The addition needs this folder mounted without `:ro` and `known_hosts` writable by `1000:1000` for the time of the command; put `:ro` back afterwards. Never from the web interface ([04-cli-and-web.md](04-cli-and-web.md)).
- The key passphrase or the password are entered with the element (`config item set fsProviders seedbox --element-stdin`) and sealed in the database: `NECROMANCIARR_SECRET_KEY` must be set.
- The host's SSH agent (`SSH_AUTH_SOCK`) is not forwarded to the container: `agent: true` requires mounting the socket and setting `SSH_AUTH_SOCK` yourself, which the image does not do. Prefer `identityFile`.
- Recommended: an SFTP account with no write access to the library (ACL, group, or a read-only mount on the server side), writing only in the link folder, as defence in depth: SFTP has no folder-relative open, so write confinement relies on path checks ("Remote writes" in [02-configuration.md](02-configuration.md)). It is not required; a `doctor` check will report it.
- The database (`--db-path`) stays in `/data`, never on the SFTP server.
- Windows SFTP servers: not supported.
- `necromanciarr doctor` checks every provider: `sftp:<name>` (connection, host key, Windows server refused), `sftp-library:<name>` (readable root, media in the first 2000 entries, `library_maybe_writable` warning when modes and owners suggest the account can write, never by a write attempt) and `sftp-exec:<name>` (remote commands), then `link-feasibility` and `path-mappings` for remote link folders ([06-limits-and-troubleshooting.md](06-limits-and-troubleshooting.md)).

### Restricted account and remote commands

`exec` (`auto` by default, `off`, `required`) controls the read-only remote commands (`stat`, `sha1sum`, `md5sum`) the tool sends through `ssh exec` on the same connection; nothing is ever written or linked through exec.

- `auto`: at the first write root of a session (the link folder), the probe checks the login shell and the programs, then compares `stat` with SFTP on its own probe files (size, date within one second, non-zero inode, a hard link seen as one file with at least two links, the folder with another inode) and `sha1sum`, `md5sum` on the byte it has just written. The probe never reads nor touches a library path. When everything agrees: remote file identity (`RemoteStat`) and hashes computed by the host (`RemoteHash`). An identity is trusted only on the device the probe validated (a library mounted on another file system stays without remote inode) and it is read again at each use (one exec session per file, never cached). Otherwise (refusal, missing program, non-GNU coreutils, inconsistent answer): SFTP only and a single `remote_exec_unavailable` warning per volume and per session.
- `off`: no command, no warning. `required`: a failed probe refuses the volume's write roots (`remote_exec_required`); Link keeps the proposal for the next run, dedupe makes it not applicable.
- What is lost without exec: no remote inode (repair `inode` unavailable, a file is never "already linked"), no remote hash (dedupe reads both files in full over SFTP, at the account's bandwidth, `warning.dedupe.full_remote_read`).
- With exec: the hash is computed on the host (the server reads each file once, under `nice` and `ionice` when present; `remote_hash_bytes` announces the volume). A remote inode is only compared with another inode of the same volume, never with a local file or another provider; it never proves a link (`identity_unproven`, no `skip_checking`) and a repair found by remote inode is proposed, never applied automatically.
- A command that fails after a successful probe (vanished file, timeout) gives `remote_exec_failed` for that item, read again over SFTP; dedupe `verify: auto` then moves to a full read, never to samples.
- Recommended account: read-only on the library, writing only in the link folder, and a dedicated key bound by a forced guard command in `authorized_keys`: [remote-command-guard.sh](../remote-command-guard.sh) (installation at the top of the script, checked by `shellcheck`). It lets through only the SFTP server and the exact lines of the table, which `necromanciarr volumes commands <name>` also writes, one per line and as they are, tabs included (same list in the Volumes tab). `volumes probe <name>` runs the probe again after a server-side change, and `volumes list` shows the capabilities found.
