# ota

**Over-the-air updates for Go programs: signed in CI, proven on the machine, rolled back on failure.**

Your release pipeline signs the update. The machine verifies it, streams it,
swaps the binary atomically, and keeps the new version only after it proves it
is healthy. If anything fails, including a power cut halfway through, the
machine is left running the version it had before.

<img src="docs/scenes/ota-update.gif" width="100%" alt="CI signs an offer; four machines verify, download, swap and run the health gate; three commit 1.8.0 and one fails its gate and rolls back to 1.7.2">

```
offer ─▶ verify signature ─▶ download (resumable, hashed) ─▶ swap ─▶ restart ─▶ health gate ─▶ commit
                                                                                         └──▶ roll back
```

- **The server holds no signing key.** The publisher signs offers in CI. The
  server only chooses which signed offer each machine sees, so a compromised
  server cannot install anything the publisher did not sign.
- **One binary.** Updating needs no second program to ship or manage: the
  updater lives inside the program it updates.
- **No dependencies.** The core modules use only the standard library, and
  pure Go (no CGo) on Linux, macOS and Windows.

## Status

Alpha (`0.0.x`): the API and the on-disk state may change between any two
releases, so pin an exact version. What holds regardless: the core modules
take no third-party dependencies (a test fails otherwise), and the
fault-injection suite below runs on every change.

## What it does

Tested end to end by suites that run real binaries: a fault-injection run
kills the updater at every step, and the launcher and CLI suites exercise
every hand-off.

- **Client:** check, verify, resumable streamed download, atomic swap with
  crash repair, health-gated commit and rollback, and a durable outbox for
  reports.
- **Signatures:** Sigstore/cosign (keyless, verified offline against a
  pinned root and signer identity) or pinned ed25519 keys. The trust root can
  be rotated through a signed offer.
- **Publishing:** `ota offer` builds the offer from goreleaser output. See
  [docs/goreleaser.md](docs/goreleaser.md). A data program (a model, a
  bundle) is one file on every platform:
  `ota offer -data model.gguf -program <name> -version <semver> -out offer.json`
  writes one `os: any`, `arch: any` artifact, hashed by streaming. Sign it as
  you sign a binary offer.
- **Server:**
  - Intake from GitHub Releases or a static index; offers are verified at
    intake too.
  - Channels, staged rollouts with stable buckets, per-client pins, and a
    host `Targeter`.
  - Automatic halt on a failure rate.
  - An admin API that exists only when you give it an authorizer.
- **Restarts:** re-exec, in-place service restart, side-by-side (blue/green)
  services, or a resident launcher (`run`) that supervises the program and
  moves itself onto the new version without restarting it.
- **Your binary's CLI:** `update` (with stable exit codes) and `run`, mounted
  as subcommands.
- **Host hooks:** approve, defer or refuse an offer; drain before the swap;
  reorder the update's steps.
- **OpenTelemetry:** metrics and traces through an optional add-on module.

## Modules

Each is its own Go module, so you take on only the dependencies you use.

| Module | What it is | Third-party deps |
|---|---|---|
| `github.com/ArmornetIO/ota` | client, server, update policy, restart strategies, health gate | none |
| [`github.com/ArmornetIO/ota/lifecycle`](lifecycle/) | ordered start/stop hooks with rollback | none |
| [`github.com/ArmornetIO/ota/service`](service/) | register a program with systemd, launchd or Windows Task Scheduler | none |
| `github.com/ArmornetIO/ota/verify/sigstore` | Sigstore verification | sigstore-go |
| `github.com/ArmornetIO/ota/server/source/github` | release intake from GitHub Releases | go-github |
| `github.com/ArmornetIO/ota/otel` | OpenTelemetry metrics and traces | OpenTelemetry |
| `github.com/ArmornetIO/ota/cmd/ota` | standalone server (`ota serve`) and publisher CLI (`ota offer`) | the above |

Every module needs Go 1.27 or newer. A test holds the core modules to the
standard library.

## Using it

### In your program

Call `Boot` first thing in `main`. It finishes anything a previous run left
behind: it repairs an interrupted swap, rolls back a version that kept
crashing, and starts the health gate for a version on its first run. Then
decide when to look for updates: `Watch` checks on an interval, and
`CheckAndUpdate` checks once. `ota` never schedules anything on its own.

