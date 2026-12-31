# platformkit

The shared plumbing every platform app is built from, so a rule is written
once and holds everywhere. A Go module of twelve packages:

| Package | What it does |
| --- | --- |
| `door` | Reads the person the front door signed in (`X-Forwarded-Email`, `X-Forwarded-Groups`) and gates each route on the app's roles. A role is the bare role: the door sends `Admin` for the app role `annals.Admin`, and `NewGate` refuses a role with the app's part still on it. Also `SameOrigin` for changes. |
| `guard` | Stands in front of a port and shuts it by default. Every route of its `Mux` is refused to whoever does not say who they are, before the route runs, unless `Config.Public` names it with why; a public door that is no route stops the start. A port is for `People` (the front door's headers) or `Machines` (a key, which the route's own gate still judges). It counts `<service>.auth` by `door` and `outcome` (`ok`, `refused`, `denied`) and `<service>.abuse.suspected` by `kind`: `keys`, many different unknown keys from one address or from everywhere, and `doors`, one known caller refused far and wide. A route that reads a key from a place of its own calls `guard.UnknownKey` when nobody was given it, so guesses there count too. It blocks nobody. On a people's port it also refuses a change another site sent, and says who may frame the pages. `guardtest.Shut` is the one test a member writes: it asks for every route as a stranger. |
| `telemetry` | The telemetry standard in one call: `Setup` installs OTLP traces and metrics when `OTEL_EXPORTER_OTLP_ENDPOINT` is set, `<service>.build_info`, and `process.cpu.time` and `process.memory.usage`. `NewLogger` writes JSON lines with `trace_id`. `Handler` serves a port with a span and `http.server.request.duration` per route; `Client` makes outbound calls client spans, and keeps `IdlePerHost` idle connections to each host so parallel calls reuse them. |
| `faro` | The browser relay, `POST /api/telemetry`: caps a batch at 256 KB, names the app `<service>-web`, stamps the person a gate admitted or removes any user, relays with the key, and counts `<service>.browser.batches` by outcome. |
| `orrery` | The catalog hub's client for apps, pushers, runners, and shell jobs: paged reads with filters and typed field readers (`Record`), writes with retries (`Put`, `Patch`, `Delete`), snapshot and incremental runs, blueprint offers, catalog files, heartbeats, action run reports, and custom icons (`PutIcon`, `Icon`). A refusal is an `APIError`, with `Index` when the hub names the batch item it refused. For a product that works for people: `RunAction` asks for a run in a person's name, `TargetsFor` reads where a person may ask, and `Tools` and `CallTool` list and call lent tools; a tool call is sent once and waits as long as its context allows. An app does not describe itself through it: Muster reads each repository's `orrery.yaml` and writes the service. |
| `annals` | Annals' event contract in Go (types, limits, `Validate`) and a client that validates before it posts, and reads. A `change.stated` record keeps the whole statement: its `statement` part holds the key, the writer, every thing (the items are only the first 100), the artifact, and the unknown parts, each effect its claim's rule and version, and `StatementOf` rebuilds the statement from the record. The client reads: `Proof` reads what the watch saw for one effect kind, blueprint, and path, by key; `Events` reads a page of records and `EachEvent` every page. A nil client posts nothing, and its reads answer `ErrNoClient`. |
| `dispatch` | The incident desk's client for a product: `Send` an event to people, groups, or chains, `DeclareKinds` so people can choose how each kind reaches them, `RecordChange` (its service, the catalog things it touched, its run, and its record), `Heartbeat`, `OpenIncidents`, `OpenIncident`, and `OnCall`. A nil client sends and reads nothing. |
| `device` | The device door for routes a device posts to. Checks the `Authorization: Device <JWS>` assertion a device signs with its own key: the chain to the estate's device authority for client authentication, validity, revocation by each certificate's CRL distribution point, the audience, method, address, body hash, and life, and a replay cache of `jti`. Names the device and its person from the certificate. `device/devicetest` mints an authority, device certificates, and revocation lists in memory, and signs assertions. |
| `change` | The change statement, the suite's one shape for a change to a live thing: who asks, what it touches, the digest of the exact artifact, where it runs, and its predicted effects. `Validate` refuses a value, a secret, or an email outside a person field; `Digest` is the statement's identity (RFC 8785 over it, empty values left out); `Diff` names what differs when the applier recomputes it. The base effect kinds in two families (exposure: `opens`, `grants`, `loses`, `costs`; disruption: `stops`, `cuts`), and an estate's own kinds from a file of kinds (`LoadKinds`) or from the kinds list of its gate pack (`PackKinds`). The change events (`Stated`, `Routed`, `Decided`, `Ended`, `Observed`, and `Written`, a write an activity log recorded, which names the change it matched or none when nobody stated it) with `Decode`, all named in `Events`. `Ref.Validate`, `EventRef.Validate`, `Writer.Validate`, `Artifact.Validate`, `Unknown.Validate`, and `Plain` check a thing, an event, or a part of a statement named outside one; `ValidateRoute`, `Draft.Validate`, and `Judge.Validate` check a judge's answer before any event carries it. `change/schema` is the same contract as JSON Schema for any other language, held to the Go validator by worked examples. |
| `agent` | Names the coding agent a command runs under (`Name`, given `os.Getenv`), from the variables each agent sets for the commands it starts, and `""` for a person at their own keyboard. A command that asks a hub in a person's name sends it in `Header` (`x-orrery-agent`), so the ask shows the agent beside the person. It is a label, never proof: grant nothing on it. |
| `pagetops` | Holds the top of every page (Orchard decision 4030): what a page is for starts in the top third of the screen, under at most three lines (a title, a line of facts, a line of controls) and one alert of one line. A member lists its pages in `page-tops.json`, each with what it is for and the CSS selector where that starts, and one test (`Check`) opens every page on its test server in the headless Chrome already on the machine, at 1280x800 and 390x844. It fails when a page has more above its part than the list says, when the part starts with other words, when it starts too low, and when a route or a view is not listed. `Write` adds a new page to the list and lowers a count, and never raises one. A page over the limit names the work that will fix it in `owed`. `cmd/pagetops` is the same check for a member whose server is not Go. |
| `events` | The suite's one shape for an event on an estate's broker (Orchard decisions 1004 and 1008): a CloudEvents 1.0 event in structured JSON. `New` puts the suite's fields (actor, authority, cause, effects) both in extension attributes a broker can filter on and under `suite` in the data; `Parse` reads any CloudEvents 1.0 event, a cloud's own change events included, and refuses one that is not. A `Receiver` takes events from a `Source` and hands each, once, to the handler for its type. The only handler is `Reread`: it reads the thing the event names again from its source, then acts on what it read, never on the event's text alone. Keys are kept in a `MemoryStore` or a `SQLStore` (Postgres or SQLite) in the member's own database, and `<service>.events.received` counts each delivery by type and outcome. `events/servicebus` is the Azure Service Bus source, signed in with the member's workload identity. |

