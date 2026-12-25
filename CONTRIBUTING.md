# Contributing to arrapi

The [shared rules](https://github.com/cplieger/.github/blob/main/CONTRIBUTING.md) for commits, releases, synced files and checks apply here.

## Rules

- `internal/arr` holds what the clients of Sonarr and Radarr share: who answers, the calls that are alike, and the rows both write alike. A call goes through its `Ask`, so that it speaks the right API.
- Read the Sonarr 4 contract only from Sonarr's branch `v4-develop`. The `src/Sonarr.Api.V3` of `develop` is that of Sonarr 5, which numbers series in their own order.
- Give each new row type a line in its package's `TestUpstreamSchemaDrift`, and call each new method in `TestUpstreamRequestDrift`. Otherwise a name that changes upstream reads as an empty value. A field that only one version of Sonarr sends goes into the list `others` of the other one.
- When an upstream OpenAPI document moves, change its contract in the package's `schemadrift_internal_test.go` and its `mirror` line in `.github/workflows/schema-mirror.yaml` together. `TestMirrorWorkflowMirrorsContract` fails while the two differ.
- A row that lacks what it is known by makes the whole answer an error. Never leave it out.
- The text of an error is fixed words. Never put anything of an answer, an argument or the address into it.
- New code that takes text apart gets a `testing.F` fuzz target beside its table tests.
- A workflow step writes an `::error::`, `::warning::` or `::notice::` line only through `.github/scripts/annotate.sh`, which escapes the title and message so a value cannot end the line or start another workflow command.

## Checks

- Run the shell tests for `.github/scripts/annotate.sh` with `bash tests/shell/run.sh`. CI runs them too.
- The answers in `testdata` were recorded from real servers and made anonymous. Add a field by hand as the server writes it, and keep names, ids and paths invented. `TestRecordingsHoldNothingPrivate` looks for addresses, keys and hashes.
