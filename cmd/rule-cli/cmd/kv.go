package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/spf13/cobra"
	"rule-router/internal/logger"
	"rule-router/internal/rule"
	"rule-router/internal/rulebucket"
)

var kvCmd = &cobra.Command{
	Use:   "kv",
	Short: "Manage rules stored in NATS KV",
	Long:  `Commands for pushing rules to a NATS KV bucket and pulling them back.`,
	Run: func(cmd *cobra.Command, args []string) {
		cmd.Help()
	},
}

var kvPushCmd = &cobra.Command{
	Use:   "push <file-or-dir>",
	Short: "Push rule files to a NATS KV bucket",
	Long: `Reads YAML rule files and writes them to the configured NATS KV bucket.
The KV key is the file name without its extension; the directory is not
part of the key:

  sensors/tank.yaml       -> tank
  alerts/critical.yml     -> critical
  routing.yaml            -> routing

Keep file names unique across the directories you push to one bucket, or a
later push overwrites an earlier one. --dry-run prints the file -> key mapping.

When given a directory, pushes all *.yaml and *.yml files in that directory
(non-recursive). To push a nested structure, push each directory separately.`,
	Args: cobra.ExactArgs(1),
	RunE: runKVPush,
}

var kvPullCmd = &cobra.Command{
	Use:   "pull <dir>",
	Short: "Save the rules in a NATS KV bucket as files",
	Long: `Writes every key in the bucket to <dir>/<key>.yaml, exactly as stored, so that
pushing the directory back restores the same keys. Files that already exist are
left alone, and the command stops before writing anything, unless --force is set.`,
	Args: cobra.ExactArgs(1),
	RunE: runKVPull,
}

func init() {
	for _, c := range []*cobra.Command{kvPushCmd, kvPullCmd} {
		c.Flags().StringP("url", "s", "nats://localhost:4222", "NATS server URL")
		c.Flags().String("creds", "", "NATS credentials file")
		c.Flags().StringP("bucket", "b", "rules", "KV bucket name")
	}
	kvPullCmd.Flags().Bool("force", false, "Overwrite files that already exist")
	kvPushCmd.Flags().Bool("dry-run", false, "Show what would be pushed without writing")

	kvCmd.AddCommand(kvPushCmd, kvPullCmd)
}

// connectJetStream dials NATS. The caller closes the connection.
func connectJetStream(natsURL, credsFile string) (*nats.Conn, jetstream.JetStream, error) {
	var opts []nats.Option
	if credsFile != "" {
		opts = append(opts, nats.UserCredentials(credsFile))
	}
	nc, err := nats.Connect(natsURL, opts...)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to connect to NATS at %s: %w", natsURL, err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, nil, fmt.Errorf("failed to create JetStream interface: %w", err)
	}
	return nc, js, nil
}

func runKVPull(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	dir := args[0]
	natsURL, _ := cmd.Flags().GetString("url")
	credsFile, _ := cmd.Flags().GetString("creds")
	bucket, _ := cmd.Flags().GetString("bucket")
	force, _ := cmd.Flags().GetBool("force")

	nc, js, err := connectJetStream(natsURL, credsFile)
	if err != nil {
		return err
	}
	defer nc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := js.KeyValue(ctx, bucket)
	if err != nil {
		return fmt.Errorf("failed to open KV bucket %q: %w", bucket, err)
	}
	keys, err := store.Keys(ctx)
	if errors.Is(err, jetstream.ErrNoKeysFound) {
		fmt.Printf("KV bucket %q has no rules\n", bucket)
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to list keys in %q: %w", bucket, err)
	}

	// Read and check everything first, so a refusal leaves no partial result.
	files := make(map[string][]byte, len(keys))
	for _, key := range keys {
		// A key may contain "/", which would name a path outside dir.
		if strings.Contains(key, "/") {
			return fmt.Errorf("key %q contains \"/\" and cannot be saved as a file", key)
		}
		entry, err := store.Get(ctx, key)
		if err != nil {
			return fmt.Errorf("failed to read key %q: %w", key, err)
		}
		path := filepath.Join(dir, key+".yaml")
		if _, err := os.Stat(path); err == nil && !force {
			return fmt.Errorf("%s already exists; use --force to overwrite", path)
		}
		files[path] = entry.Value()
	}

	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for path, data := range files {
		if err := os.WriteFile(path, data, 0644); err != nil {
			return err
		}
		fmt.Printf("  %s\n", path)
	}
	fmt.Printf("\nPulled %d file(s) from KV bucket %q\n", len(files), bucket)
	return nil
}

