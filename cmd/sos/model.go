package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/DonaldMurillo/system-one-playground/internal/sosgguf"
)

const modelUsage = `usage: sos model COMMAND [flags]

commands:
  status                         show installed local English model status and cache location
  path                           print the resolved local model path (exit 1 if none installed)
  install [--url U] [--sha256 H] [--filename F]
                                 download and verify the local English GGUF model into the cache
  verify [PATH] [--sha256 H]     check GGUF readability and optional SHA-256 digest
`

func cmdModel(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, modelUsage)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "status":
		cacheDir, _ := sosgguf.DefaultCacheDir()
		resolved := sosgguf.ResolveModelPath("")
		if resolved == "" {
			fmt.Fprintf(stdout, "local neural model: not installed\n")
			if cacheDir != "" {
				fmt.Fprintf(stdout, "cache directory:    %s\n", cacheDir)
			}
			fmt.Fprintf(stdout, "default release:    %s (%s)\n", sosgguf.DefaultReleaseModel.Name, sosgguf.DefaultReleaseModel.Description)
			fmt.Fprintf(stdout, "install command:    sos model install\n")
			return 0
		}
		info, err := os.Stat(resolved)
		if err != nil {
			fmt.Fprintf(stderr, "sos: model status: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "local neural model: installed\n")
		fmt.Fprintf(stdout, "path:               %s\n", resolved)
		fmt.Fprintf(stdout, "size:               %.1f MB\n", float64(info.Size())/(1024*1024))
		return 0

	case "path":
		resolved := sosgguf.ResolveModelPath("")
		if resolved == "" {
			fmt.Fprintln(stderr, "sos: model path: no local neural model installed (run `sos model install`)")
			return 1
		}
		fmt.Fprintln(stdout, resolved)
		return 0

	case "install":
		flags := flag.NewFlagSet("model install", flag.ContinueOnError)
		flags.SetOutput(stderr)
		url := flags.String("url", sosgguf.DefaultReleaseModel.URL, "GGUF download URL")
		sha := flags.String("sha256", sosgguf.DefaultReleaseModel.SHA256, "expected SHA-256 hex digest")
		filename := flags.String("filename", sosgguf.DefaultReleaseModel.Filename, "target filename inside cache")
		if err := flags.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		cacheDir, err := sosgguf.DefaultCacheDir()
		if err != nil {
			fmt.Fprintf(stderr, "sos: model install: %v\n", err)
			return 1
		}
		dst := filepath.Join(cacheDir, filepath.Base(*filename))
		fmt.Fprintf(stdout, "Downloading %s -> %s ...\n", *url, dst)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		if err := sosgguf.DownloadModel(ctx, *url, dst, *sha); err != nil {
			fmt.Fprintf(stderr, "sos: model install: %v\n", err)
			return 1
		}
		sum, err := fileSHA256(dst)
		if err != nil {
			fmt.Fprintf(stderr, "sos: model install: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Installed %s (sha256 %s)\n", dst, sum)
		return 0

	case "verify":
		flags := flag.NewFlagSet("model verify", flag.ContinueOnError)
		flags.SetOutput(stderr)
		sha := flags.String("sha256", "", "expected SHA-256 hex digest")
		if err := flags.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		target := ""
		if flags.NArg() > 0 {
			target = flags.Arg(0)
		} else {
			target = sosgguf.ResolveModelPath("")
		}
		if target == "" {
			fmt.Fprintln(stderr, "sos: model verify: no model path specified or installed")
			return 1
		}
		if *sha != "" {
			if err := sosgguf.VerifySHA256(target, *sha); err != nil {
				fmt.Fprintf(stderr, "sos: model verify: %v\n", err)
				return 1
			}
		}
		f, err := sosgguf.ReadGGUFFile(target)
		if err != nil {
			fmt.Fprintf(stderr, "sos: model verify: %v\n", err)
			return 1
		}
		sum, _ := fileSHA256(target)
		fmt.Fprintf(stdout, "OK %s (GGUF v%d, %d tensors, sha256 %s)\n", target, f.Version, len(f.Tensors), sum)
		return 0

	default:
		fmt.Fprintf(stderr, "sos: model: unknown subcommand %q\n%s", sub, modelUsage)
		return 2
	}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
