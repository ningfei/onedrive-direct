package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"onedrive-direct/internal/onedrive"
)

var version = "dev"

type cliOptions struct {
	jsonOutput bool
	relPath    string
	timeout    time.Duration
}

func main() {
	var opts cliOptions
	var showVersion bool

	flag.BoolVar(&opts.jsonOutput, "json", false, "output resolved metadata as JSON")
	flag.BoolVar(&opts.jsonOutput, "j", false, "output resolved metadata as JSON (shorthand)")
	flag.StringVar(&opts.relPath, "path", "", "relative file path inside a shared folder")
	flag.StringVar(&opts.relPath, "p", "", "relative file path inside a shared folder (shorthand)")
	flag.DurationVar(&opts.timeout, "timeout", 30*time.Second, "HTTP request timeout")
	flag.DurationVar(&opts.timeout, "t", 30*time.Second, "HTTP request timeout (shorthand)")
	flag.BoolVar(&showVersion, "version", false, "print version")
	flag.BoolVar(&showVersion, "v", false, "print version (shorthand)")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [flags] [url ...]\n\n", os.Args[0])
		fmt.Fprintln(os.Stderr, "Resolve OneDrive shared links (1drv.ms / onedrive.live.com) to direct download URLs.")
		fmt.Fprintln(os.Stderr, "\nFlags:")
		fmt.Fprintln(os.Stderr, "  -j, -json               output resolved metadata as JSON")
		fmt.Fprintln(os.Stderr, "  -p, -path path          relative file path inside a shared folder")
		fmt.Fprintln(os.Stderr, "  -t, -timeout duration   HTTP request timeout (default 30s)")
		fmt.Fprintln(os.Stderr, "  -v, -version            print version")
	}
	flag.Parse()

	if showVersion {
		fmt.Fprintln(os.Stdout, version)
		return
	}

	if opts.timeout <= 0 {
		fmt.Fprintf(os.Stderr, "error: timeout must be greater than 0 (got %s)\n", opts.timeout)
		os.Exit(2)
	}

	resolver := onedrive.NewResolver(opts.timeout)
	ctx := context.Background()

	args := flag.Args()
	var failed bool

	switch {
	case len(args) > 0:
		for _, rawURL := range args {
			if !processURL(ctx, resolver, rawURL, opts, false, os.Stdout, os.Stderr) {
				failed = true
			}
		}
	case isTerminal(os.Stdin):
		fmt.Fprint(os.Stdout, "Enter OneDrive URL: ")
		reader := bufio.NewReader(os.Stdin)
		line, err := reader.ReadString('\n')
		if err != nil && !isEOFWithContent(err, line) {
			fmt.Fprintf(os.Stderr, "failed to read input: %v\n", err)
			os.Exit(1)
		}
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if !processURL(ctx, resolver, trimmed, opts, true, os.Stdout, os.Stderr) {
				failed = true
			}
		}
	default:
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			if !processURL(ctx, resolver, line, opts, false, os.Stdout, os.Stderr) {
				failed = true
			}
		}
		if err := scanner.Err(); err != nil {
			fmt.Fprintf(os.Stderr, "failed to read stdin: %v\n", err)
			os.Exit(1)
		}
	}

	if failed {
		os.Exit(1)
	}
}

func processURL(ctx context.Context, resolver *onedrive.Resolver, rawURL string, opts cliOptions, interactive bool, stdout, stderr io.Writer) bool {
	res, err := resolver.ResolvePath(ctx, rawURL, opts.relPath)
	if err != nil {
		fmt.Fprintf(stderr, "error [%s]: %v\n", rawURL, err)
		return false
	}

	if opts.jsonOutput {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(res); err != nil {
			fmt.Fprintf(stderr, "error encoding JSON: %v\n", err)
			return false
		}
		return true
	}

	if interactive {
		if res.FileName != "" {
			fmt.Fprintf(stdout, "File Name: %s\n", res.FileName)
		}
		fmt.Fprintf(stdout, "Download URL: %s\n", res.DownloadURL)
	} else {
		fmt.Fprintln(stdout, res.DownloadURL)
	}
	return true
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func isEOFWithContent(err error, s string) bool {
	return err == io.EOF && len(strings.TrimSpace(s)) > 0
}
