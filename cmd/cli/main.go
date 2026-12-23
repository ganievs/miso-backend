package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"miso/internal/provider"

	"github.com/urfave/cli/v2"
)

func main() {
	if err := newApp().Run(os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func newApp() *cli.App {
	return &cli.App{
		Name:    "miso-cli",
		Usage:   "CLI for the miso Terraform registry",
		Version: "0.1.0",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "registry",
				Aliases: []string{"r"},
				Usage:   "registry base URL (e.g. https://registry.example.com)",
				EnvVars: []string{"MISO_REGISTRY"},
			},
			&cli.StringFlag{
				Name:    "token",
				Aliases: []string{"t"},
				Usage:   "bearer token for authentication",
				EnvVars: []string{"MISO_TOKEN"},
			},
		},
		Commands: []*cli.Command{
			{
				Name:  "provider",
				Usage: "manage providers",
				Subcommands: []*cli.Command{
					publishProviderCmd(),
				},
			},
		},
	}
}

func publishProviderCmd() *cli.Command {
	return &cli.Command{
		Name:  "publish",
		Usage: "publish a provider version platform to the registry",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:     "namespace",
				Aliases:  []string{"n"},
				Usage:    "provider namespace",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "type",
				Aliases:  []string{"p"},
				Usage:    "provider type name (e.g. aws, azurerm)",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "version",
				Aliases:  []string{"v"},
				Usage:    "semantic version (e.g. 1.0.0)",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "os",
				Aliases:  []string{"o"},
				Usage:    "target operating system (e.g. linux, darwin, windows)",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "arch",
				Aliases:  []string{"a"},
				Usage:    "target architecture (e.g. amd64, arm64)",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "archive",
				Usage:    "path to the provider zip archive",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "shasums",
				Required: true,
				Usage:    "path to the SHA256SUMS file (shasum is extracted automatically)",
			},
			&cli.StringFlag{
				Name:     "shasums-sig",
				Required: true,
				Usage:    "path to the SHA256SUMS.sig file",
			},
			&cli.StringSliceFlag{
				Name:  "protocols",
				Usage: "supported Terraform provider protocol versions (repeatable)",
				Value: cli.NewStringSlice("5.1"),
			},
			&cli.StringFlag{
				Name:     "signing-key",
				Required: true,
				Usage:    "path to a JSON file containing GPG signing keys [{\"key_id\":\"...\",\"ascii_armor\":\"...\"}]",
			},
		},
		Action: runPublishProvider,
	}
}

type metadataRequest struct {
	Protocols   []string             `json:"protocols"`
	Shasum      string               `json:"shasum"`
	SigningKeys provider.SigningKeys `json:"signing_keys"`
}

func runPublishProvider(c *cli.Context) error {
	registry := c.String("registry")
	if registry == "" {
		return fmt.Errorf("--registry is required (or set MISO_REGISTRY)")
	}
	registry = strings.TrimRight(registry, "/")

	token := c.String("token")

	ns := c.String("namespace")
	typ := c.String("type")
	ver := c.String("version")
	osName := c.String("os")
	arch := c.String("arch")
	archivePath := c.String("archive")
	shasumsPath := c.String("shasums")
	sigPath := c.String("shasums-sig")
	protocols := c.StringSlice("protocols")
	signingKeyPath := c.String("signing-key")

	base := fmt.Sprintf("%s/v1/providers/%s/%s/%s/%s/%s", registry, ns, typ, ver, osName, arch)

	if token == "" {
		return fmt.Errorf("--token is required (or set MISO_TOKEN)")
	}
	filename := fmt.Sprintf("terraform-provider-%s_%s_%s_%s.zip", typ, ver, osName, arch)
	shasum, err := extractShasum(shasumsPath, filename)
	if err != nil {
		return fmt.Errorf("extract shasum: %w", err)
	}
	keys, err := loadSigningKeys(signingKeyPath)
	if err != nil {
		return fmt.Errorf("load signing key: %w", err)
	}
	if len(keys.GPGPublicKeys) == 0 {
		return fmt.Errorf("at least one signing key is required")
	}

	for _, file := range []struct{ endpoint, path string }{
		{"archive", archivePath},
		{"shasums", shasumsPath},
		{"shasums-sig", sigPath},
	} {
		fmt.Printf("Uploading %s: %s\n", file.endpoint, file.path)
		if err := putFile(token, base+"/"+file.endpoint, file.path); err != nil {
			return fmt.Errorf("upload %s: %w", file.endpoint, err)
		}
	}

	fmt.Println("Publishing metadata...")
	meta := metadataRequest{
		Protocols:   protocols,
		Shasum:      shasum,
		SigningKeys: keys,
	}
	if err := postJSON(token, base+"/metadata", meta); err != nil {
		return fmt.Errorf("publish metadata: %w", err)
	}
	fmt.Printf("Done. Provider %s/%s %s (%s/%s) published successfully.\n", ns, typ, ver, osName, arch)
	return nil
}

// putFile streams a local file to a PUT endpoint.
func putFile(token, url, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	req, err := http.NewRequest(http.MethodPut, url, f)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// postJSON marshals v and sends it as a POST with application/json content type.
func postJSON(token, url string, v interface{}) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

// extractShasum parses a SHA256SUMS file and returns the checksum for filename.
// The file format is "<hex>  <filename>" per line (standard sha256sum output).
func extractShasum(shasumsPath, filename string) (string, error) {
	f, err := os.Open(shasumsPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		// The second field may have a leading '*' (binary mode indicator).
		name := strings.TrimLeft(fields[1], "*")
		if name == filename {
			return fields[0], nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("no entry for %q found in %s", filename, shasumsPath)
}

// loadSigningKeys reads a JSON file containing an array of GPG public key objects.
func loadSigningKeys(path string) (provider.SigningKeys, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return provider.SigningKeys{}, err
	}

	// Support two formats:
	//   array:  [{"key_id":"...","ascii_armor":"..."}]
	//   object: {"gpg_public_keys":[...]}
	var keys provider.SigningKeys
	if err := json.Unmarshal(data, &keys); err == nil && keys.GPGPublicKeys != nil {
		return keys, nil
	}

	var arr []provider.GpgPublicKeys
	if err := json.Unmarshal(data, &arr); err != nil {
		return provider.SigningKeys{}, fmt.Errorf("signing key file must be a JSON array or object with gpg_public_keys: %w", err)
	}
	return provider.SigningKeys{GPGPublicKeys: arr}, nil
}
