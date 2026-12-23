# Venom

Go CLI framework: annotated functions become cobra commands, their parameters
become flags, and `@arg` parameters become positional arguments. `README.md`
is the user guide (annotations, supported types, naming, configuration
resolution; settings, live parameters, the dynamic source and the config
command, with a "which do I use" table; positional args, exit codes,
extension hooks, `Build`, version reporting, troubleshooting).

- Root package `venom` (`github.com/shakefu/venom`) — the runtime: `venom.go`
  (options, `App.Execute`/`App.Build`), `command.go` (cobra tree, flag
  registration, reflective dispatch), `config.go` (viper setup, flag binding,
  value resolution, required-flag checks), `naming.go` (Go name → command
  path, flag, env var, config key), `registry.go` (`Register`, called by
  generated `init()`; panics on positional-arg invariant violations),
  `extension.go` (`WithCobra`/`WithViper`), `version.go`, `types.go`
  (`FuncMeta`, `ExitCoder`), `settings*.go` (non-flag settings, the
  `Source` dynamic layer, their options; spec `settings.yass.yaml`),
  `params_source.go` (plain parameters read from the `Source` once per
  dispatch, kept outside viper; spec `parameters@ParameterSource`),
  `live_params.go` (`*Setting[T]` parameters declared as settings, flag
  pinning; spec `parameters@LiveParameter`),
  `config_command.go` (the opt-in built-in `config` command,
  `WithConfigCommand`/`ConfigCommand`; spec `settings@ConfigCommand`).
- `gen/` — code generator: finds `venom.Execute()` and `App.Build()` calls,
  parses the comment annotations, writes `venom_gen.go`. It rejects what the
  runtime cannot run (unsupported parameter types, clashing flags; errors in
  `parameters@ExtractionErrors`) and warns about Execute/Build calls it could
  not attribute to venom (`generation@SkippedCallWarning`). Golden test in
  `gen/testdata/simple/` (`input.go` → `expected_gen.go`); there is no
  `-update` flag, so edit the expected file by hand. `gen/compiled_test.go`
  compiles temporary modules against this checkout with the `go` command.
- `cmd/venom/` — the `venom` binary; `venom generate [dir]` wraps
  `gen.GenerateWithWarnings`, sending warnings to standard error, and
  `venom --version` reports `-X main.version`, module build info or `dev`.
- `example/` — seven runnable programs (`basic/`, `subcommands/`,
  `extensions/`, `build/`, `settings/`, `livesource/`, `toxin/`; README
  "Documentation" describes them), each with its `venom_gen.go` committed.
  `livesource/` shows a setting, a plain parameter and a live parameter
  reading one in-memory source, plus the built-in config command.
  `toxin/` is a nested Go module (its own `go.mod`, `replace` to `../..`) so
  venom's `go.mod` never requires toxin, which imports venom; root
  `go build ./...` and `go vet ./...` skip it, so build it with
  `cd example/toxin && go build ./...`.
- `root.yass.yaml`, `runtime.yass.yaml`, `naming.yass.yaml`,
  `parameters.yass.yaml`, `generation.yass.yaml`, `registry.yass.yaml`,
  `cli.yass.yaml`, `settings.yass.yaml` — Yass v1 behavioral specs aligned with the implementation;
  `root.yass.yaml` is the entry point and the specs are the source of truth for
  intended behavior.
- `script/` — scripts-to-rule-them-all: `script/.harness` and the phase
  stubs come from common-repo (via `common-repo/mise`); venom's own steps
  are the drop-ins in `script/.<phase>/NN-name.sh`. `script/lint` and
  `script/build` are venom-owned extras outside the harness;
  `script/build <version>` (or `--release`) cross-compiles release archives
  and `checksums.txt` into `dist/`.
- `.common-repo.yaml` — consumes `common-repo/semantic-release`,
  `common-repo/mise` and `common-repo/renovate`. Managed files (do not
  hand-edit; change the upstream ref and run `common-repo apply`):
  `conventional-commits.yaml`, `renovate.yaml`,
  `.github/renovate-global.json`, `.common-repo/mise-action.yaml`,
  `script/.harness`, the `script/` stubs, `script/.bootstrap/10-mise.sh`.
  Merged (venom's content plus the upstream's): `.pre-commit-config.yaml`,
  `pre-commit.yaml`, `release.yaml` (composited from upstream
  `release.yaml` + `.common-repo/mise-action.yaml`), `cog.toml`
  (composited from upstream `cog.toml` + `.common-repo/cog-hooks.toml`).
  Venom-owned: `ci.yaml`, `.common-repo/cog-hooks.toml` and the other
  drop-ins.
- `mise.toml` / `mise.lock` — the toolchain (Go, prek, cocogitto, yass,
  common-repo); keep the Go pin in sync with `.go-version`. After changing
  `mise.toml`, run `mise lock` and commit the lockfile.