```go
// Both are stamped into the binary at build time with -ldflags -X. Pinning the
// publisher's key here means a compromised update server can withhold a
// release but never forge one.
var (
	version      = "dev"
	publisherKey = ""
)

func main() {
	ctx := context.Background()

	updater, err := newUpdater()
	if err != nil {
		log.Fatal(err)
	}

	// First thing, before any real work: finish a swap a power cut
	// interrupted, roll back a version that kept crashing, or start the health
	// gate for a version on its first run.
	if _, err := updater.Boot(ctx); err != nil {
		log.Fatal(err)
	}

	// When an update applies, this process becomes the new version and Watch
	// never returns. The new version's Boot decides whether it stays.
	go updater.Watch(ctx, time.Hour, nil)

	serve()
}

func newUpdater() (*client.Client, error) {
	key, err := base64.StdEncoding.DecodeString(publisherKey)
	if err != nil {
		return nil, fmt.Errorf("publisher key: %w", err)
	}
	verifier, err := ed25519.New(key)
	if err != nil {
		return nil, err
	}
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}

	return client.New(
		client.WithProgram("myapp"),
		client.WithVersion(version),
		client.WithClientID(host),
		client.WithTransport(&client.HTTPTransport{BaseURL: "https://updates.example.com"}),
		client.WithVerifier(verifier),
		client.WithHealth(health.ProbeURL("http://127.0.0.1:8080/healthz")),
	)
}
```

`WithVerifier` is required and has no default, so a program can't ship
unverified by omission. [`examples/hello`](examples/hello) is this program,
complete, with a walkthrough that publishes 1.1.0 and watches a device
running 1.0.0 become it.

### Proving the new version is healthy

A new version is kept only after the health gate commits it:

- **In-process status:** `health.StatusFunc(func() string { ... })` returning
  one of the OpenTelemetry Collector status values (`Starting`, `OK`,
  `RecoverableError`, `PermanentError`, `FatalError`, `Stopping`, `Stopped`).
- **A local URL:** `health.ProbeURL(url)`. A 2xx means OK and a 503 means
  Starting. A JSON body with a `status` field in the vocabulary above takes
  precedence over the status code.
- **Explicitly:** `health.CommitOnly()` (the default) plus a call to
  `c.Commit()` once your program knows it is working.

The gate commits after `WithSteadyWindow` (default 30s) of continuous OK. It rolls
back on `FatalError`, on a missed `WithCommitDeadline` (default 5m), or after
`WithMaxAttempts` starts that never committed (default 3), which catches crash
loops.

### Letting the host decide when

`client.WithBeforeApply` answers each verified offer with `ota.ApplyNow()`,
`ota.DeferUntil(t, reason)` or `ota.RefuseOffer(reason)`. If you want a
person to approve, ask them inside the hook; `ota` never draws a UI.
`client.WithDrain` runs before the swap with a deadline so your program can shut
down gracefully. If it overruns, the attempt is abandoned rather than forced.

