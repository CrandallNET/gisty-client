# gisty

`gisty` is a small CLI client for [https://gisty.link](https://gisty.link).

![happy.png|200](happy.png)

It uploads text content with `gisty put` and retrieves raw content with
`gisty get`.

## Building

The repository includes a `Makefile` that keeps Go build state inside the
workspace.

```bash
make
```

That builds the `gisty` binary in the repository root.

Other useful targets:

```bash
make test
make clean
```

If you prefer to invoke Go directly, the equivalent build command is:

```bash
go build -o gisty .
```

## Basic usage

Show help:

```bash
./gisty help
./gisty get --help
./gisty put --help
```

Upload content from standard input:

```bash
echo "hello from gisty" | ./gisty put
```

Upload content from a file:

```bash
./gisty put --file notes.txt
./gisty put -f notes.txt
```

The legacy positional file argument is still supported:

```bash
./gisty put notes.txt
```

Request delete-on-read behavior when uploading:

```bash
echo "one-time secret" | ./gisty put --delete-after-read
./gisty put -d -f notes.txt
```

Download raw content to standard output:

```bash
./gisty get abc123
./gisty get https://gisty.link/abc123
./gisty get https://gisty.link/abc123/raw
```

Download raw content directly into a file:

```bash
./gisty get --file output.txt abc123
./gisty get -f output.txt abc123
```

Override the target service URL for a single command:

```bash
./gisty put -u https://example.test -f notes.txt
./gisty get -u https://example.test abc123
```

Set a custom HTTP timeout:

```bash
./gisty put -t 45s -f notes.txt
./gisty get -t 10s abc123
```

## Command flags

`gisty get` supports:

- `-f`, `--file`: write the downloaded raw content to a file instead of stdout
- `-u`, `--url`: override the base service URL for that command
- `-t`, `--timeout`: set the HTTP timeout

`gisty put` supports:

- `-f`, `--file`: read upload content from a file instead of stdin
- `-u`, `--url`: override the base service URL for that command
- `-t`, `--timeout`: set the HTTP timeout
- `-d`, `--delete-after-read`: request delete-on-read behavior

`gisty put` rejects using both `--file` and a positional input file in the
same command because that would make the input source ambiguous.

## Configuration

`gisty` supports a YAML config file that can override:

- `url`: the default base service URL
- `png_file`: the PNG rendered by the root help screen

Config files are checked in this precedence order:

1. `./gisty.yaml`
2. `$HOME/.config/gisty/gisty.yaml`
3. `$HOME/.gisty.yaml`

The first file found wins.

An example config file is included as [`gisty.yaml.example`](vscode://file//Users/ken/Dev/gisty-client/gisty.yaml.example).

Example:

```yaml
url: https://gisty.link
png_file: Rackspace.png
```

PNG image paths are resolved relative to the config file that declares them.

Command-line flags still override config values for a single invocation. In particular, `-u` / `--url` always overrides a configured `url`.