func runKVPush(cmd *cobra.Command, args []string) error {
	target := args[0]
	natsURL, _ := cmd.Flags().GetString("url")
	credsFile, _ := cmd.Flags().GetString("creds")
	bucket, _ := cmd.Flags().GetString("bucket")
	dryRun, _ := cmd.Flags().GetBool("dry-run")

	// Collect files to push
	files, baseDir, err := collectFiles(target)
	if err != nil {
		return err
	}

	if len(files) == 0 {
		return fmt.Errorf("no YAML rule files found in %s", target)
	}

	// Create a rules loader for validation
	log := logger.NewBootstrap()
	// Validate as the router will: KV rules may not use ${VAR}.
	rulesLoader := rule.NewLoader(log, []string{}).DisallowEnv()

	// Validate all files first
	type fileToPush struct {
		path string
		key  string
		data []byte
	}

	var pushList []fileToPush

	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", file, err)
		}

		key := pathToKey(file, baseDir)

		// Validate the rules
		_, err = rulesLoader.ParseAndValidateYAML(data, file)
		if err != nil {
			return fmt.Errorf("validation failed for %s: %w", file, err)
		}
		if err := rule.CheckStrict(data); err != nil {
			return fmt.Errorf("validation failed for %s: %w", file, err)
		}

		pushList = append(pushList, fileToPush{path: file, key: key, data: data})
	}

	// Dry run: just show what would be pushed
	if dryRun {
		fmt.Printf("Would push %d file(s) to KV bucket %q:\n", len(pushList), bucket)
		for _, f := range pushList {
			fmt.Printf("  %s -> %s\n", f.path, f.key)
		}
		return nil
	}

	nc, js, err := connectJetStream(natsURL, credsFile)
	if err != nil {
		return err
	}
	defer nc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Get or create the KV bucket
	store, err := js.KeyValue(ctx, bucket)
	if err != nil {
		// Try to create it
		store, err = rulebucket.Create(ctx, js, bucket)
		if err != nil {
			return fmt.Errorf("failed to access or create KV bucket %q: %w", bucket, err)
		}
		fmt.Printf("Created KV bucket %q\n", bucket)
	}

	// Push all files
	for _, f := range pushList {
		if _, err := store.Put(ctx, f.key, f.data); err != nil {
			return fmt.Errorf("failed to push %s (key=%s): %w", f.path, f.key, err)
		}
		fmt.Printf("  %s -> %s ✓\n", f.path, f.key)
	}

	fmt.Printf("\nPushed %d rule(s) to KV bucket %q\n", len(pushList), bucket)
	return nil
}

// collectFiles returns YAML files and the base directory for key derivation.
// If target is a file, returns just that file. If a directory, returns all
// *.yaml and *.yml files in that directory (non-recursive).
func collectFiles(target string) ([]string, string, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, "", fmt.Errorf("cannot access %s: %w", target, err)
	}

	if !info.IsDir() {
		// Single file — base dir is the file's parent directory
		return []string{target}, filepath.Dir(target), nil
	}

	// Directory — collect YAML files (non-recursive)
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, "", fmt.Errorf("cannot read directory %s: %w", target, err)
	}

	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext == ".yaml" || ext == ".yml" {
			files = append(files, filepath.Join(target, entry.Name()))
		}
	}

	return files, target, nil
}

// pathToKey derives a file's KV key: its path relative to baseDir, extension
// stripped, any separators turned into dots. collectFiles always passes the
// file's own directory as baseDir (pushes are non-recursive), so the key is
// the bare file name and the dotting never applies:
//
//	pathToKey("sensors/tank.yaml", "sensors") -> "tank"
//	pathToKey("alerts/critical.yml", "alerts") -> "critical"
//
// Putting the directory into the key would rename every key already pushed.
func pathToKey(filePath, baseDir string) string {
	rel, err := filepath.Rel(baseDir, filePath)
	if err != nil {
		// Fallback: use the filename without extension
		rel = filepath.Base(filePath)
	}

	// Strip extension
	rel = strings.TrimSuffix(rel, filepath.Ext(rel))

	// Replace path separators with dots
	rel = strings.ReplaceAll(rel, string(filepath.Separator), ".")

	// Also handle forward slashes (cross-platform)
	rel = strings.ReplaceAll(rel, "/", ".")

	return rel
}
