# Venom

Declarative CLI generation for Go. Write functions, get commands.


```go
package main

import (
	"context"
	"fmt"

	"github.com/shakefu/venom"
)

//go:generate venom generate

// @cmd starts the HTTP server
func serve(
	ctx context.Context,
	port int,    // @short p @default 8080 @desc "port to listen on"
	host string, // @default localhost @desc "host to bind"
) error {
	fmt.Printf("Listening on %s:%d\n", host, port)
	return nil
}

// @cmd initialize a new project
func initProject(
	ctx context.Context,
	dir string, // @default . @desc "directory to initialize"
) error {
	fmt.Printf("Initializing project in %s\n", dir)
	return nil
}

// @cmd show version information
func version(ctx context.Context) error {
	fmt.Println("venom-example v0.1.0")
	return nil
}

func main() {
	venom.Execute(serve, initProject, version)
}
```

That's it. No structs, no builders, no boilerplate. Run `go generate` and you get:

![Venom styled help output](docs/venom-example.jpeg)

```
$ venom-example --help

  USAGE

    venom-example [command] [--flags]

  COMMANDS

    completion [command]    Generate the autocompletion script for the specified shell
    help [command]          Help about any command
    init-project [--flags]  Initialize a new project
    serve [--flags]         Starts the HTTP server
    version                 Show version information

  FLAGS

    -h --help               Help for venom-example
    -v --version            Version for venom-example
```

```
$ venom-example serve -p 3000 --host 0.0.0.0
Listening on 0.0.0.0:3000
```

## How it works

1. Write plain Go functions with annotations in comments
2. Add `//go:generate venom generate` to your package
3. Run `go generate` to produce registration code
4. Call `venom.Execute(...)` in main

Functions become commands. Parameters become flags. Parameters annotated with `@arg` become positional arguments. Annotations control the CLI behavior:

| Annotation | Where | Example |
|------------|-------|---------|
| `@cmd` | Function doc comment | `// @cmd starts the server` |
| `@desc` | Parameter comment | `// @desc "port to listen on"` |
| `@default` | Parameter comment | `// @default 8080` |
| `@short` | Parameter comment | `// @short p` |
| `@required` | Parameter comment | `// @required` |
| `@arg` | Parameter comment | `// @arg` |
| `@secret` | Parameter comment | `// @secret` (see [Secrets](#secrets)) |

<!-- AI-GENERATED -->
## Supported parameter types

| Go type | Flag example | Default parsing |
|---------|-------------|-----------------|
| `string` | `--host localhost` | Bare string |
| `int` | `--port 8080` | `strconv.Atoi` |
| `int64` | `--size 1024` | `strconv.ParseInt` |
| `float64` | `--rate 0.5` | `strconv.ParseFloat` |
| `bool` | `--verbose` | `"true"` / `"false"` |
| `[]string` | `--tags a,b,c` | Comma-separated |
| `time.Duration` | `--timeout 30s` | `time.ParseDuration` |

`venom generate` rejects any other parameter type with an error naming the function, the parameter and the type. A named type is compared as written, so `type Level int` is not `int`.
Positional arguments (`@arg`) support the same types, with variadic args restricted to `[]string`. A Go variadic parameter `...string` is the same thing as `[]string`, as a flag or as the variadic `@arg`.
A `@required` `[]string` flag must be set by the flag, the environment or config; when no source supplies it, the command fails with `required flag "<name>" not set`.
<!-- /AI-GENERATED -->

## Naming conventions

Venom derives CLI names from Go names automatically:

| Go function | Command |
|-------------|---------|
| `serve` | `serve` |
| `initProject` | `init-project` |
| `serve_tls` | `serve tls` (subcommand) |

| Go parameter | Flag |
|--------------|------|
| `port` | `--port` |
| `serverPort` | `--server-port` |
| `useHTTPS` | `--use-https` |

## Configuration resolution

Flag values are resolved from multiple sources in priority order:

1. **CLI flag** — `--port 3000`
2. **Environment variable** — `VENOM_EXAMPLE_PORT=3000`
3. **Config file** — `.venom-example` (YAML, TOML, or JSON)
4. **Dynamic source** — key `venom-example.port`, only when the app has a `venom.Source` (see [Dynamic source](#dynamic-source))
5. **Default** — `@default` annotation value
6. **Zero value** — type default (`0`, `""`, `false`)

The function gets a plain value, read once when the command starts. An
environment, config-file or extension value of an `int`, `int64`, `float64`,
`bool` or `time.Duration` parameter converts strictly, as a setting's does:
`MYAPP_PORT=many`, `0x10`, `port: 1.5` or a duration without a unit fails the
command with `venom: flag "port": …` instead of reaching the function as
zero (an empty value counted as set by `WithAllowEmptyEnv` is zero). Strings
and `[]string` are read as viper reads them. With a
`Source` attached, a parameter that no flag, environment variable or config
file sets is looked up under `<app>.<flag>`, the key derivation settings use
(`WithSourcePrefix` applies; `""` reads the bare flag name). Commands with a
same-named parameter share the key, as they share the environment variable.
The value comes from the source's cache and converts strictly, like a
setting's. A key the source lacks falls through to `@default`; a value that
does not convert logs one warning (the value redacted for `@secret`) and falls
through to `@default` without failing the command, though `@required` still
judges the fallback. A non-zero source value satisfies `@required`. Only the
executing command's parameters are looked up, never for `--help`,
`--version`, `help`, `completion` or `man`. Source values live for one
dispatch and are never written into viper, so a value written with `Set` or
`SetDefault` (by a `WithViper` extension, or on the viper instance `Build`
returns) outranks the source. Apps that attached a `Source` before v0.7.0 saw
it reach settings only; their command parameters now read it too.

For a value that a running command follows as the source changes, declare the
parameter as a [live parameter](#live-parameters) instead.

> **Note:** Positional arguments (`@arg`) resolve from the command line only. They do not participate in environment variable, config file, dynamic source, or default resolution (except `@default` for optional args).

<!-- AI-GENERATED -->
Environment variables are formed from the app name prefix and the flag name in
SCREAMING_SNAKE_CASE. Hyphens in flag names become underscores:

| Flag | Environment variable |
|------|---------------------|
| `--port` | `VENOM_EXAMPLE_PORT` |
| `--server-port` | `VENOM_EXAMPLE_SERVER_PORT` |

Config files use the kebab-case flag name directly as the key. Venom
searches for a file named `.<appName>` (e.g. `.venom-example.yaml`) in `.` and
`$HOME` by default. Example `.venom-example.yaml`:

```yaml
port: 3000
host: 0.0.0.0
server-port: 9090
```
<!-- /AI-GENERATED -->

## Settings

Not every piece of configuration is a command flag. A **setting** is a typed,
dotted key that resolves through the same viper instance as flags, plus an
optional dynamic source, and can change while the program runs. Venom has
three ways to declare a value and one way to show them:

| You want | Use |
|---|---|
| A value one command reads when it starts: flag, env, config file, source, `@default` | a plain parameter, `port int, // @default 8080` |
| A value a running command follows as the source changes, with a flag that pins it | a [live parameter](#live-parameters), `workers *venom.Setting[int], // @default 16` |
| A value with no flag, read anywhere: library code, several commands, a host with no command; or one that needs `Parse`, `Validate`, a `Namespace` or its own `SourceKey` | `venom.NewSetting` (below) |
| To show users every setting and plain flag parameter, its value and where it came from, and to check a setting value | the built-in [config command](#the-config-command), `WithConfigCommand` |

```go
var workerMemory = venom.NewSetting("worker.memory", venom.SettingSpec[int64]{
	Default: 512 << 20,
	Desc:    "memory limit per worker, e.g. 512MiB",
	Parse:   parseBytes, // optional: func(raw any) (int64, error)
})

var role = venom.NewSetting("role", venom.SettingSpec[string]{
	Default:  "host",
	Validate: venom.OneOf("host", "worker"), // optional: func(string) error
})

func handle() {
	limit := workerMemory.Get() // lock-free, always the current value
	_ = limit
}
```

Settings resolve in this order:

1. **Environment variable** — `MYAPP_WORKER_MEMORY` (the app prefix, then the key with `.` and `-` turned into `_`)
2. **Config file** — the dotted key, nested: `worker:` / `  memory: 1GiB`
3. **Dynamic source** — key `myapp.worker.memory`, when a `venom.Source` is attached
4. **Default** — `SettingSpec.Default`

A setting declared in code is never a flag; a live parameter is a setting that
is also a flag, which ranks above all four. `Execute` and `Build` load the
registry before any command runs, after `WithCobra`/`WithViper` extensions, so
a value an extension `Set`s in viper is used too.

A value from the environment or config file that fails `Parse` or `Validate`
does not fail `Execute` or `Build`; it fails a command when the command runs,
before its function is called. `--help`, `--version`, `help`, `completion`,
`man` and the built-in [config command](#the-config-command) still run (the
config command prints the error). A bad value for a live parameter fails only
the commands that declare it, and not when its flag is given (see
[Live parameters](#live-parameters)). `Build` still returns its artifacts, and
`Settings.Err()` reports the error to an embedder that never dispatches.

Name collisions fail `Execute`/`Build` outright: a setting key that equals a
flag name or has one as a dotted prefix, two settings that map to the same
environment variable or source key, or a setting and a flag that map to the
same environment variable under the app. With a `Source` attached, a setting
whose source key equals a flag's source key, or is a dotted prefix of it or
has it as a dotted prefix (`myapp.port` and `myapp.port.max`), fails too;
when a pair breaks several of these rules, the key and environment variable
errors are reported first.

Without `Parse`, `string`, `bool`, `int`, `int64`, `float64`, `time.Duration`
(text with a unit, such as `30s`) and `[]string` (comma-separated text, or a
list in the config file) convert strictly: bad text is an error, never a silent
zero. Any other type needs `Parse`.

### Live parameters

A command parameter of type `*venom.Setting[T]` is a **live parameter**: the
function signature declares a setting, and the parameter also gets its flag.
`T` is one of the supported parameter types. The usual trailing annotations
declare it (`@secret` marks it secret):

```go
// @cmd runs the server
func serve(
	ctx context.Context,
	port int, // @default 8080 @desc "port to listen on"
	workers *venom.Setting[int], // @short w @default 16 @desc "how many workers may run at once"
) error {
	workers.OnChange(func(old, new int) { pool.Resize(new) })
	pool.Resize(workers.Get())
	// ...
}
```

`workers.Get()` resolves flag > environment > config file > dynamic source >
`@default`, lock-free, and `OnChange` fires when the source changes the value.
A flag given on the command line **pins** the value: the source cannot change
it while the command runs, as an environment or config-file value already pins
a setting. `List` and `Info` report the layer as `flag` (`venom.LayerFlag`).
A live parameter has no `Parse` or `Validate`; its value converts like a
setting of the same type.

Names are app-wide, the flag name being the setting key: `--workers` is key
`workers`, environment variable `MYAPP_WORKERS`, config key `workers` and source
key `myapp.workers`. `Execute` and `Build` declare every command's live
parameters on the App's registry before any command runs, so `Settings.List`
and the config command show them, and `Check` works on them, even for commands
that are not running. Two commands may declare the same live parameter and
then share one setting and one handle, as long as type, default, description
and `@secret` agree; otherwise `Execute`/`Build` fail. A live parameter cannot
share its name with a `NewSetting` key or with a plain parameter of any
command, and cannot be `@arg`. `@required` is met when the flag is given, or
when some layer supplies a nonzero value when the command starts.

A bad environment or config-file value for a live parameter does not stop the
other settings from loading: that setting keeps its previous environment or
config value (none on the first load) and resolves from the source and
`@default`, and `Settings.Err()` reports the error. A command that declares the
parameter fails with that error unless its flag is given, in which case the
flag wins: `MYAPP_WORKERS=many myapp serve --workers 4` runs with 4 workers.
Commands that do not declare it are not affected. A bad value for any other
setting still stops every command but the exempt ones.

### Dynamic source

Any type with these two methods can feed settings and parameters at runtime:

```go
type Source interface {
	Lookup(key string) (value any, ok bool)
	OnChange(fn func(keys []string)) (cancel func())
}
```

```go
app := venom.New(
	venom.WithName("myapp"),
	venom.WithSource(src),           // dynamic layer
	venom.WithSourcePrefix("myapp"), // default: the app name; "" for bare keys
	venom.WithLogger(logger),        // default: slog.Default()
)
```

Venom calls `Lookup` in five places only: when the registry loads, when the
source reports a change, when a setting is declared on a registry that has
already loaded, once per dispatch for the executing command's plain
parameters (see [Configuration resolution](#configuration-resolution)), and
when the built-in [config command](#the-config-command) reports plain
parameters: only for those that no environment variable or viper value
supplies, and in `config get` only for those `KEY` names. For
settings and live parameters it parses, validates and stores the result
atomically, so `Get` never touches the source. When the source drops a key,
the setting falls back to its default. A source value that fails `Parse` or
`Validate` keeps the last good value and logs one warning per key and value.
An environment or config-file value, or a live parameter's flag, pins a
setting: the source cannot change it. Per-setting `SettingSpec.SourceKey`
overrides the derived key.

```go
cancel := role.OnChange(func(old, new string) { log.Printf("role %s -> %s", old, new) })
defer cancel()

err := venom.DefaultSettings().Check("role", "bogus") // validate before writing to the source
for _, s := range venom.DefaultSettings().List() {     // key, env name, type, default, value, layer
	fmt.Println(s.Key, s.Env, s.Value, s.Layer)
}
```

`OnChange` fires only when the resolved value changes, after `Get` returns the
new value. Callbacks run one at a time, in order, and may call `Get`, `Check`
and `List`.

### Which value wins

For `workers` with default `2`, in an app named `myapp` with a source
attached, declared as a setting (`NewSetting`, with `Validate` rejecting values
below 1) or as a live parameter (`workers *venom.Setting[int], // @default 2`).
Steps 1 to 4 are one sequence over a single run with only the source set;
every other row starts from scratch:

| You do this | `workers.Get()` returns | `Info().Layer` |
|---|---|---|
| Nothing | `2`, the default | `default` |
| Step 1: the source holds `myapp.workers: 4` at start | `4` | `source` |
| Step 2: the source then changes it to `8` while the program runs | `8`, without a restart; `OnChange` fires `4 -> 8` | `source` |
| Step 3: the source then changes it to a value that fails `Validate` (`0`) or does not convert (`"lots"`) | still `8`, the last good value from step 2; one warning is logged | `source` |
| Step 4: the source then removes the key | `2`, back to the default; `OnChange` fires `8 -> 2` | `default` |
| Live parameter only: the command runs with `--workers 5` | `5`, whatever the source holds; source changes are ignored while the command runs | `flag` |
| The config file says `workers: 6` | `6`, whatever the source holds; source changes are ignored | `config` |
| `MYAPP_WORKERS=3` is set (with or without the config file) | `3`; the source cannot change it | `env` |
| A `WithViper` extension calls `v.Set("workers", 5)` | `5`; the source cannot change it | `viper` |
| You edit the config file, or call `os.Setenv`, while the program runs | no change until the next load (normally the next start) | unchanged |
| The config file or the environment holds a value that fails `Validate` or does not convert | the command fails before it runs; for a live parameter, only commands that declare it, and not with `--workers` given | — |

A flag, environment, config-file or viper value pins the setting: venom stops
asking the source for it, so a source change neither changes the value nor
fires `OnChange`. A flag pins for the one dispatch; the others for the life of
the load. Remove the higher value (for a `WithViper` row, the extension's
`Set` call itself, which pins the value again on every load) and load again
(restart) to hand the setting back to the source.

A plain parameter `workers int, // @default 2` gets the same value as the
first row that applies at the moment the command starts (`--workers 5` gives
`5`, the source's `4` gives `4`), and keeps it: steps 2 to 4 never reach the
function. A source value that does not convert there logs one warning and
gives the `@default`.

### Names for one value

One value is read under a different name in each layer. For key
`worker.memory`, or flag `--worker-memory`, in an app named `myapp`:

| Where | Setting | Setting with `Namespace: "foo"` | Live parameter | Plain parameter |
|---|---|---|---|---|
| Setting key (`Key()`, `Check`, `List`, `config check`) | `worker.memory` | `foo.worker.memory` | `worker-memory` | none: not a setting |
| Key in `config`, `config list` and `config get` | `worker.memory` | `foo.worker.memory` | `worker-memory` | `worker-memory` |
| Command-line flag | none: settings declared in code have no flag | none | `--worker-memory` | `--worker-memory` |
| Environment variable | `MYAPP_WORKER_MEMORY` | `FOO_WORKER_MEMORY`, under every app and prefix | `MYAPP_WORKER_MEMORY` | `MYAPP_WORKER_MEMORY` |
| Config-file key | `worker.memory` (`worker:` / `  memory: 1GiB`) | `foo.worker.memory` (`foo:` / `  worker:` / `    memory: 1GiB`) | `worker-memory` | `worker-memory` |
| Source key | `myapp.worker.memory` | `foo.worker.memory`, under every app and prefix | `myapp.worker-memory` | `myapp.worker-memory` |

The environment prefix comes from `WithEnvPrefix` (default the app name
upper-cased, `-` as `_`), the source prefix from `WithSourcePrefix` (default
the app name; `WithSourcePrefix("")` drops it). `SettingSpec.SourceKey`
replaces a setting's source key. The three app-relative forms above share one
environment variable, so an app can declare only one of them: two would fail
`Execute`/`Build` with a collision error. `List` and `Info` report every name
a setting resolved to (`Key`, `Env`, `ConfigKey`, `SourceKey`), and
`config get KEY` prints them, so a program can show them rather than derive
them.

### Read once, or live

| Read once | Live, while the program runs |
|---|---|
| When settings load: environment variables, the config file and values a `WithViper` extension set, with their `Parse` and `Validate`; which source is attached, and the prefixes that name each setting | Source values for settings and live parameters: on every source notification venom calls `Lookup` for the reported keys, then converts, validates and stores the result |
| When a command starts: its plain parameters (from every layer, the source included) and its live parameters' flags | `Get`: lock-free, always the latest stored value, never calls the source |
| | `OnChange`: runs after `Get` already returns the new value |

Settings load during `Execute` or `Build` before any command runs, or when
the program calls `Load`, `LoadSettings` or `EnsureLoaded`. A later `Load`
reads the environment and the config file again and replaces the source
subscription. Code that copies a value once (`n := workers.Get()` at startup)
keeps that copy; call `Get` where the value is used, or react in `OnChange`.

### When the source fails

Venom never talks to the store behind a source. It sees only what `Lookup`
returns from the source's own cache, so what happens depends on that cache:

- **The store is unreachable.** Settings keep whatever the cache still
  holds. A source that keeps its last known values through an outage keeps
  the settings on them; a source that reports keys absent (`ok == false`)
  sends those settings back to their defaults, the same as a removed key.
  A source whose cache is still empty at start leaves settings at their
  defaults until it notifies venom of the values, and plain parameters at
  their `@default` for that run.
- **The source holds a value that fails `Parse` or `Validate`.** The setting
  keeps its last good value and layer (at start, the default), `Get` never
  returns the bad value, `OnChange` does not fire, and venom logs one
  warning at `slog.LevelWarn` through `WithLogger` (default
  `slog.Default()`), with the setting key, source key, value and error; a
  secret's value and error text are redacted. The same bad value notified
  again logs nothing more; once the key resolves cleanly, a later bad value
  warns again. A plain parameter warns the same way, once per value, and uses
  its `@default`.

Contrast a bad environment or config-file value, which is a load error and
fails the command. To refuse a bad value before it reaches the store, call
`Settings.Check(key, value)` (or `myapp config check KEY VALUE`) with the
setting key or the source key.

### Backing the source with a real store

`Source` is two methods so that any configuration store can sit behind it. An
etcd-backed source (or one over Consul, a database or a file watcher) must
provide:

- **A local cache that `Lookup` reads.** `Lookup` does no network I/O and
  never waits on the store: venom calls it during a load, inside change
  notifications and when a setting is declared on a loaded registry, all
  while holding its registry lock, and, without that lock, from the root
  `PersistentPreRunE` when a command starts and from the built-in config
  command when it reports plain parameters. `ok == false` means the key is
  absent from the source's local cache, and venom treats that like a removed
  key: the setting goes back to
  its default. So keep last known values in the cache through an outage
  rather than clearing them.
- **Change notification through `OnChange`.** After the cache changes,
  call every registered function with the source keys whose values were
  added, changed or removed, from any goroutine. Venom calls `Lookup` from
  inside that function, so do not hold a lock that `Lookup` needs while
  calling it. Coalescing several changes into one call is fine; a change the
  cache takes without a notification is never seen.
- **Ideally, a warm cache before `Execute`.** Load the store's values (an
  initial read of the prefix, then a watch from that revision) before the
  app loads its settings, so the first `Get` and the first command's plain
  parameters already see stored values rather than defaults. The trade-off:
  a load before `Execute` runs on every invocation, `--help` and `--version`
  included, so an unreachable store delays all of them until the store's own
  dial or request timeout gives up. Venom has no hook to load only for
  commands that read settings.

Values may be of any dynamic type. The built-in conversions accept text
(parsed like an environment value), `json.Number`, `bool`, numbers,
`time.Duration`, and `[]string` or `[]any` of strings, for the types listed
under [Settings](#settings); give the setting a `Parse` function for anything
else. The store maps source keys such as `myapp.worker.memory` onto its own
key space, for example an etcd key under a prefix.

[toxin](https://github.com/shakefu/toxin) is one such store: a
`*toxin.Config` has the two methods, caching etcd (or, with no etcd
configured, in-process values and JSON config files) and reporting changes
through `OnChange`. [`example/toxin/`](example/toxin/) wires one to an app;
it runs without etcd and says how to point it at one. Venom itself imports no
store.

As of toxin v0.5.0, its `Lookup` reads only the cache: a key missing from a
cold cache (no `Load` yet, or a `Load` that could not reach etcd) returns
absent and schedules a background read whose result arrives later through
`OnChange`. A long-running program converges on the stored values; a short
CLI run can finish on defaults first. A bounded wait for a warm cache is open
work: a snapshot load with a bounded `Ready` in toxin
([shakefu/toxin#26](https://github.com/shakefu/toxin/issues/26)) and an
optional `Ready` on a `Source`
([shakefu/venom#44](https://github.com/shakefu/venom/issues/44)), both
proposed, not accepted.

### Settings in a library

An application's own settings take their names from the app (`MYAPP_…`,
`myapp.…`). A library must not: it may be embedded in any host. A library
declares every setting in a fixed **namespace**, and its names are then the
same under every app, `WithEnvPrefix` and `WithSourcePrefix`, and in the
library's own CLI (see the `Namespace: "foo"` column under
[Names for one value](#names-for-one-value)):

```go
// in library foo
var workerMemory = venom.NewSetting("worker.memory", venom.SettingSpec[int64]{
	Namespace: "foo",
	Default:   512 << 20,
})
```

A host app named `foo` still reads `FOO_WORKER_MEMORY`, not `FOO_FOO_…`. If
an app's own setting resolves to the same environment variable or source key as
a library's, loading fails with a collision error.

`Get` returns the default until something loads the registry. A host that runs
no venom command loads it directly; `LoadSettings` and `Load` return every
error, including bad values:

```go
err := venom.LoadSettings(venom.WithName("myapp"), venom.WithSource(src))
```

`NewSetting` and `LoadSettings` use the package default registry. For tests or
several independent configurations, create one with `venom.NewSettings()`,
declare on it with `venom.DefineSetting(reg, key, spec)`, and pass it to an App
with `venom.WithSettings(reg)` or load it with `reg.Load(opts...)`.
`reg.Detach()` drops the source.

### Loading once from a library

`Loaded()` reports whether a load has applied to a registry: a successful
`Load`/`LoadSettings`/`EnsureLoaded`, or an App's `Execute`/`Build` (even one that
deferred a bad value). It never turns false again, not even after `Detach`. A
library that may or may not run under a venom App uses one entry point:

```go
err := venom.EnsureSettingsLoaded(venom.WithName("foo")) // no-op if the host already loaded
```

`EnsureLoaded` holds the registry's load lock across the check and the load, so
a host App's load cannot slip in between and then be overwritten.

### Secrets

`SettingSpec.Secret: true` redacts the value as `****` in `List`/`Info` (and
so in the config command) and in the rejected-source-value warning. In that
warning and in load and `Check` errors, the conversion or validation error is
replaced as a whole by `invalid value for T (redacted)` (T the setting's
type), since its text could quote or split the value. An empty or zero value
is shown as it is, so an unset secret is still visible. `Get` and `OnChange`
see the real value.

The `@secret` parameter annotation does the same for a live parameter. On a
plain parameter it redacts the value in the rejected-source-value warning and
replaces the conversion error with `invalid value for T (redacted)`. It also
redacts the plain parameter's default and current value in the config command,
leaving empty or zero values visible. On either, `--help` shows a nonempty
`@default` as `****`. The function always
receives the real value.

### The config command

`venom.WithConfigCommand("")` adds a built-in, read-only `config` command
(pass a name to call it something else; off by default):

```console
$ myapp config               # or: myapp config list
Config file: /home/me/.myapp.yaml
Search paths: ., $HOME (config name .myapp)

KEY            VALUE       FROM    ENV                  COMMAND  DESCRIPTION
region         eu          source  MYAPP_REGION         serve    region to serve
store.secret   ****        env     MYAPP_STORE_SECRET            store password
worker.memory  1073741824  source  MYAPP_WORKER_MEMORY           memory limit per worker, e.g. 512MiB
workers        4           source  MYAPP_WORKERS                 how many workers may run at once
$ myapp config get worker.memory    # every name: env, config key, source key
$ myapp config get region           # every command declaring this parameter
$ myapp config list --json
$ myapp config check role bogus     # Settings.Check; exits 1 with the error
```

It lists every setting, including live parameters (`workers` above), and every
plain flag parameter of the functions passed to `Execute` or `Build`.
`COMMAND` identifies the declaring command for plain parameters and is empty
for settings. The column is written only when the report holds at least one
plain parameter: an app that reports settings alone gets the five columns
`KEY`, `VALUE`, `FROM`, `ENV` and `DESCRIPTION`, with no empty column.
Positional arguments are excluded. Rows are sorted by key, then command; a
shared parameter key has one row per declaring command.

For `config get KEY`, lookup tries a full setting key, then a setting source
key, then a plain parameter key, then a plain parameter source key. A setting
match reports one setting; a parameter match reports every matching parameter,
ordered by command, including its command, names, type, description, default,
value, layer and secret status. `config check KEY VALUE` accepts settings only.

Bare `config` and each subcommand accept `--json`. A JSON list has `settings`
and `parameters` arrays, each written `[]` when it is empty, never `null`; get
has either a `setting` object or a `parameters` array, which holds one object
for every command that declares the parameter, so none is left out. A
parameter object carries `key`, then `command`, then its other names, type,
description, default, value, layer and secret status. A `[]string` default or
value with no element is `[]`, never `null`.

Plain parameter values are read when the report runs, as if their commands
were dispatched with no command-line flags: an environment variable, a
config-file value or a value an extension wrote to viper, then a valid source
value, then the annotation default. `FROM` is `env`, `config`, `viper`,
`source` or `default`. A flag is never a layer: `config` is given no other
command's flags, and on a `Build` root that is dispatched more than once,
`config` temporarily masks changed flags from earlier dispatches (including
`@secret` flags) while building its report and restores viper's flag bindings
before returning, so earlier flags are ignored without modifying viper's
bindings or values for other commands or embedders (even if an extension sets
a persistent pre-run hook on `config`). Because cobra keeps parsed flags on
their command across dispatches, re-dispatching that command without the flag
still receives the earlier flag's value, which `config` does not show.
Environment, config-file and viper values that the command's own strict
conversion would reject are shown unconverted so they can be diagnosed; a
source value that does not convert is skipped, as at dispatch, but without the
warning. Reporting reads only the source's local cache and does not change
later dispatches.

Limits on `FROM` and values under `WithViper`: viper does not expose which
layer supplied a value, which variables `v.BindEnv` bound, or its key
replacer, empty-variable policy or aliases, so `config` infers the layer and
reads the `AutomaticEnv` and bound environment names directly:

- **`FROM` alone:** A `v.Set` value shows as `env` if it equals the text of
  the compared environment variable, as `config` when the loaded config file
  also holds the key (and no `AutomaticEnv` variable is set), and as `viper`
  otherwise. A variable bound via `WithViper` `v.BindEnv` shows as `config`
  when the loaded config file also holds the key, and as `viper` otherwise.
- **Bound name differing from `AutomaticEnv`:** When a `WithEnvPrefix` is not
  all upper case (e.g. `myapp_PORT`) or a `WithViper` extension calls
  `v.SetEnvPrefix`, and only the bound variable is set while the `AutomaticEnv`
  variable is unset: if the config file contains the key, `config` reports the
  bound variable (`env`), even though a `v.Set` or `WithViper` `v.BindEnv`
  value wins at dispatch; if the config file does not contain the key, `config`
  reports viper's value (matching `v.Set` and `v.BindEnv`, while also reporting
  `v.SetDefault` even though the bound variable wins at dispatch).
- **Custom viper lookup policies:** If a `WithViper` extension calls
  `v.SetEnvKeyReplacer`, `v.AllowEmptyEnv` or `v.RegisterAlias`, dispatch reads
  the variables viper's modified policy selects while `config` reads the
  `AutomaticEnv` and bound names using Venom's hyphen-to-underscore rule and
  `WithAllowEmptyEnv` policy; the reported value is never `nil`, though it can
  differ from what the command receives.

Values print as the declared type formats them (`worker.memory` above is an
`int64`). In text, a cell holding a tab, newline or other control character is
printed Go-quoted (`"a\tb"`) so each row stays on one line; `--json` keeps
the raw value. `Search paths` lists what venom configured (`WithConfigPaths`
and `WithConfigName`, or their defaults); a directory an extension adds to
viper directly is not listed, though `Config file` names the file viper
actually read. Secret defaults and values, including `@secret` parameters,
are redacted as in `List`. The command never writes the config file or the
source, and it runs even when a bad environment or config-file value blocks
other commands: it then prints `Load error: …` above the values the registry
holds (the defaults, if no load has succeeded). The
name is trimmed and must be one command word; a name that equals another
top-level command's name or alias, or `help`, `completion` or `man`, fails
`Execute`/`Build`. To extend it, for example with a `set` that writes to your
store, find it from a `WithCobra` extension:

```go
venom.WithCobra(func(root *cobra.Command) error {
	venom.ConfigCommand(root).AddCommand(setCmd)
	return nil
})
```

Subcommands you add are exempt from a deferred load error too.

### Empty environment variables

Like viper, venom treats an empty environment variable as unset, so the next
layer supplies the value. `venom.WithAllowEmptyEnv(true)` makes an empty
variable count as set, for flags and settings alike.

## Positional arguments

Parameters annotated with `@arg` become positional arguments instead of flags:

```go
// @cmd copy files to a destination
func copyFiles(
	ctx context.Context,
	src string,     // @arg @required @desc "source path"
	dst string,     // @arg @desc "destination path"
	extra []string, // @arg @desc "additional files"
	verbose bool,   // @short v @desc "enable verbose output"
) error {
	// src, dst, extra are positional; verbose is a flag
	return nil
}
```

```
$ myapp copy-files <src> [dst] [extra...]

$ myapp copy-files main.go /tmp
$ myapp copy-files main.go /tmp extra1.go extra2.go --verbose
```

Positional arguments:
- Are declared with `@arg` in the parameter comment
- Are ordered by their position in the function signature
- Support three cardinalities:
  - **Required** — `@arg @required` — must be provided
  - **Optional** — `@arg` — may be omitted (falls back to `@default` or zero value)
  - **Variadic** — `@arg` on a `[]string` parameter — collects all remaining arguments
- Do **not** participate in environment variable, config file or dynamic source resolution
- Can coexist with flags on the same command, declared before, after or between them

Ordering rules:
- Required arguments must come before optional ones
- A variadic argument must be last
- At most one variadic argument per command

## Custom exit codes

Command functions return `error`. `Execute` prints a returned error to standard error once, under a styled `ERROR` header, with the message exactly as the error gives it. By default, errors exit with code 1. Implement `ErrorCode() int` for custom exit codes:

```go
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string   { return e.Message }
func (e *ValidationError) ErrorCode() int  { return 2 }
```

The code is found with `errors.As`, so it survives wrapping: `fmt.Errorf("validating config: %w", err)` still exits with 2. When several errors in the chain carry a code, the outermost one wins.

## Installation

Releases are tagged `vX.Y.Z` (see
[Releases](https://github.com/shakefu/venom/releases)). Pin the generator
and the library to the same version:

```bash
go install github.com/shakefu/venom/cmd/venom@vX.Y.Z
```

Or install the generator with [mise](https://mise.jdx.dev) through the
`github:` backend, keeping the version aligned with `go.mod` (releases after
`v0.11.1` attach prebuilt archives for `darwin`/`linux` `amd64`/`arm64` and
`windows/amd64`):

```toml
# mise.toml
[tools]
"github:shakefu/venom" = "X.Y.Z"
```

```bash
mise install
```

Then in your project:

```bash
go get github.com/shakefu/venom@vX.Y.Z
```

`@latest` resolves the newest `v` tag. Releases before `v0.5.2` were tagged
without the `v` prefix, which Go modules cannot resolve; pin `v0.5.2` or
later instead of a pseudo-version.

## Usage

Add a `go:generate` directive to your package and run `go generate`:

```go
//go:generate venom generate
```

```bash
go generate ./...
```

This produces a `venom_gen.go` file with `init()` registrations. Commit this file — it's part of your build.

### App configuration

For more control, use `venom.New()`:

```go
app := venom.New(
	venom.WithName("venom-example"),
	venom.WithVersion("1.0.0"),
	venom.WithEnvPrefix("VENOM_EXAMPLE"),
	venom.WithConfigName(".venom-example"),
	venom.WithConfigPaths(".", "$HOME"),
)
app.Execute(serve, initProject, version)
```

### Extension hooks

Reach into the underlying cobra and viper instances during App preparation without giving up Venom's codegen and resolution. Pass `WithCobra` or `WithViper` (or both, multiple times — they fire in declaration order):

```go
app := venom.New(
	venom.WithCobra(func(root *cobra.Command) error {
		root.SilenceUsage = true
		return nil
	}),
	venom.WithViper(func(v *viper.Viper) error {
		v.SetDefault("database.url", "postgres://localhost")
		v.AddConfigPath("/etc/myapp")
		return nil
	}),
)
app.Execute(serve, initProject)
```

Callbacks fire after Venom completes its internal setup (env prefix, config paths, config file read, command tree, flag-binding hook installed) and before the CLI dispatches. Flags are bound to viper later, when cobra runs that `PersistentPreRunE` hook for the executing command, so callbacks see config-file and environment values but not flag bindings. A non-nil return aborts: `Execute` handles the error with its standard error exit policy; `Build` returns the error to the caller with no artifacts.

A `WithCobra` callback that replaces `root.PersistentPreRunE` must call the previous hook, or flag binding, deferred settings errors, dynamic-source lookups for plain parameters and live parameters' flag pins are lost. Likewise, cobra only runs the nearest `PersistentPreRunE` (or `PersistentPreRun`) in the command hierarchy, so setting `PersistentPreRunE` on a subcommand skips `root.PersistentPreRunE` unless the subcommand hook chains `root.PersistentPreRunE(cmd, args)`. `WithCobra` callbacks also see the built-in config command (`venom.ConfigCommand(root)`, see [The config command](#the-config-command)):

```go
prev := root.PersistentPreRunE
root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
	if err := prev(cmd, args); err != nil {
		return err
	}
	return myHook(cmd, args)
}
```

> If you call `v.Unmarshal(&cfg)` inside `WithViper`, remember that viper uses `mapstructure` tags, not `yaml` or `json`.

### Owning execution

When you outgrow `Execute` — to compose with hand-rolled commands, customize fang, or own the dispatch loop — call `Build` instead. It runs the same preparation pipeline as `Execute` (including any registered extensions) and returns the constructed cobra root and viper instance:

```go
app := venom.New(opts...)
root, v, err := app.Build(serve, initProject)
if err != nil {
	log.Fatal(err)
}
// Compose, mutate, dispatch yourself.
return fang.Execute(ctx, root, fang.WithVersion("custom"))
```

Each call to `Execute` or `Build` produces a fresh cobra tree and viper instance; the App is reusable.

### Version reporting

`--version` is never empty. When `WithVersion` is unset, Venom resolves a version string in this order:

1. `runtime/debug.ReadBuildInfo().Main.Version` — populated by `go install` from a tagged module (e.g. `v1.2.3`).
2. The first 7 characters of the embedded VCS revision — `go build` from a git checkout (e.g. `abc1234`).
3. `build-<YYYYMMDDhhmm>` from the current time, as a final fallback.

For released binaries, set the version explicitly via ldflags:

```go
package main

var version = "dev"

func main() {
	venom.New(venom.WithVersion(version)).Execute(serve, initProject)
}
```

```bash
go build -ldflags "-X main.version=$(git describe --tags)" .
```

## Documentation

- [Yass specification](root.yass.yaml) — implementation-aligned behavioral specification; settings in [`settings.yass.yaml`](settings.yass.yaml)
- Examples in [`example/`](example/):
  - [`basic/`](example/basic/) — flags, positional args, and the simplest `venom.Execute` entry point
  - [`subcommands/`](example/subcommands/) — underscore-named functions producing a command hierarchy (`serve_http` → `serve http`, `db_migrate` → `db migrate`)
  - [`extensions/`](example/extensions/) — `WithCobra` and `WithViper` hooks for hand-rolled subcommands and viper customisation
  - [`build/`](example/build/) — `App.Build` escape hatch for owning dispatch, composing with hand-rolled commands, or replacing fang
  - [`settings/`](example/settings/) — `NewSetting` declarations (a custom `Parse`, `Validate`, a secret), an in-memory source driven by hand, `OnChange`, a deferred bad value, and the built-in `config` command with `list`, `get`, `check` and `--json`
  - [`livesource/`](example/livesource/) — values changing without a restart while a goroutine changes an in-memory source: a setting (a rejected value keeps the last good one, a removed key falls back to the default), a plain parameter read once at start, a live parameter (`*venom.Setting[int]`) that follows the source unless its flag pins it, and the built-in `config` command
  - [`toxin/`](example/toxin/) — a [toxin](https://github.com/shakefu/toxin) `Config` as the dynamic source, listed by the built-in config command named `show`; a separate Go module (build and run it from its directory) that runs without etcd and says how to point it at one

<!-- AI-GENERATED -->
## Troubleshooting

**`venom: no metadata registered for main.serve; did you run go generate?`**
— The function was passed to `venom.Execute()` but has no entry in `venom_gen.go`. Run `go generate ./...` to regenerate registration code.

If the error survives regenerating, `venom generate` did not recognise the call. It reads the source without type-checking it, and finds an `Execute` or `Build` call only when the receiver is visibly venom:

- the package itself: `venom.Execute(serve)`, also under a renamed import (`v.Execute(serve)`);
- `venom.New(...)` directly: `venom.New(opts...).Execute(serve)`;
- a variable, parameter, receiver or named result that is declared as `venom.App` or `*venom.App`, or initialised from `venom.New(...)`: `app := venom.New(); app.Execute(serve)`, `var app = venom.New()` at package level, `func run(app *venom.App) { app.Build(serve) }`;
- a function of the same package, called by name, that returns exactly one `*venom.App` or `venom.App`: `app := newApp(); app.Execute(serve)` or `newApp().Execute(serve)`.

It does not follow an app that is:

- held in a struct field or reached through any other selector or an index (`s.app.Execute(serve)`, `apps[0].Execute(serve)`);
- returned by a method (`s.App().Execute(serve)`), by a function of another package, or as one of several results;
- reached through a dot import (`import . "github.com/shakefu/venom"`);
- typed as an alias or wrapper of `App` (`type myApp = venom.App`, or a struct embedding `*venom.App`).

Only functions passed by bare name are registered (`serve`, not `pkg.Serve` or a function literal). `venom generate` prints a warning on standard error for each skipped call that passes one of the package's functions, with the file, line and call:

```text
main.go:23: warning: s.app.Execute(serve) was not recognised as a venom app call, so its functions were not registered
```

To fix one, assign the app to a local variable of a recognised shape first (`app := venom.New(...)`, or `var app *venom.App = s.app`) and call `Execute` or `Build` on that.

**`venom: expected a function, got <type>`**
— A non-function value was passed to `venom.Execute()`. Every argument must be a function, not a method value or a non-function type.

**`venom: functions <a> and <b> both map to command "<path>"`**
— Two functions passed to `Execute` or `Build` have the same command path, or one function was passed twice. Each command needs its own path: rename one function, or pass each function once.

**`venom: <func>: positional args "<a>" and "<b>" share position <N>`**
— Two `@arg` parameters have the same index in the function signature. Each positional argument must occupy a unique position.

**`venom: <func>: multiple variadic positional args: [...]`**
— A command has more than one `[]string` parameter annotated with `@arg`. At most one variadic argument is allowed per command.

**`venom: <func>: required positional arg "<name>" follows an optional arg`**
— Required `@arg @required` parameters must come before optional `@arg` parameters in the function signature.

**`venom: <func>: variadic arg "<name>" must be after all other positional args`**
— The `[]string` variadic `@arg` parameter must be the last positional argument in the function signature.

**`venom: <func>: variadic positional arg "<name>" must have type []string, got "<type>"`**
— Variadic positional arguments must be typed `[]string`. Other slice types are not supported.

**`venom: <func>: parameter Index values must all be zero or number the <N> parameters from 1, each once, got [...]`**
— The registered metadata records a signature order that does not cover every parameter exactly once. `venom generate` never writes this; regenerate `venom_gen.go` instead of editing `Index` by hand.

**`gen: <func>: parameter "<name>": unsupported type "<type>" for a flag; use ...`**
— `venom generate` stops because the parameter's Go type is not in the supported set (`string`, `int`, `int64`, `float64`, `bool`, `[]string`, `time.Duration`). The same error names `a live parameter` for a `*venom.Setting[T]` whose `T` is outside the set, and `a positional argument` for an `@arg`. Use a supported type and parse inside the function body.

**`gen: <func>: parameters "<a>" and "<b>" both begin on line <N> and would share the annotations of one comment; ...`**
— Annotations are read from the comment on the line a parameter starts on, so two parameters on one line (`a int, b string, // @short x`) would both get them. Put each annotated parameter on its own line. Several names of one type (`a, b int, // @desc "..."`) are one declaration and share the comment on purpose.

**A parameter does not appear as a flag**
— Metadata registered by hand, without `venom generate`, carries a type outside the supported set. Such a parameter registers no flag and returns an unsupported parameter type error if command execution reaches it.

**`gen: <func>: parameters "<a>" and "<b>" both use @short "<x>"` or `... both derive the flag name "<flag>"; rename one`**
— Two parameters of one function share a `@short` letter, or their names become the same flag (`httpPort` and `HTTPPort` are both `--http-port`). `venom generate` stops here because pflag would panic when the command is built. Use unique `@short` values and names.

**`gen: <func>: parameter "<name>": @short "<x>" must be exactly one ASCII character`**
— A shorthand is a single ASCII character, such as `// @short p`.

**`gen: <func>: parameter "<name>": flag name "help" needs type bool, got "<type>"; rename the parameter`**
— A parameter named `help` takes the place of cobra's own `--help` flag, and cobra reads that flag as a bool on every run. Rename the parameter, or make it a `bool` if you mean to replace `--help`.

**`venom: setting "<key>" from env: …` (or `from config`) when a command runs**
— A setting's environment or config-file value failed `Parse`, `Validate` or conversion. Fix or unset the value; `myapp config` still runs and shows the error with the values in effect. For a live parameter, only the commands that declare it fail, and giving its flag on the command line overrides the bad value.

**`venom: setting "<key>" collides with flag "<flag>"`, `… share environment variable …`, `… share source key …`**
— Two declarations map to the same name in some layer (see [Names for one value](#names-for-one-value)): a setting and a flag, two settings, or, with a `Source`, a setting and a flag whose source keys overlap. Rename one of them, or give a library's settings a `Namespace`.

**`venom: live parameter "<flag>" of <func>: …` or `venom: flag "<flag>" is a live parameter of <func> and a plain parameter of <func>`**
— Commands that share a live parameter must declare it identically (type, `@default`, `@desc`, `@secret`), and a flag name is either live in every command or in none. A live parameter also cannot reuse a `NewSetting` key.

**`venom: config command "<name>" collides with an existing command`**
— A registered function, or a command an extension added, has the config command's name, or the name is `help`, `completion` or `man`. Pass another name to `WithConfigCommand`.

**A command parameter ignores a value in the source**
— A flag, environment variable, config-file value or a viper `Set`/`SetDefault` outranks the source; a value that does not convert logs a warning and falls back to `@default`. A plain parameter reads the source only when the command starts; declare it as a live parameter (`*venom.Setting[T]`) to follow changes.
<!-- /AI-GENERATED -->

## Contributing

This project uses:

- [Conventional commits](https://www.conventionalcommits.org/) for commit messages
- [prek](https://github.com/j178/prek) for pre-commit hooks
- [cocogitto](https://docs.cocogitto.io/) for semantic releases

```bash
script/setup    # set up after cloning
script/test     # run tests
script/lint     # run linters
script/build    # build the project
```

## License

MIT