## Required

- Orient with the `yass` CLI before touching a spec or the code it governs:
  `yass overview` (the project, the notation, the commands), then the
  carried docs for your task, read whole. Implementing against existing
  specs: `yass docs implementing`. Writing or changing a spec: the write
  path `yass docs authoring`, `documents`, `obligations`, `references`,
  `coverage`, in that order. Read one spec as its implementer holds it with
  `yass query file@Name` (references resolved), `yass refs file@Name` for
  what depends on it, `yass find PATTERN` to search obligations.
- Behavior changes start in the relevant Yass spec: change the obligations,
  then the code and tests. A test cites each obligation it covers with the
  line `yass cite file@Name` prints, pasted as a comment above the test
  (`// yass: settings@Settings.List::RETURN[1]#7ec84d3d`); code may name its
  target in prose (`// ... implements runtime@Version`). Older tests cite by
  name only (`verifies runtime@App.Build`); refresh them with `yass cite`
  lines when you touch them.
- Run `yass validate`, `yass lint` and `yass citations` after changing any
  `.yass.yaml` file or test citation; `yass citations` fails on a citation
  whose obligation moved or was reworded, and `--missing` / `--coverage`
  report what no test cites.
- Keep `check-yaml --allow-multiple-documents` enabled; Yass files are
  multi-document streams.
- Hooks run under `prek` (`script/setup` installs them). The config uses
  prek's `repo: builtin`, so the Python `pre-commit` CLI cannot run it.
  Never `--no-verify`; fix the failure and commit again.
- Conventional commits, enforced by the `conventional-pre-commit` commit-msg
  hook and the `Commits` CI job (`cog check --from-latest-tag`). On push to
  `main`, `release.yaml` re-runs `ci.yaml` and installs `mise`, then
  `cog bump --auto` runs `pre_bump_hooks` (`script/bootstrap` and
  `script/build {{version}}`) to populate `dist/*`, tags `vX.Y.Z` and
  publishes a GitHub release with `dist/*` attached: `fix:` patch, `feat:`
  minor, `!` or `BREAKING CHANGE` major — the commit type sets the release.
  Tags carry the `v` prefix (`cog.toml`) so Go modules resolve them; tags
  before `v0.5.2` are unprefixed and ignored by cog.
- The `main` ruleset requires the `Commits`, `Pre-commit` and `Unit`
  checks; keep those job names. `ci.yaml`, `pre-commit.yaml` and
  `conventional-commits.yaml` run on pull requests (and `ci.yaml` via
  `workflow_call` from the release), not on branch pushes. `ci.yaml`'s
  `Validate` job fails when a managed file drifts from `common-repo apply`.
- Regenerating `example/*/venom_gen.go` needs `venom` on `PATH`
  (`go install ./cmd/venom && go generate ./...`, then
  `(cd example/toxin && go generate ./...)`, since the root `go generate`
  skips the nested module); `gen/examples_test.go` fails when they are not
  current.

## Test/build commands

Prefer `script/*` over the raw commands they wrap. Install
[mise](https://mise.jdx.dev) first; everything else comes from `mise.toml`.

```sh
script/bootstrap   # mise install --locked, go mod download
script/setup       # bootstrap, then prek install (pre-commit + commit-msg)
script/test        # yass validate + lint, go test ./..., gofmt + go vet,
                   # and (40-nested) build, vet and test each nested module
script/cibuild     # what CI's Unit job runs (= script/test)
script/lint        # prek run --all-files (gofmt, go vet, go build, hygiene)
script/build       # go build ./... && go build -o bin/venom ./cmd/venom
                   # (script/build <ver>: release archives into dist/)
common-repo diff   # managed files vs .common-repo.yaml (CI Validate job)
```

`script/test --only unit -- -run TestName` runs one drop-in and passes the
arguments after `--` to it; `script/test --list` lists the drop-ins.

## Key libraries

- `spf13/cobra` and `spf13/pflag` — command tree and flags.
- `spf13/viper` — value resolution: flag > env > config file > `@default`.
- `charm.land/fang/v2` — styled help, completions, man pages and dispatch in
  `Execute`; `Build` returns the cobra root and viper instance instead.

## Maintaining this index

- Update the affected `AGENTS.md` files in the same change when paths,
  responsibilities, commands, dependencies, or conventions change.
- Keep indexes brief: record semantic entry points and non-obvious
  constraints; link to existing documentation instead of duplicating it.
- Add a directory index only when it provides useful navigation beyond its
  parent; omit generated, vendored, and fixture trees.
- Do not add `CLAUDE.md` files; Claude Code reads `AGENTS.md` natively, and
  a `CLAUDE.md` anywhere in the tree stops every `AGENTS.md` from loading.
