# Changelog
All notable changes to this project will be documented in this file. See [conventional commits](https://www.conventionalcommits.org/) for commit guidelines.

- - -
## v0.12.1 - 2026-12-30
#### Bug Fixes
- (**deps**) migrate to charm.land/fang/v2 and refresh Go dependencies - (4008870) - Jacob Alheid
#### Miscellaneous Chores
- (**deps**) bump Go toolchain pin to 1.26.12 - (72cc93c) - Jacob Alheid

- - -

## v0.12.0 - 2026-12-18
#### Features
- (**cli**) publish generator release binaries - (9f2652e) - Jacob Alheid

- - -

## v0.11.1 - 2026-12-17
#### Bug Fixes
- preserve shared viper flag defaults and resolve WithViper env overrides - (3382cfc) - Jacob Alheid
- refine config command parameter resolution, redaction and table header - (c27d8e8) - Jacob Alheid, *Claude*

- - -

## v0.11.0 - 2026-12-12
#### Features
- (**config**) report command parameters and value origins - (88bddbb) - Jacob Alheid
#### Bug Fixes
- (**config**) avoid binding env vars on shared viper during reports - (38cfa04) - Jacob Alheid
#### Documentation
- (**config**) align parameter reporting guidance - (aa407c4) - Jacob Alheid
- (**spec**) list plain command parameters in the config command - (c260692) - Jacob Alheid
- document wrapped exit codes, duplicate command paths and required lists - (7a017eb) - Jacob Alheid, *Claude Fable 5.2*
#### Tests
- (**config**) align text output assertions with ConfigTextOutput - (0eea43b) - Jacob Alheid
- (**config**) cover plain parameter reports and value origins - (d6ef336) - Jacob Alheid

- - -

## v0.10.3 - 2026-12-09
#### Bug Fixes
- reject an unusable environment or config value for a numeric, bool or duration flag - (670c250) - Jacob Alheid

- - -

## v0.10.2 - 2026-12-09
#### Bug Fixes
- leave multi-line and tabbed error messages unchanged - (265396d) - Jacob Alheid, *Claude Fable 5.2*
- print a command's error to stderr once, unchanged - (4480023) - Jacob Alheid, *Claude Fable 5.2*

- - -

## v0.10.1 - 2026-12-09
#### Bug Fixes
- reject every parameter Index outside 1 to the parameter count - (2ea07fa) - Jacob Alheid, *Claude Fable 5.2*
- pass positional arguments at their place in the signature - (a2e76d1) - Jacob Alheid, *Claude Fable 5.2*

- - -

## v0.10.0 - 2026-12-09
#### Features
- (**gen**) warn about Execute and Build calls that were not recognised - (4aebada) - Jacob Alheid, *Claude Fable 5.2*
#### Bug Fixes
- (**gen**) validate flag names and shorthands at generate time - (cd99bf6) - Jacob Alheid, *Claude Fable 5.2*
- (**gen**) reject parameters that would share one annotation comment - (4e56b8a) - Jacob Alheid, *Claude Fable 5.2*
- (**gen**) render parameter types as Go source and reject unsupported ones - (6b411a9) - Jacob Alheid, *Claude Fable 5.2*
- match registered names to the Go runtime's function names - (e400756) - Jacob Alheid, *Claude Fable 5.2*
#### Documentation
- align spec headers with generate-time validation - (ac48ce2) - Jacob Alheid, *Claude Fable 5.2*
- list the call shapes venom generate recognises - (c45529d) - Jacob Alheid, *Claude Fable 5.2*

- - -

## v0.9.1 - 2026-12-09
#### Bug Fixes
- reject two functions that map to the same command path - (b0dcf0b) - Jacob Alheid, *Claude Fable 5.2*
#### Documentation
- tell settings, parameters, the source and the config command as one story - (bbe1f4f) - Jacob Alheid
- show a live parameter and the built-in config command in the examples - (1aeb627) - Jacob Alheid
#### Tests
- add an Example of a live parameter and a plain parameter reading a Source - (0562985) - Jacob Alheid
#### Miscellaneous Chores
- anchor the venom binary ignore and drop observed from spec headers - (d1873c7) - Jacob Alheid, *Claude Fable 5.2*

- - -

## v0.9.0 - 2026-12-03
#### Features
- live command parameters of type *venom.Setting[T] - (3f00343) - Jacob Alheid
#### Bug Fixes
- never include conversion error text for secret values - (cc5c5eb) - Jacob Alheid

- - -

## v0.8.0 - 2026-12-03
#### Features
- add an opt-in built-in config command for settings - (662a0d4) - Jacob Alheid

- - -

## v0.7.0 - 2026-12-03
#### Features
- command parameters read the dynamic Source - (3088ec4) - Jacob Alheid
#### Documentation
- make the toxin example signal only for its key and skip unchanged values - (1c4ecb9) - Jacob Alheid
- state the Lookup contract against the local cache and toxin's cold-cache misses - (0062e61) - Jacob Alheid
- document setting precedence, names, liveness and real sources - (e0e30c3) - Jacob Alheid
- add the livesource example - (9dd1967) - Jacob Alheid
- add a toxin source example as a nested module - (7bed5f4) - Jacob Alheid
- point agents at the yass CLI and its citation lines - (61fcd6f) - Jacob Alheid
#### Tests
- unregister OnChange subscribers and copy the initial map in example sources - (9b20e62) - Jacob Alheid
- add a Setting example with an in-memory source - (5b50b6b) - Jacob Alheid
#### Continuous Integration
- test nested example modules and document regenerating example/toxin - (9ac59c4) - Jacob Alheid
- build and vet nested example modules in script/test - (a90e3d5) - Jacob Alheid

- - -

## v0.6.3 - 2026-12-02
#### Bug Fixes
- (**gen**) parse the go.mod module directive properly - (8c078be) - Jacob Alheid, *Claude Fable 5.2*
- (**gen**) match functions only and process files in name order - (a6d22e7) - Jacob Alheid, *Claude Fable 5.2*
- (**gen**) discover Execute and Build chained on venom.New - (7b574e5) - Jacob Alheid, *Claude Fable 5.2*
- (**gen**) discover only venom Execute and Build calls - (c8dabe5) - Jacob Alheid, *Claude Fable 5.2*
#### Documentation
- note that a test now checks the generated examples - (5b0163c) - Jacob Alheid, *Claude Fable 5.2*
#### Tests
- (**gen**) check every example program against its committed output - (ec77cef) - Jacob Alheid
- (**gen**) regenerate the example programs against committed output - (55cd9f4) - Jacob Alheid, *Claude Fable 5.2*

- - -

## v0.6.2 - 2026-12-02
#### Bug Fixes
- (**command**) return an error for an unsupported positional type - (293dc9b) - Jacob Alheid, *Claude Fable 5.2*
- (**command**) reject an unset required []string flag - (b4fd70f) - Jacob Alheid, *Claude Fable 5.2*
- (**command**) merge a parent command into its placeholder - (2448c72) - Jacob Alheid, *Claude Fable 5.2*

- - -

## v0.6.1 - 2026-12-02
#### Bug Fixes
- (**cli**) print venom command errors once without usage - (45051af) - Jacob Alheid, *Claude Fable 5.2*
- (**registry**) panic with a venom message on Register(nil) - (160d9dd) - Jacob Alheid, *Claude Fable 5.2*
- (**registry**) require variadic positional to be last at any position - (ada3df7) - Jacob Alheid, *Claude Fable 5.2*
- (**runtime**) honour wrapped ExitCoder errors in exit code - (36aa10a) - Jacob Alheid, *Claude Fable 5.2*

- - -

## v0.6.0 - 2026-12-01
#### Features
- secret settings and load-once registries - (79ce68a) - Jacob Alheid, *Claude Fable 5.2*
- namespaced settings and deferred settings load errors - (34f6d6a) - Jacob Alheid, *Claude Fable 5.2*
- settings that are not flags, with an optional dynamic source - (961cb8b) - Jacob Alheid, *Claude Fable 5.2*
#### Documentation
- pin v-prefixed versions and document the new tooling - (cb375b1) - Jacob Alheid, *Claude Fable 5.2*
#### Continuous Integration
- adopt common-repo release, mise and renovate upstreams - (64f8fbb) - Jacob Alheid, *Claude Fable 5.2*

- - -

Changelog generated by [cocogitto](https://github.com/cocogitto/cocogitto).
