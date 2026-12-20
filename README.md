# onedrive-direct (`odl`)

A lightweight CLI tool (`odl`) that resolves OneDrive shared links (`1drv.ms` and `onedrive.live.com`) into direct download URLs.

## Features

- Resolves `1drv.ms` short links and `onedrive.live.com` shared URLs (both `redeem` and `resid`/`authkey` formats)
- Supports command-line arguments, stdin pipes, and interactive prompts
- Optional JSON output with file name and resolved metadata
- Standalone static binary with zero runtime dependencies

## Usage

### Resolve one or more links

```bash
odl "https://1drv.ms/..." "https://1drv.ms/..."
```

### Resolve a file inside a shared folder

```bash
odl -p "subdir/example.zip" "https://1drv.ms/f/..."
```

### Pipe from stdin

```bash
cat links.txt | odl > direct_links.txt
```

### Interactive mode

```bash
odl
```

### Output JSON metadata

```bash
odl -json "https://1drv.ms/..."
```

Example output:

```json
{"input_url":"https://1drv.ms/...","final_url":"https://onedrive.live.com/...","api_url":"https://...","name":"example.zip","download_url":"https://..."}
```

### Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-j`, `-json` | `false` | Output resolved metadata as JSON |
| `-p`, `-path` | `""` | Relative file path inside a shared folder |
| `-t`, `-timeout` | `30s` | HTTP request timeout |
| `-v`, `-version` | `false` | Print version |

Errors are written to `stderr`, and `odl` exits with a non-zero status code if any link fails to resolve.

## Install & Build

Requires Go 1.24+.

```bash
# Install directly
go install github.com/ningfei/onedrive-direct/cmd/odl@latest

# Run tests
go test -v ./...

# Build for current platform (outputs ./odl)
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" ./cmd/odl

# Cross-compile
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/odl-darwin-arm64 ./cmd/odl
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/odl-linux-amd64 ./cmd/odl
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/odl-windows-amd64.exe ./cmd/odl
```

## License

[MIT](LICENSE)