## Use

An app takes a release by its tag:

```bash
go get github.com/orchard-suite/platformkit/v3@vX.Y.Z
```

It comes from Go's module proxy, like any public module. Nothing vendors
it, and no build needs a key for it (Orchard decision ORC-5001).

```go
shutdown, err := telemetry.Setup(ctx, "myapp", version)
log := telemetry.NewLogger(os.Stdout, "myapp", version, telemetry.ParseLevel(os.Getenv("LOG_LEVEL")))
gate, err := door.NewGate(log, "Reader", "Admin")
relay, err := faro.NewRelay(faro.Config{Service: "myapp", Version: version, URL: os.Getenv("FARO_URL"), Key: os.Getenv("FARO_API_KEY")}, log)

mux := guard.NewMux()
mux.HandleFunc("GET /healthz", healthz)
mux.Handle("GET /{$}", gate.Func(page))
mux.Handle("POST /api/telemetry", gate.Wrap(relay))
port, err := guard.New(mux, guard.Config{Service: "myapp", Kind: guard.People, Public: []guard.Door{
	{Pattern: "GET /healthz", Why: "the platform asks whether the process answers"},
}}, log)
http.ListenAndServe(":8080", telemetry.Handler(port, "session"))
```

A test holds the port shut, over every route it has:

```go
func TestThePortIsShut(t *testing.T) { guardtest.Shut(t, newPort(t)) }
```

An alert reads the counts under the same names in every member:
`<service>_abuse_suspected_total` above zero, and a rise of
`<service>_auth_total{outcome="refused"}`.

Inside a gated handler, `door.From(r.Context())` is the person, and
`Has("Admin")` asks for a role.

A member that takes posts from devices puts the device door in front of
those routes. The roots are the estate's device authority, from a PEM file
the estate mounts:

```go
roots := x509.NewCertPool()
roots.AppendCertsFromPEM(pem)
devices, err := device.New(device.Config{Audience: "https://muster.example.com", Roots: roots}, log)
mux.Handle("POST /tender/v1/readers/muster", devices.Wrap(post))
```

Inside the handler, `device.From(r.Context())` is the device: its `ID`,
`Name`, `Person`, `Serial`, `Fingerprint`, and `NotAfter`. The body is the
exact bytes the device signed. A device signs with `device.Sign(req, key,
chain, audience)`; the package doc lists every check and the values
`DeviceFrom` and `PersonFrom` take.

A member that takes events from the estate's broker reads each thing again
before it acts:

```go
cred, err := azidentity.NewWorkloadIdentityCredential(nil)
src, err := servicebus.Open(servicebus.Config{Namespace: "acme-events", Topic: "estate.azure", Subscription: "myapp"}, cred)
store, err := events.NewSQLStore(ctx, db, events.SQLite, "")
recv, err := events.NewReceiver(events.Config{Service: "myapp", Source: src, Store: store, Log: log})
recv.Handle("Microsoft.KeyVault.SecretNewVersionCreated", events.Reread(readSecret, renew))
go recv.Run(ctx)
```

An app does not describe itself to Orrery at runtime. Its `orrery.yaml`
stays at the repository root, and Muster, the forge reader, reads it from
the repository and writes the service, its APIs, and its logo to the
catalog. An estate lists only services from repositories it reads.

The client reads and writes icons directly. `PutIcon(ctx, name,
contentType, data)` creates or replaces a custom icon with a token that
may write entities. `Icon(ctx, name, etag)` reads the custom icon, else the
built-in brand file of that name, as an `Image` (`Type`, `Data`, `ETag`,
`NotModified`). Pass the last `ETag` to revalidate: an unchanged icon comes
back with `NotModified` set and no data. A name the hub has no file for is
`ErrIconNotFound`. `IconFor(ctx, name, theme, etag)` reads the copy drawn for a
theme: `ThemeLight` keeps a black brand mark dark for a light background,
where `Icon` gives the hub's default, the same mark in light ink.
