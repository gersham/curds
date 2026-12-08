# Releasing curds

Curds uses Go-compatible calendar versions: **`v0.YYYYMMDD.N`**.

- `YYYYMMDD` is the release date in UTC.
- `N` starts at `0` and increments for another release on the same day.
- Keep the leading `v0`: the module is `github.com/gersham/curds`, without
  a major-version path suffix. A year-led major version would require
  changing that module path under [Go's version rules](https://go.dev/ref/mod#major-version-suffixes).
- Do not change or delete published tags. Earlier releases, including
  `v0.8.0`, remain available.

For example, releases on October 8, 2026 are `v0.20261008.0`,
`v0.20261008.1`, and so on. The next day's first release is `v0.20261009.0`.

## Procedure

1. Inspect the working tree and remote tags. Choose the next unused version
   for the UTC release date; preserve any unrelated changes.
2. Update `version` in `cmd/curds/main.go` without the leading `v`, add the
   changelog entry, and refresh the version in `skill/reference.md` and the
   pinned README installation example.
3. Run `go test ./...`, `go vet ./...`, and build `./cmd/curds`. Verify
   `curds -version` matches the chosen version. Run any checks required by
   the actual code changes.
4. Commit the scoped files on `main`. Create an annotated tag named exactly
   `v` plus the CLI version. Push the commit and tag together with an atomic
   push. Do not force-update a published tag.
5. Publish the GitHub release for the existing tag, using the changelog
   entry and verification evidence. This repository's releases include
   source archives; prebuilt binaries are optional and must be identified
   by platform when supplied.
6. Verify the remote `main` and peeled tag point to the tested commit, the
   GitHub release is published, and the version resolves as a Go module.

Pinned installation:

```bash
go install github.com/gersham/curds/cmd/curds@v0.20261208.1
```
