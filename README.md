# zipr

`zipr` is a Go archive utility with no third-party Go modules. It creates ZIP,
TAR, TAR.GZ, GZIP, and 7z archives, and lists, verifies, and extracts those
formats plus RAR archives. ZIP, TAR, TAR.GZ, and GZIP use Go's standard
library. 7z and RAR use an optional `7zz`, `7z`, or `bsdtar` executable found
on `PATH`; RAR creation is not supported. A backend may support only a subset
of formats, so zipr reports a tool error when the selected executable cannot
handle the requested archive.

## Install or run

```sh
go install ./cmd/zipr
go run ./cmd/zipr help
zipr version
zipr build
```

`version` reports the release version, or a development version derived from
the current VCS revision. `build` reports the version, build timestamp, Go
version, target platform, and VCS state. Normal Go builds embed VCS metadata
automatically; the timestamp comes from the installed executable. Release
builds can override the values with `-ldflags '-X main.version=v1.2.3 -X main.build=release-42'`.

## Create

```sh
zipr zip -source . -o project.zip
zipr zip
zipr zip -source . -o backup.tar.gz -manifest -sha256
zipr zip -source . -o source.tar -format tar
zipr zip -source ./notes.txt -o notes.txt.gz -format gzip
zipr zip -source . -o release.7z
zipr zip -source . -o project.zip -dry-run
```

When `-o` is omitted, zipr writes `<source-directory>-archive.zip` in the
current working directory. When `-source` is omitted, the source is `.`. The
output extension selects the format. Use `-format` for an explicit format
or an extensionless output. GZIP is a single-file stream, so its source must
resolve to exactly one included file. RAR creation is read-only and returns an
error. `-compression deflate|store` applies to ZIP only.

Creation excludes common dependency, build, cache, local data, credential, and
archive output paths by default. The CLI reads `.zipignore` from the current
working directory by default, even when `-source` points elsewhere. Use
`-ignore path` to select another path relative to the current working directory,
`-ignore ''` to use only built-in rules, or `-exclude 'pattern,other/**'` to
add command-line rules.
`-include 'src/**,pkg/**'` limits the archive to matching paths.

## List, verify, and extract

```sh
zipr list -f project.zip
zipr verify -f backup.tar.gz
zipr unzip -f project.7z -to ./unpacked
zipr unzip -f https://example.org/backup.tar.gz -to ./unpacked
```

`create` and `extract` remain available as aliases for `zip` and `unzip`.

List, verify, and extract accept local paths and HTTP(S) URLs. Remote archives
are downloaded to a temporary file, with a 2 GiB default download limit; set
`-max-download-mib` to change it. Use `-format` when an input path or URL does
not have a recognized extension.

Extraction rejects traversal paths and symlinks. ZIP and TAR extraction honors
the file-count and expanded-size limits (`100,000` files and 4 GiB by default).
Existing files are preserved unless `-overwrite` is specified. External-tool
extraction is staged in a temporary directory before files are copied into the
destination.

## Go API

The existing `Create`, `List`, `Verify`, and `Extract` entry points remain
available. `Options.Format`, `ExtractOptions.Format`, `ListWithOptions`, and
`VerifyWithOptions` provide explicit format selection and remote download
limits. Formats are `zip`, `tar`, `tar.gz` (`tgz` alias), `gzip` (`gz` alias),
`7z`, and `rar`.