A read-only install (a hardened container, a package manager's tree) can never
replace itself; `client.CanReplace(bin)` says so before you start `Watch`.

### Binaries that carry no version

If you build once and let the release name the build later, the binary cannot
know its version from a stamp. `client.VersionsFor(bin, program)` keeps a
digest→version map beside it instead: `Lookup(digest)` reads it (use
`client.SHA256File` for the digest), `BeforeApply()` is a `WithBeforeApply`
hook that records the incoming binary's version before the swap, and
`client.Identify` names a fresh install whose digest a verified offer carries.
A binary no offer names is `client.ErrUnknownBinary` and must not update.

### From the command line, in your own binary

```go
if len(os.Args) > 1 {
	if run, ok := cli.Commands(loadConfig)[os.Args[1]]; ok {
		os.Exit(run(os.Args[2:]))
	}
}
```

`loadConfig` returns a `cli.Config` holding the program's client options. It
runs only when an ota command does, so the rest of the program never pays for
it.

- `myapp update` checks and applies once. It never restarts itself. If a
  launcher runs the program, it asks the launcher to restart onto the new
  version. Otherwise, if the program is a registered service, it restarts the
  service. Otherwise it leaves the update installed for the next start and
  exits 60. It then waits for the new version's verdict.
- `myapp run -- serve` runs `myapp serve` as a child and keeps it running.
  Crashes are restarted with backoff unless a service manager already does
  that. Updates restart the child, and after a commit the launcher re-execs
  itself onto the new version while keeping the child running.

| Exit | Meaning |
|---|---|
| 0 | up to date, or updated and committed |
| 10 | deferred or refused by your `BeforeApply` hook |
| 11 | your `Drain` hook overran its deadline; nothing swapped |
| 20 | offer refused (signature, replay, expiry, channel, downgrade) |
| 30 | download failed |
| 40 | installed, then rolled back |
| 50 | another update is in progress |
| 60 | installed; applies on the program's next start |

### Choosing how the new version starts

`client.WithRestarter`:

- `restart.SelfExec()`: the default. Replaces the process in place.
- `restart.ServiceInPlace(spec, nil)`: swaps under a registered service and
  restarts it.
- `restart.ServiceBlueGreen(...)`: installs each version side by side as its
  own service and switches only after the new one is healthy. The program must
  allow port sharing (`SO_REUSEPORT`) for zero downtime.
- Under `run`, the child strategy is chosen automatically.

Every strategy is a chain of named lifecycle steps. `client.WithEditChain` lets
you insert, remove or reorder them.

### Serving updates

An update server that follows a release index and rolls each new stable
release out to every machine:

```go
updates, err := server.New(server.Options{
	Store:          server.NewMemStore(),
	Blobs:          server.FSBlobStore{Dir: "/var/lib/ota/blobs"},
	Source:         &httpindex.Source{URL: "https://releases.example.com/index.json"},
	Verifier:       verifier, // the key the machines pin: a bad offer stops at intake
	FollowChannels: []string{"stable"},
	Authorize:      bearer(os.Getenv("OTA_TOKEN")),
})
if err != nil {
	log.Fatal(err)
}

// Pull what is published now. Call Ingest again whenever a release lands.
if _, err := updates.Ingest(ctx); err != nil {
	log.Fatal(err)
}

srv := &http.Server{
	Addr:    ":8080",
	Handler: updates.Handler(),
	// No ReadTimeout or WriteTimeout: a download is one long stream.
	ReadHeaderTimeout: 10 * time.Second,
}
log.Fatal(srv.ListenAndServe())
```

`Authorize` is nil only behind a host that already authenticates. `bearer` is
a few lines of `subtle.ConstantTimeCompare`, shown in full with the other
examples in [`client`](client/example_test.go), [`cli`](cli/example_test.go)
and [`server`](server/example_test.go). Those files compile, so the code
in this README stays in step with the API.

The handler is a plain `http.Handler`: mount it on your own router, or behind
`http.StripPrefix`. It serves `POST /v1/check`, `GET /v1/artifacts/{sha256}`
(with resumable Range requests, and gzip when the whole file is requested) and
`POST /v1/reports`.

**Artifacts:** `FSBlobStore` keeps them on disk; `NewMemBlobStore(capBytes)`
keeps them gzipped in memory with LRU eviction, for a host with no volume.
Either is a cache: a blob is named by its hash and can be fetched again.

**Install downloads:** `NewMirror(tag, source, blobs, verifier, log)` serves
one release's archives by asset name (`Serve`) for an install script that
cannot reach a private repo. Only names in the release's signed
`checksums.txt` resolve, and their bytes are fetched on first request.
`LatestTag` follows the newest release.

**Rollouts:** nothing is offered until a rollout, a pin or your `Targeter`
chooses a version, and each can only choose among offers the publisher signed.
With `AuthorizeAdmin` set, `/v1/admin/*` lists releases, triggers intake,
accepts a signed offer upload, sets rollouts and pins, and shows what every
client runs.

**Client IDs:** if your `Authorize` returns a client id, it replaces the id in
the request body, so one client cannot check or report as another.

**Update policy:** after a `Targeter` and any pin, each check follows the
client's policy (package `policy`), which has two settings:

| Setting | Values |
|---|---|
| Track: which version | `stable` or `beta` (that channel's rollout, so halts apply; beta falls back to stable while stable is newer), or `pin` with a version (older only once an offer marked `downgrade` signs it) |
| Install: when it goes on | `auto`; `security` (releases whose offer is marked `"security": true` install, the rest wait); `manual` (everything waits) |

A policy is stored per scope, `client:<id>` or `group:<id>`, and each setting
is taken from the most specific scope that sets it, else from
`Options.DefaultPolicy`. `Options.GroupOf` names a client's group from its
authenticated id. A version held back by Install waits until an admin
approves it for the client or its group (`Server.Approve`, "update now").
`SetPolicy`, `ClearPolicy` and `Approve` record who changed what in an
append-only history (`PolicyChanges`), and `Statuses` reports each client's
running, offered and waiting version with its effective policy. The admin API
serves the same under `/v1/admin/policies/{scope}` and
`/v1/admin/policy-changes`.

**Following releases:** with `Options.FollowChannels`, a newly ingested offer
that lists a followed channel and is the most recently issued one to do so
moves that channel's rollout to its version at 100%, unless the rollout is
halted. A rollback re-signed for the channel moves it back.

**Check now:** `Options.Notify(ctx, scope)` is called after an ingest that
added an offer (scope `""`), and after a policy change or approval (that
scope). Carry it to your clients however they are connected and have them
call `Client.Watch`, which checks on an interval (plus up to a sixth of it at
random) and whenever its channel fires.

**Standalone:** `ota serve` runs the same server on its own (see `ota serve -h`). If you run your own `http.Server`, set
`ReadHeaderTimeout` but not `ReadTimeout`/`WriteTimeout`: artifact downloads
are long-lived streams.

## The offer

An offer is a small JSON document, signed by the publisher over its **exact
bytes**. The client verifies it before parsing anything, so there is no
canonical form to get wrong.

```json
{
  "schema": "ota.offer/v1",
  "program": "myapp",
  "version": "1.8.0",
  "issued_at": 1789776000000,
  "channels": ["stable"],
  "artifacts": [
    { "os": "linux", "arch": "amd64", "sha256": "9f2c…", "size": 48213504,
      "urls": ["https://mirror.example.com/myapp_linux_amd64"] }
  ]
}
```

A client refuses an offer when any of these hold:

- The signature fails.
- It is for another program.
- `issued_at` is not newer than the last offer it acted on (replay).
- `issued_at` is too far in the future (5-minute tolerance).
- It has expired (`expires_at`, optional).
- It excludes the client's channel.
- It names an older version without `"downgrade": true`.
- It has no artifact for the client's OS and architecture.

A deliberate rollback is a new signed offer naming the older version.

## Security model

<img src="docs/scenes/ota-forged-offer.gif" width="100%" alt="An attacker takes the update server and serves a forged offer, then replays an old signed one; every machine refuses both with exit 20 and stays on 1.8.0">

- **The publisher signs offers; nothing else can.** A compromised release
  server can withhold offers, but it cannot forge one, and it cannot replay an
  old one: each machine remembers the newest offer it acted on.
- **Accepted risk:** with `expires_at` unset (the default), a compromised
  server can hide newer releases and keep machines on an older signed version.
  Set an expiry and re-sign on a schedule if that matters to you.
- **Downloads are checked against the signed size and SHA-256** as they stream
  and again over the whole file, including after a resume. So a mirror, a
  proxy or a tampered partial file can only make an update fail, never install
  the wrong bytes.
- **Mirror URLs must be `https`.** Plain `http` is allowed only for localhost.

## On disk

State lives next to the binary, in `<dir>/.ota/<binary-name>/` (mode 0700).
Keeping it on the same filesystem makes the swap a single atomic rename, and
two programs installed in the same directory never share state.

| File | Purpose |
|---|---|
| `lock` | Single-updater lock; the OS releases it if the process dies |
| `state.json` | Last accepted offer (the replay floor), running version |
| `pending.json` | An update awaiting its health gate |
| `prev` | The previous binary, kept until commit |
| `.ota-*.part`, `download.json` | A resumable partial download |
| `<dir>/.ota/<program>-versions.json` | Digest→version map, when you use `client.Versions` |

Temp files are created exclusively with mode 0600. Leftovers from crashed runs
are removed at the next `Boot`, but only while holding the lock.

## Platforms

Linux, macOS and Windows, pure Go. On Windows a running `.exe` cannot be
overwritten, so the swap renames it aside first. The displaced file is removed
at the next start, and a crash between the two renames is repaired at boot.

## Development

```sh
go test ./...                 # needs to open localhost listeners
go test ./... -short          # skips the suites that build binaries
```

The fault-injection suite (`client/faults_test.go`) builds `testdata/sampleapp`
twice, as v1 and v2, and kills the updater at every step using the `otatest`
build tag. Without that tag the kill hooks compile to nothing, so no shipped
binary can be made to exit by an environment variable.

Each module has its own `go.mod`, so `go test ./...` at the root covers only
the core; `.github/workflows/ci.yml` lists all six. Build the `ota` command
from a clone (`cd cmd/ota && go build .`): it resolves its sibling modules
from the tree, so `go install …@version` refuses it.

The GIFs in this README are scenes from
[Showcase](https://github.com/ArmornetIO/showcase), filmed frame by frame by its
`npm run record:scenes`. The terminal text in them is what `ota` prints.

## License

Apache-2.0. See [LICENSE](LICENSE).
