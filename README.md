# zipr

`zipr` is a small, dependency-free Go utility for everyday ZIP work. It can
create source archives, preview archive contents, list entries, check CRCs,
extract with path traversal protections, and write SHA-256 sidecars.

## Install or run

```sh
go install ./cmd/zipr
# or, from this directory:
go run ./cmd/zipr help
```

## Create an archive

```sh
zipr create -source . -o project-sources.zip
zipr create -source . -o release.zip -compression store
zipr create -source . -o backup.zip -level 9 -manifest -sha256
zipr create -source . -o project.zip -dry-run
```

Creation excludes common dependency, build, cache, local data, credential, and
archive output paths by default. A `.zipignore` in the source root adds project
rules. Use `-ignore path` to select another file, `-ignore ''` to use only
built-in rules, or `-exclude 'pattern,other/**'` to add command-line rules.
`-include 'src/**,pkg/**'` limits the archive to matching paths.

Ignore syntax supports blank lines, `#` comments, `*` and `?` globs, slashless
patterns that match any path component, `/root-anchored` patterns, folder
patterns, and `!` negations. Later rules override earlier matching rules.
Negations can include a child of an ignored folder because traversal continues
through ignored folders.

## Inspect, verify, and extract

```sh
zipr list -f project-sources.zip
zipr verify -f project-sources.zip
zipr extract -f project-sources.zip -to ./unpacked
zipr extract -f project-sources.zip -to ./unpacked -overwrite
```

Extraction rejects path traversal and symlink entries. By default it stops at
100,000 files or 4 GiB expanded data; use `-max-files 0 -max-mib 0` to disable
those limits. Existing files are preserved unless `-overwrite` is specified.

## Go API

```go
report, err := archive.Create(archive.Options{
    Root:        ".",
    Destination: "project-sources.zip",
    IgnoreFile:  ".zipignore",
    Compression: "deflate", // or "store"
    Manifest:    true,
    Checksum:    true,
})
```

The package also exposes `Plan`, `List`, `Verify`, and `Extract`. The module
uses only the Go standard library.
